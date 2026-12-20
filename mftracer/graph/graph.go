// Package graph builds and reads Pebble indexes for TRON USDT transfers.
package graph

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync/atomic"

	"mftracer/model"
	"mftracer/search"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/bloom"
	"github.com/fbsobreira/gotron-sdk/pkg/common"
	"golang.org/x/sync/errgroup"
)

const blocksPerPartition = 1_000_000

type GraphDB struct {
	db *pebble.DB
}

// Open reads the db subdirectory of a graph dataset. No metadata store is needed.
func Open(datadir string) (*GraphDB, error) {
	cache := pebble.NewCache(2 << 30)
	defer cache.Unref()
	db, err := pebble.Open(filepath.Join(datadir, "db"), &pebble.Options{
		ReadOnly: true,
		Cache:    cache,
		Levels:   []pebble.LevelOptions{{FilterPolicy: bloom.FilterPolicy(10)}},
	})
	if err != nil {
		return nil, fmt.Errorf("open graph dataset %q: %w", datadir, err)
	}
	return &GraphDB{db: db}, nil
}

func (g *GraphDB) Close() error {
	return g.db.Close()
}

// The graph and transfer keys share a block ID and the first eight hash bytes.
func blockKey(kind byte, blockID uint16, token model.Address) []byte {
	key := make([]byte, 1+2+8)
	key[0] = kind
	binary.BigEndian.PutUint16(key[1:], blockID)
	copy(key[3:], common.Keccak256(token.Bytes()))
	return key
}

func edgeKey(prefix []byte, src, dst uint32) []byte {
	key := make([]byte, 0, len(prefix)+8)
	key = append(key, prefix...)
	key = binary.BigEndian.AppendUint32(key, src)
	return binary.BigEndian.AppendUint32(key, dst)
}

// Subgraphs returns the block partitions in [start, end), in ascending order.
func (g *GraphDB) Subgraphs(ctx context.Context, start, end uint16, token model.Address) ([]*model.Subgraph, error) {
	if start >= end {
		return nil, fmt.Errorf("invalid block ID range [%d, %d)", start, end)
	}
	graphs := make([]*model.Subgraph, end-start)
	err := parallelRead(ctx, len(graphs), 4, func(_ context.Context, i int) error {
		id := start + uint16(i)
		data, closer, err := g.db.Get(blockKey('G', id, token))
		if err != nil {
			return fmt.Errorf("read subgraph %d: %w", id, err)
		}
		defer closer.Close()
		subgraph, err := decodeSubgraph(data)
		if err != nil {
			return fmt.Errorf("decode subgraph %d: %w", id, err)
		}
		if subgraph.BlockID != id || !bytes.Equal(subgraph.Token.Bytes(), token.Bytes()) {
			return fmt.Errorf("subgraph %d does not match its key", id)
		}
		graphs[i] = subgraph
		return nil
	})
	if err != nil {
		return nil, err
	}
	return graphs, nil
}

// Transfers reads just the directed edges selected by the graph search.
func (g *GraphDB) Transfers(ctx context.Context, mg search.MainGraph, blockID uint16, token model.Address) ([]*model.Transfer, error) {
	pairs := make([][2]uint32, 0, len(mg))
	for src, destinations := range mg {
		for dst := range destinations {
			pairs = append(pairs, [2]uint32{src, dst})
		}
	}
	prefix := blockKey('S', blockID, token)
	rows := make([][]*model.Transfer, len(pairs))
	err := parallelRead(ctx, len(pairs), 20, func(ctx context.Context, i int) error {
		src, dst := pairs[i][0], pairs[i][1]
		transfers, err := g.readEdge(ctx, edgeKey(prefix, src, dst))
		if err != nil {
			return fmt.Errorf("read transfers for block ID %d, edge %d -> %d: %w", blockID, src, dst, err)
		}
		rows[i] = transfers
		return nil
	})
	if err != nil {
		return nil, err
	}
	return slices.Concat(rows...), nil
}

func (g *GraphDB) readEdge(ctx context.Context, key []byte) ([]*model.Transfer, error) {
	data, closer, err := g.db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	transfers, err := decodeTransfers(data)
	closer.Close()
	if err != nil || len(transfers) < transfersPerRecord {
		return transfers, err
	}

	// Only a full first record can have continuations. Their two-byte suffixes
	// start at 1 and sort in the order in which the records were written.
	iter, err := g.db.NewIterWithContext(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	first := binary.BigEndian.AppendUint16(key, 1)
	for ok := iter.SeekGE(first); ok && bytes.HasPrefix(iter.Key(), key); ok = iter.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		more, err := decodeTransfers(iter.Value())
		if err != nil {
			return nil, err
		}
		transfers = append(transfers, more...)
	}
	return transfers, iter.Error()
}

// Assign each read its own output slot, independent of completion order.
func parallelRead(ctx context.Context, n, workers int, read func(context.Context, int) error) error {
	group, ctx := errgroup.WithContext(ctx)
	var next atomic.Int64
	for range min(n, workers) {
		group.Go(func() error {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= n {
					return nil
				}
				if err := read(ctx, i); err != nil {
					return err
				}
			}
			return ctx.Err()
		})
	}
	return group.Wait()
}

package graph

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"mftracer/model"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/bloom"
)

// BuildStats describes the traceable partition range [Start, End).
type BuildStats struct {
	Start, End uint16
	Transfers  uint64
}

// BuildCSV creates a new USDT dataset in datadir/db. Both the scratch index
// and the new database stay private until the entire input has been processed.
func BuildCSV(input io.Reader, datadir string) (stats BuildStats, err error) {
	dst := filepath.Join(datadir, "db")
	if _, err := os.Lstat(dst); err == nil {
		return stats, fmt.Errorf("%s already exists, choose a new dataset directory", dst)
	} else if !errors.Is(err, os.ErrNotExist) {
		return stats, err
	}
	csv, err := newTransferCSV(input)
	if err != nil {
		return stats, err
	}
	if err := os.MkdirAll(datadir, 0o755); err != nil {
		return stats, err
	}
	tmp, err := os.MkdirTemp(datadir, ".mftracer-build-")
	if err != nil {
		return stats, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	if err := buildDataset(tmp, csv, &stats); err != nil {
		return stats, err
	}
	return stats, os.Rename(filepath.Join(tmp, "db"), dst)
}

func buildDataset(tmp string, csv *transferCSV, stats *BuildStats) (err error) {
	scratch, err := pebble.Open(filepath.Join(tmp, "scratch"), &pebble.Options{DisableWAL: true})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, scratch.Close()) }()
	if err := stageTransfers(csv, scratch, stats); err != nil {
		return err
	}

	db, err := pebble.Open(filepath.Join(tmp, "db"), &pebble.Options{
		Levels: []pebble.LevelOptions{{FilterPolicy: bloom.FilterPolicy(10)}},
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	it, err := scratch.NewIter(nil)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, it.Close()) }()
	it.First()
	// Empty indexes bridge gaps so the reader can traverse the entire range.
	for id := stats.Start; id < stats.End; id++ {
		if err := writePartition(db, it, id); err != nil {
			return fmt.Errorf("partition %d: %w", id, err)
		}
	}
	return db.Flush()
}

// Scratch keys start with the partition ID followed by the record kind.
// Pebble sorts addresses (A), explicit positions (P) and transfers (T)
// together within each partition, even if the CSV is unordered.
func scratchPrefix(id uint16, kind byte) []byte {
	return []byte{byte(id >> 8), byte(id), kind}
}

func stageTransfers(csv *transferCSV, db *pebble.DB, stats *BuildStats) error {
	batch := db.NewBatch()
	defer batch.Close()
	nextIndex := make(map[uint64]uint32)
	for {
		t, line, err := csv.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		block := t.Pos >> 16
		id := uint16(block / blocksPerPartition)
		if csv.indexed {
			// Preserve line numbers even for two identical input rows.
			key := binary.BigEndian.AppendUint64(scratchPrefix(id, 'P'), t.Pos)
			key = binary.BigEndian.AppendUint64(key, uint64(line))
			if err := batch.Set(key, nil, nil); err != nil {
				return err
			}
		} else {
			if nextIndex[block] > math.MaxUint16 {
				return fmt.Errorf("CSV line %d: more than 65536 transfers in block %d", line, block)
			}
			t.Pos |= uint64(nextIndex[block])
			nextIndex[block]++
		}
		for _, addr := range []model.Address{t.From, t.To} {
			if err := batch.Set(append(scratchPrefix(id, 'A'), addr...), nil, nil); err != nil {
				return err
			}
		}
		key := append(scratchPrefix(id, 'T'), t.From...)
		key = append(key, t.To...)
		key = binary.BigEndian.AppendUint64(key, t.Pos)
		if err := batch.Set(key, encodeTransfer(t), nil); err != nil {
			return err
		}
		if stats.Transfers == 0 || id < stats.Start {
			stats.Start = id
		}
		stats.End = max(stats.End, id+1)
		stats.Transfers++
		if batch.Len() >= 4<<20 {
			if err := batch.Commit(pebble.NoSync); err != nil {
				return err
			}
			batch.Reset()
		}
	}
	if stats.Transfers == 0 {
		return errors.New("CSV contains no transfers")
	}
	return batch.Commit(pebble.NoSync)
}

func writePartition(db *pebble.DB, it *pebble.Iterator, id uint16) error {
	const prefixLen = 3
	has := func(kind byte) bool {
		return it.Valid() && bytes.HasPrefix(it.Key(), scratchPrefix(id, kind))
	}
	g := &model.Subgraph{BlockID: id, Token: model.USDTAddress, AddressMap: make(map[string]uint32)}
	// Assign local IDs in the same address order as the transfer keys.
	for ; has('A'); it.Next() {
		if uint64(len(g.AddressMap)) >= math.MaxUint32-1 {
			return errors.New("too many addresses for the node index")
		}
		g.AddressMap[string(it.Key()[prefixLen:])] = uint32(len(g.AddressMap))
	}
	var prevPos, prevLine uint64
	for ; has('P'); it.Next() {
		data := it.Key()[prefixLen:]
		pos := binary.BigEndian.Uint64(data)
		line := binary.BigEndian.Uint64(data[8:])
		if prevLine != 0 && pos == prevPos {
			return fmt.Errorf("CSV lines %d and %d: duplicate index %d in block %d", prevLine, line, uint16(pos), pos>>16)
		}
		prevPos, prevLine = pos, line
	}
	g.NodePtrs = make([]uint32, len(g.AddressMap)+1)
	edgePrefix := blockKey('S', id, g.Token)
	for has('T') {
		if uint64(len(g.Columns)) >= math.MaxUint32 {
			return errors.New("too many edges for the node index")
		}
		// Transfer keys sort by sender, recipient and finally position.
		const addressLen = 21
		pair := bytes.Clone(it.Key()[:prefixLen+2*addressLen])
		src := g.AddressMap[string(pair[prefixLen:prefixLen+addressLen])]
		dst := g.AddressMap[string(pair[prefixLen+addressLen:])]
		span, err := writeEdge(db, it, pair, edgeKey(edgePrefix, src, dst))
		if err != nil {
			return err
		}
		g.NodePtrs[src+1]++
		g.Columns = append(g.Columns, dst)
		g.Timestamps = append(g.Timestamps, span)
	}
	if err := it.Error(); err != nil {
		return err
	}
	for i := 1; i < len(g.NodePtrs); i++ {
		g.NodePtrs[i] += g.NodePtrs[i-1]
	}
	return db.Set(blockKey('G', id, g.Token), encodeSubgraph(g), pebble.NoSync)
}

// Emit one edge in position order, retaining at most one record in memory.
func writeEdge(db *pebble.DB, it *pebble.Iterator, pair, key []byte) ([2]uint32, error) {
	var span [2]uint32
	for part := 0; it.Valid() && bytes.HasPrefix(it.Key(), pair); part++ {
		if part > math.MaxUint16 {
			return span, errors.New("too many continuation records for one address pair")
		}
		var records [][]byte
		for len(records) < transfersPerRecord && it.Valid() && bytes.HasPrefix(it.Key(), pair) {
			pos := binary.BigEndian.Uint64(it.Key()[len(pair):])
			offset := uint32((pos >> 16) % blocksPerPartition)
			if part == 0 && len(records) == 0 {
				span[0] = offset
			}
			span[1] = offset
			records = append(records, bytes.Clone(it.Value()))
			it.Next()
		}
		data, err := encodeTransfers(records)
		if err != nil {
			return span, err
		}
		recordKey := key
		if part != 0 {
			recordKey = binary.BigEndian.AppendUint16(key, uint16(part))
		}
		if err := db.Set(recordKey, data, pebble.NoSync); err != nil {
			return span, err
		}
	}
	return span, it.Error()
}

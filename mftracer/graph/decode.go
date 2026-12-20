package graph

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"mftracer/model"

	"github.com/fbsobreira/gotron-sdk/pkg/common"
	"github.com/tinylib/msgp/msgp"
)

const transfersPerRecord = 1024

// A subgraph is a sequence of MessagePack fields. Decode the arrays directly
// into the CSR representation to avoid boxed values for every edge.
func decodeSubgraph(data []byte) (*model.Subgraph, error) {
	id, data, err := msgp.ReadUint16Bytes(data)
	if err != nil {
		return nil, fmt.Errorf("block ID: %w", err)
	}
	token, data, err := msgp.ReadBytesZC(data)
	if err != nil {
		return nil, fmt.Errorf("token: %w", err)
	}
	n, data, err := msgp.ReadArrayHeaderBytes(data)
	if err != nil {
		return nil, fmt.Errorf("timestamps: %w", err)
	}
	if uint64(n) > uint64(len(data)) {
		return nil, msgp.ErrShortBytes
	}
	timestamps := make([][2]uint32, n)
	for i := range timestamps {
		var packed uint64
		packed, data, err = msgp.ReadUint64Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("timestamp %d: %w", i, err)
		}
		timestamps[i] = [2]uint32{uint32(packed >> 32), uint32(packed)}
	}
	columns, data, err := readUint32s(data)
	if err != nil {
		return nil, fmt.Errorf("columns: %w", err)
	}
	ptrs, data, err := readUint32s(data)
	if err != nil {
		return nil, fmt.Errorf("node pointers: %w", err)
	}
	nodes, data, err := msgp.ReadMapHeaderBytes(data)
	if err != nil {
		return nil, fmt.Errorf("address map: %w", err)
	}
	if len(columns) != len(timestamps) || len(ptrs) != int(nodes)+1 ||
		ptrs[0] != 0 || ptrs[nodes] != n || !slices.IsSorted(ptrs) {
		return nil, errors.New("inconsistent subgraph dimensions or node pointers")
	}
	for _, dst := range columns {
		if dst >= nodes {
			return nil, fmt.Errorf("destination ID %d outside subgraph", dst)
		}
	}
	if uint64(nodes) > uint64(len(data)/2) {
		return nil, msgp.ErrShortBytes
	}
	addresses := make(map[string]uint32, nodes)
	seen := make([]bool, nodes)
	for range nodes {
		var key string
		var node uint32
		key, data, err = msgp.ReadStringBytes(data)
		if err != nil {
			return nil, fmt.Errorf("address: %w", err)
		}
		node, data, err = msgp.ReadUint32Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("node ID: %w", err)
		}
		if node >= nodes || seen[node] {
			return nil, fmt.Errorf("invalid node ID %d", node)
		}
		seen[node] = true
		addresses[key] = node
	}
	if len(addresses) != int(nodes) {
		return nil, errors.New("duplicate address in subgraph")
	}
	return &model.Subgraph{
		BlockID:    id,
		Token:      model.BytesToAddress(token),
		Timestamps: timestamps,
		Columns:    columns,
		NodePtrs:   ptrs,
		AddressMap: addresses,
	}, nil
}

func readUint32s(data []byte) ([]uint32, []byte, error) {
	n, data, err := msgp.ReadArrayHeaderBytes(data)
	if err != nil {
		return nil, nil, err
	}
	if uint64(n) > uint64(len(data)) {
		return nil, nil, msgp.ErrShortBytes
	}
	values := make([]uint32, n)
	for i := range values {
		values[i], data, err = msgp.ReadUint32Bytes(data)
		if err != nil {
			return nil, nil, err
		}
	}
	return values, data, nil
}

// Each record starts with a big-endian uint16 count followed by that many
// uint16 lengths. The payload holds one MessagePack sequence per transfer.
func decodeTransfers(data []byte) ([]*model.Transfer, error) {
	if len(data) < 2 {
		return nil, errors.New("missing transfer count")
	}
	count := int(binary.BigEndian.Uint16(data))
	if count > transfersPerRecord || len(data) < 2+2*count {
		return nil, errors.New("invalid transfer record header")
	}
	lengths := data[2 : 2+2*count]
	body := data[2+2*count:]
	transfers := make([]*model.Transfer, count)
	for i := range transfers {
		size := int(binary.BigEndian.Uint16(lengths[2*i:]))
		if size > len(body) {
			return nil, fmt.Errorf("truncated transfer %d", i)
		}
		transfer, err := decodeTransfer(body[:size])
		if err != nil {
			return nil, fmt.Errorf("transfer %d: %w", i, err)
		}
		transfers[i] = transfer
		body = body[size:]
	}
	return transfers, nil
}

func decodeTransfer(data []byte) (*model.Transfer, error) {
	pos, data, err := msgp.ReadUint64Bytes(data)
	if err != nil {
		return nil, fmt.Errorf("position: %w", err)
	}
	// Transaction index and transfer type precede the binary fields.
	for range 2 {
		_, data, err = msgp.ReadUint16Bytes(data)
		if err != nil {
			return nil, err
		}
	}
	var from, to, token, value, timestamp, hash []byte
	for _, field := range []*[]byte{&from, &to, &token, &value, &timestamp, &hash} {
		*field, data, err = msgp.ReadBytesZC(data)
		if err != nil {
			return nil, err
		}
	}
	// All fields must outlive the Pebble read buffer. Optional extras are unused.
	return &model.Transfer{
		Pos:       pos,
		From:      model.BytesToAddress(from),
		To:        model.BytesToAddress(to),
		Token:     model.BytesToAddress(token),
		Value:     new(big.Int).SetBytes(value),
		Timestamp: string(timestamp),
		TxHash:    common.BytesToHash(hash),
	}, nil
}

package graph

import (
	"encoding/binary"
	"fmt"
	"math"

	"mftracer/model"

	"github.com/tinylib/msgp/msgp"
)

func encodeSubgraph(g *model.Subgraph) []byte {
	// Preallocate for packed ranges, CSR arrays and the raw address index.
	size := msgp.Uint16Size + msgp.BytesPrefixSize + len(g.Token) + 3*msgp.ArrayHeaderSize + msgp.MapHeaderSize
	size += len(g.Timestamps)*msgp.Uint64Size + (len(g.Columns)+len(g.NodePtrs))*msgp.Uint32Size
	size += len(g.AddressMap) * (1 + len(g.Token) + msgp.Uint32Size)
	data := make([]byte, 0, size)
	data = msgp.AppendUint16(data, g.BlockID)
	data = msgp.AppendBytes(data, g.Token)
	data = msgp.AppendArrayHeader(data, uint32(len(g.Timestamps)))
	for _, span := range g.Timestamps {
		data = msgp.AppendUint64(data, uint64(span[0])<<32|uint64(span[1]))
	}
	for _, values := range [][]uint32{g.Columns, g.NodePtrs} {
		data = msgp.AppendArrayHeader(data, uint32(len(values)))
		for _, value := range values {
			data = msgp.AppendUint32(data, value)
		}
	}
	data = msgp.AppendMapHeader(data, uint32(len(g.AddressMap)))
	for address, id := range g.AddressMap {
		data = msgp.AppendString(data, address)
		data = msgp.AppendUint32(data, id)
	}
	return data
}

func encodeTransfer(t *model.Transfer) []byte {
	const eventTransfer = 3
	data := make([]byte, 0, 128+len(t.Timestamp))
	data = msgp.AppendUint64(data, t.Pos)
	data = msgp.AppendUint16(data, uint16(t.Pos))
	data = msgp.AppendUint16(data, eventTransfer)
	data = msgp.AppendBytes(data, t.From)
	data = msgp.AppendBytes(data, t.To)
	data = msgp.AppendBytes(data, t.Token)
	data = msgp.AppendBytes(data, t.Value.Bytes())
	data = msgp.AppendBytes(data, []byte(t.Timestamp))
	return msgp.AppendBytes(data, t.TxHash[:])
}

// Each Pebble value holds a count, a length table and the transfer payloads.
func encodeTransfers(records [][]byte) ([]byte, error) {
	if len(records) == 0 || len(records) > transfersPerRecord {
		return nil, fmt.Errorf("invalid transfer count %d", len(records))
	}
	size := 2 + 2*len(records)
	for i, record := range records {
		if len(record) == 0 || len(record) > math.MaxUint16 {
			return nil, fmt.Errorf("transfer %d has invalid length %d", i, len(record))
		}
		size += len(record)
	}
	data := make([]byte, 2+2*len(records), size)
	binary.BigEndian.PutUint16(data, uint16(len(records)))
	for i, record := range records {
		binary.BigEndian.PutUint16(data[2+2*i:], uint16(len(record)))
		data = append(data, record...)
	}
	return data, nil
}

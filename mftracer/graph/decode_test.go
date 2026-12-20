package graph

import (
	"encoding/binary"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
	"github.com/tinylib/msgp/msgp"
)

func TestInvalidRecords(t *testing.T) {
	for _, data := range [][]byte{
		{}, {0, 1}, {0, 1, 0, 2, 1}, {0, 1, 0, 1, 0},
	} {
		if _, err := decodeTransfers(data); err == nil {
			t.Errorf("accepted truncated transfers %x", data)
		}
	}
	// One node with a single edge pointing to an out-of-bounds node ID.
	var data []byte
	for _, field := range []any{uint16(1), []byte{1}, []uint64{1}, []uint32{1}, []uint32{0, 1}, map[string]uint32{"a": 0}} {
		var err error
		data, err = msgp.AppendIntf(data, field)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := decodeSubgraph(data); err == nil {
		t.Fatal("accepted an invalid destination ID")
	}
}

func TestReadEdgeContinuations(t *testing.T) {
	db, err := pebble.Open("db", &pebble.Options{FS: vfs.NewMem()})
	if err != nil {
		t.Fatal(err)
	}
	g := &GraphDB{db: db}
	defer g.Close()
	record := func(count uint16, pos uint64) []byte {
		transfer := msgp.AppendUint64(nil, pos)
		transfer = msgp.AppendUint16(transfer, 0)
		transfer = msgp.AppendUint16(transfer, 3)
		for range 6 {
			transfer = msgp.AppendBytes(transfer, []byte{1})
		}
		data := binary.BigEndian.AppendUint16(nil, count)
		for range count {
			data = binary.BigEndian.AppendUint16(data, uint16(len(transfer)))
		}
		for range count {
			data = append(data, transfer...)
		}
		return data
	}
	for key, value := range map[string][]byte{
		"a":         record(transfersPerRecord, 1),
		"a\x00\x01": record(1, 2),
		"a\x00\x02": record(1, 3),
		"b":         record(1, 4),
	} {
		if err := db.Set([]byte(key), value, pebble.NoSync); err != nil {
			t.Fatal(err)
		}
	}
	transfers, err := g.readEdge(t.Context(), []byte("a"))
	if err != nil {
		t.Fatal(err)
	}
	if len(transfers) != transfersPerRecord+2 || transfers[transfersPerRecord].Pos != 2 || transfers[transfersPerRecord+1].Pos != 3 {
		t.Fatal("expected both continuations, in order, up to the next edge")
	}
}

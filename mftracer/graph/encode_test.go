package graph

import (
	"math"
	"math/big"
	"reflect"
	"testing"

	"mftracer/model"
)

func TestSubgraphRoundTrip(t *testing.T) {
	for _, want := range []*model.Subgraph{
		{
			BlockID: 7, Token: model.USDTAddress,
			Timestamps: [][2]uint32{}, Columns: []uint32{},
			NodePtrs: []uint32{0}, AddressMap: map[string]uint32{},
		},
		{
			BlockID: 8, Token: model.USDTAddress,
			Timestamps: [][2]uint32{{0, 123}, {70_000, 999_999}},
			Columns:    []uint32{1, 0},
			NodePtrs:   []uint32{0, 1, 2},
			AddressMap: map[string]uint32{"\x41\x00": 0, "\x41\xff": 1},
		},
	} {
		got, err := decodeSubgraph(encodeSubgraph(want))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("partition %d: got %+v, want %+v, err %v", want.BlockID, got, want, err)
		}
	}
}

func TestTransfersRoundTrip(t *testing.T) {
	first := &model.Transfer{
		Pos: 7_000_123<<16 | 42, From: model.Address{0x41, 1}, To: model.Address{0x41, 2},
		Token: model.USDTAddress, Value: big.NewInt(1_000_001), Timestamp: "2024-01-01T00:00:00Z",
	}
	first.TxHash[31] = 17
	second := *first
	second.Pos++
	second.Timestamp = ""
	second.Value = big.NewInt(math.MaxInt64)
	data, err := encodeTransfers([][]byte{encodeTransfer(first), encodeTransfer(&second)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeTransfers(data)
	if err != nil || !reflect.DeepEqual(got, []*model.Transfer{first, &second}) {
		t.Fatalf("transfer round trip: got %+v, err %v", got, err)
	}
}

func TestTransferRecordLimits(t *testing.T) {
	for _, records := range [][][]byte{
		nil, {nil}, {make([]byte, math.MaxUint16+1)}, make([][]byte, transfersPerRecord+1),
	} {
		if _, err := encodeTransfers(records); err == nil {
			t.Errorf("accepted invalid record with %d transfers", len(records))
		}
	}
}

package flow

import (
	"math/big"
	"slices"
	"testing"

	"mftracer/model"
)

func payment(pos uint64, from, to string, value int64) *model.Transfer {
	return &model.Transfer{
		Pos: pos, From: model.Address(from), To: model.Address(to),
		Token: model.USDTAddress, Value: big.NewInt(value * 1_000_000),
	}
}

func TestFlowAcrossPartitions(t *testing.T) {
	g := NewFlowGraph(Config{Threshold: 10, AgeLimit: 2}, []string{"A"}, []string{"D"})
	first, err := g.Process([]*model.Transfer{
		payment(3, "B", "C", 80),
		payment(2, "A", "B", 100),
		payment(1, "B", "X", 10), // Before B received funds.
		payment(4, "C", "D", 10), // Already at the age limit.
		payment(5, "A", "X", 9),  // Below the threshold.
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].Transfer.Pos != 2 || first[1].Transfer.Pos != 3 {
		t.Fatalf("unexpected first partition: %+v", first)
	}

	second, err := g.Process([]*model.Transfer{
		payment(6, "A", "C", 60),
		payment(7, "C", "D", 160),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 2 || second[1].UsedValue != 140 || !slices.Equal(AgeBitMapToAgeList(second[1].Age), []uint64{2, 3}) {
		t.Fatalf("unexpected merged flow: %+v", second)
	}
	if len(g.Nodes) != 4 || g.TotalVolume() != 160 || g.TotalRemaining() != 160 || g.Nodes["D"].TotalI() != 140 {
		t.Fatalf("nodes=%v volume=%v remaining=%v", g.Nodes, g.TotalVolume(), g.TotalRemaining())
	}
}

func TestReverseWindow(t *testing.T) {
	t.Setenv("RQ2_TRACE_MIN_POS", "10")
	t.Setenv("RQ2_TRACE_MAX_POS", "40")
	window, err := WindowFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	g := NewFlowGraph(Config{Threshold: 10, AgeLimit: 2, Window: window}, []string{"C"}, nil)
	digests, err := g.Process([]*model.Transfer{
		payment(10, "A", "B", 80),
		payment(30, "B", "C", 100),
		payment(9, "A", "C", 80),
		payment(40, "B", "C", 100),
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(digests) != 2 || digests[0].Transfer.Pos != 30 || digests[1].Transfer.Pos != 10 || g.Nodes["A"].TotalI() != 80 {
		t.Fatalf("unexpected reverse flow: %+v", digests)
	}
	t.Setenv("RQ2_TRACE_MAX_POS", "invalid")
	if _, err := WindowFromEnv(); err == nil {
		t.Fatal("accepted malformed window")
	}
}

func TestSourceBalanceAndLabels(t *testing.T) {
	config := Config{
		Threshold: 10, AgeLimit: 3, LabelLimit: 1,
		SourceAddresses: map[string]struct{}{"A": {}},
	}
	g := NewFlowGraph(config, []string{"A"}, nil)
	digests, err := g.Process([]*model.Transfer{
		payment(1, "A", "B", 100),
		payment(2, "B", "A", 50),
		payment(3, "A", "D", 50), // Equal to the balance, so start a fresh flow.
		payment(4, "A", "D", 20), // Smaller, so forward from the balance.
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(digests) != 4 || digests[2].Age != 1<<1 || digests[3].Age != 1<<3 {
		t.Fatalf("unexpected source flow: %+v", digests)
	}
	if labels := string(g.Nodes["D"].RawLabels()); labels != "A" {
		t.Fatalf("unexpected source labels: %q", labels)
	}
}

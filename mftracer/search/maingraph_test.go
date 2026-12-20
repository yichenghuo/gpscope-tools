package search

import (
	"reflect"
	"testing"

	"mftracer/model"
)

func TestSearchFilters(t *testing.T) {
	// a -> b -> c is time ordered. The edge from b to e is too early,
	// and the edge from f to b is too late for an upstream search from c.
	g := &model.Subgraph{
		AddressMap: map[string]uint32{"a": 0, "b": 1, "c": 2, "d": 3, "e": 4, "f": 5},
		NodePtrs:   []uint32{0, 2, 4, 4, 4, 4, 5},
		Columns:    []uint32{1, 3, 2, 4, 1},
		Timestamps: [][2]uint32{{5, 5}, {3, 3}, {7, 7}, {3, 4}, {8, 9}},
	}
	a := []model.Address{model.Address("a")}
	c := []model.Address{model.Address("c")}
	ab := []model.Address{model.Address("a"), model.Address("b")}
	all := MainGraph{0: {1: {}, 3: {}}, 1: {2: {}}}
	first := MainGraph{0: {1: {}, 3: {}}}
	path := MainGraph{0: {1: {}}, 1: {2: {}}}
	for _, tc := range []struct {
		name                               string
		seeds, targets, allowed, forbidden []model.Address
		reverse                            bool
		depth, degree                      int
		want                               MainGraph
	}{
		{"downstream", a, nil, nil, nil, false, 2, 2, all},
		{"upstream", c, nil, nil, nil, true, 2, 2, path},
		{"prune", a, c, nil, nil, false, 2, 2, path},
		{"depth limit", a, nil, nil, nil, false, 1, 2, first},
		{"degree limit", a, nil, nil, nil, false, 2, 1, MainGraph{}},
		{"degree exemption", a, nil, ab, nil, false, 2, 1, all},
		{"stop overrides exemption", a, nil, ab, ab[1:], false, 2, 1, first},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := model.SearchConfig{Depth: tc.depth, OutDegreeLimit: tc.degree}
			got := GetMainGraphPrune([]*model.Subgraph{g}, tc.seeds, tc.targets, tc.allowed, tc.forbidden, tc.reverse, cfg, 1)
			if !reflect.DeepEqual(got, []MainGraph{tc.want}) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPruneAcrossPartitions(t *testing.T) {
	// b is absent in the middle partition and changes ID between the others.
	parts := []*model.Subgraph{
		{
			AddressMap: map[string]uint32{"a": 0, "b": 1, "x": 2},
			NodePtrs:   []uint32{0, 2, 2, 2},
			Columns:    []uint32{1, 2},
			Timestamps: [][2]uint32{{4, 5}, {4, 5}},
		},
		{AddressMap: map[string]uint32{"z": 0}, NodePtrs: []uint32{0, 0}},
		{
			AddressMap: map[string]uint32{"b": 0, "c": 1, "y": 2},
			NodePtrs:   []uint32{0, 1, 1, 2},
			Columns:    []uint32{1, 1},
			Timestamps: [][2]uint32{{10, 11}, {10, 11}},
		},
	}
	a := []model.Address{model.Address("a")}
	c := []model.Address{model.Address("c")}
	cfg := model.SearchConfig{Depth: 2, OutDegreeLimit: 2}
	want := []MainGraph{{0: {1: {}}}, {}, {0: {1: {}}}}
	for _, reverse := range []bool{false, true} {
		seeds, targets := a, c
		if reverse {
			seeds, targets = c, a
		}
		got := GetMainGraphPrune(parts, seeds, targets, nil, nil, reverse, cfg, 2)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("reverse=%t: got %v, want %v", reverse, got, want)
		}
	}
}

func TestShorterPathAcrossPartitions(t *testing.T) {
	// S -> B -> C exhausts the two-hop budget. The later S -> C
	// must let C expand again in the last partition and reach D.
	long := &model.Subgraph{
		AddressMap: map[string]uint32{"S": 0, "B": 1, "C": 2},
		NodePtrs:   []uint32{0, 1, 2, 2},
		Columns:    []uint32{1, 2},
		Timestamps: [][2]uint32{{1, 1}, {2, 2}},
	}
	direct := &model.Subgraph{
		AddressMap: map[string]uint32{"S": 0, "C": 1},
		NodePtrs:   []uint32{0, 1, 1},
		Columns:    []uint32{1},
		Timestamps: [][2]uint32{{3, 3}},
	}
	last := &model.Subgraph{
		AddressMap: map[string]uint32{"C": 0, "D": 1},
		NodePtrs:   []uint32{0, 1, 1},
		Columns:    []uint32{1},
		Timestamps: [][2]uint32{{4, 4}},
	}
	// Mirror both the edges and their time order for upstream traversal.
	upstream := model.ReverseSubgraph(long)
	upstream.Timestamps = [][2]uint32{{2, 2}, {1, 1}}
	cfg := model.SearchConfig{Depth: 2, OutDegreeLimit: 2}
	seeds := []model.Address{model.Address("S")}
	for _, tc := range []struct {
		name    string
		parts   []*model.Subgraph
		reverse bool
		end     int
		want    MainGraph
	}{
		{"downstream", []*model.Subgraph{long, direct, last}, false, 2, MainGraph{0: {1: {}}}},
		{"upstream", []*model.Subgraph{model.ReverseSubgraph(last), model.ReverseSubgraph(direct), upstream}, true, 0, MainGraph{1: {0: {}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, targets := range [][]model.Address{nil, {model.Address("D")}} {
				got := GetMainGraphPrune(tc.parts, seeds, targets, nil, nil, tc.reverse, cfg, 2)
				if !reflect.DeepEqual(got[tc.end], tc.want) {
					t.Errorf("prune=%t: final partition got %v, want %v", len(targets) > 0, got[tc.end], tc.want)
				}
			}
		})
	}
}

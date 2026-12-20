package model

import "slices"

// Subgraph is the compressed sparse row representation for one block partition.
// Each edge stores the earliest and latest block offsets for its address pair.
type Subgraph struct {
	BlockID    uint16
	Token      Address
	Timestamps [][2]uint32
	Columns    []uint32
	NodePtrs   []uint32
	AddressMap map[string]uint32
}

// ReverseAddressMaps translates partition-local node IDs back to raw addresses.
func ReverseAddressMaps(subgraphs []*Subgraph) [][]string {
	maps := make([][]string, len(subgraphs))
	for i, g := range subgraphs {
		maps[i] = make([]string, len(g.AddressMap))
		for addr, id := range g.AddressMap {
			maps[i][id] = addr
		}
	}
	return maps
}

// ReverseSubgraph transposes edges while sharing the immutable address index.
func ReverseSubgraph(g *Subgraph) *Subgraph {
	r := &Subgraph{
		BlockID:    g.BlockID,
		Token:      g.Token,
		AddressMap: g.AddressMap,
		NodePtrs:   make([]uint32, len(g.NodePtrs)),
		Columns:    make([]uint32, len(g.Columns)),
		Timestamps: make([][2]uint32, len(g.Timestamps)),
	}
	for _, dst := range g.Columns {
		r.NodePtrs[dst+1]++
	}
	for i := 1; i < len(r.NodePtrs); i++ {
		r.NodePtrs[i] += r.NodePtrs[i-1]
	}
	// Visiting source IDs in order keeps each transposed row sorted.
	next := slices.Clone(r.NodePtrs)
	for src := range len(g.AddressMap) {
		for i := g.NodePtrs[src]; i < g.NodePtrs[src+1]; i++ {
			dst := g.Columns[i]
			j := next[dst]
			r.Columns[j] = uint32(src)
			r.Timestamps[j] = g.Timestamps[i]
			next[dst]++
		}
	}
	return r
}

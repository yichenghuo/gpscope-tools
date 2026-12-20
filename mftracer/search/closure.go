package search

import (
	"maps"
	"math"
)

// A visit records the shortest hop count and the loosest timestamp bound
// seen at a node. These can come from different paths.
type visit struct {
	parents map[uint32][2]uint32
	bound   uint32
	hops    uint8
}

type closure map[uint32]*visit

// The earliest arrival permits more downstream transfers. Upstream the
// latest departure permits more incoming transfers.
func (t traversal) looser(a, b uint32) uint32 {
	if t.reverse {
		return max(a, b)
	}
	return min(a, b)
}

func (t traversal) dominates(prev, cur *visit) bool {
	return prev != nil && prev.hops <= cur.hops && t.looser(prev.bound, cur.bound) == prev.bound
}

func (t traversal) merge(dst, src closure) {
	for id, v := range src {
		old := dst[id]
		if old == nil {
			dst[id] = v
			continue
		}
		old.hops = min(old.hops, v.hops)
		old.bound = t.looser(old.bound, v.bound)
		if old.parents == nil {
			old.parents = v.parents
		} else {
			maps.Copy(old.parents, v.parents)
		}
	}
}

func (t traversal) follow(next closure, from, to uint32, v *visit, window [2]uint32) {
	var bound uint32
	if t.reverse {
		if window[0] > v.bound {
			return
		}
		bound = min(v.bound, window[1])
	} else {
		if window[1] < v.bound {
			return
		}
		bound = max(v.bound, window[0])
	}
	dest := next[to]
	if dest == nil {
		dest = &visit{parents: make(map[uint32][2]uint32), bound: bound, hops: v.hops + 1}
		next[to] = dest
	} else {
		dest.hops = min(dest.hops, v.hops+1)
		dest.bound = t.looser(dest.bound, bound)
	}
	dest.parents[from] = window
}

func (t traversal) expand(p partition, seeds []seed, visited closure) {
	// Partition time ranges are disjoint. Only hop counts carry across
	// partition boundaries, and a node first reached with a time constraint
	// may now be expanded without that constraint.
	var initial uint32
	if t.reverse {
		initial = math.MaxUint32
	}
	g := p.graph
	frontier := make(closure)
	for _, s := range seeds {
		id, ok := g.AddressMap[s.address]
		if !ok || (p.paths != nil && p.paths[id] == nil) {
			continue
		}
		// A shorter path can restore hop budget even with the same time bound.
		if prev := visited[id]; prev != nil && prev.bound == initial && prev.hops <= s.hops {
			continue
		}
		frontier[id] = &visit{bound: initial, hops: s.hops}
	}

	reached := make(closure)
	for len(frontier) > 0 {
		next := make(closure)
		for id, v := range frontier {
			if int(v.hops) >= t.cfg.Depth || t.dominates(reached[id], v) || t.dominates(visited[id], v) {
				continue
			}
			if p.paths != nil {
				// Pruning traverses the predecessor graph, which has already
				// passed the degree and address filters.
				for parent, window := range p.paths[id].parents {
					t.follow(next, id, parent, v, window)
				}
				continue
			}
			start, end := g.NodePtrs[id], g.NodePtrs[id+1]
			allowed, listed := t.overrides[p.addresses[id]]
			if (listed && !allowed) || (!listed && int(end-start) > t.cfg.OutDegreeLimit) {
				continue
			}
			for j := start; j < end; j++ {
				t.follow(next, id, g.Columns[j], v, g.Timestamps[j])
			}
		}
		t.merge(reached, frontier)
		frontier = next
	}
	t.merge(visited, reached)
}

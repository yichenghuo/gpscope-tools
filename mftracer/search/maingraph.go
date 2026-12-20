// Package search identifies transfer pairs reachable in time order.
package search

import (
	"slices"
	"sync"

	"mftracer/model"
)

// MainGraph maps senders to recipients using a single partition's local IDs.
type MainGraph map[uint32]map[uint32]struct{}

type partition struct {
	graph     *model.Subgraph
	addresses []string
	paths     closure
}

// GetMainGraphPrune returns one graph per input partition, in input order.
// Reverse searches go upstream but the returned edges keep their on-chain
// orientation so the same transfer lookup works for either direction.
func GetMainGraphPrune(subgraphs []*model.Subgraph, seeds, targets, allowed, forbidden []model.Address, reverse bool, cfg model.SearchConfig, parallel int) []MainGraph {
	addresses := model.ReverseAddressMaps(subgraphs)
	parts := make([]partition, len(subgraphs))
	for i, g := range subgraphs {
		if reverse {
			g = model.ReverseSubgraph(g)
		}
		parts[i] = partition{graph: g, addresses: addresses[i]}
	}
	if reverse {
		slices.Reverse(parts)
	}

	// Explicit stops take precedence over exemptions from the degree limit.
	overrides := make(map[string]bool, len(allowed)+len(forbidden))
	for _, a := range allowed {
		overrides[string(a.Bytes())] = true
	}
	for _, a := range forbidden {
		overrides[string(a.Bytes())] = false
	}
	walk := traversal{cfg: cfg, reverse: reverse, overrides: overrides}
	walk.run(parts, seeds, parallel)
	if len(targets) > 0 {
		// Each pass follows the previous pass's predecessor edges. Keep
		// every partition paired with its own address map when reversing.
		slices.Reverse(parts)
		back := traversal{cfg: cfg, reverse: !reverse}
		back.run(parts, targets, parallel)
		slices.Reverse(parts)
		walk.run(parts, seeds, parallel)
	}

	if reverse {
		slices.Reverse(parts)
	}
	result := make([]MainGraph, len(parts))
	for i, p := range parts {
		edges := make(MainGraph, len(p.paths))
		for node, v := range p.paths {
			for parent := range v.parents {
				from, to := parent, node
				if reverse {
					from, to = to, from
				}
				if edges[from] == nil {
					edges[from] = make(map[uint32]struct{})
				}
				edges[from][to] = struct{}{}
			}
		}
		result[i] = edges
		parts[i].paths = nil
	}
	return result
}

type seed struct {
	address string
	hops    uint8
}

type traversal struct {
	cfg       model.SearchConfig
	reverse   bool
	overrides map[string]bool
}

func (t traversal) run(parts []partition, starts []model.Address, parallel int) {
	seeds := make([]seed, len(starts))
	for i, a := range starts {
		seeds[i].address = string(a.Bytes())
	}
	visited := make([]closure, len(parts))
	for i := range visited {
		visited[i] = make(closure)
	}

	// An address can disappear and reappear across partitions. Each new
	// set of seeds must reach every remaining partition, including gaps.
	slots := make(chan struct{}, min(max(1, parallel), len(parts)))
	for i := range parts {
		if i > 0 {
			seeds = make([]seed, 0, len(visited[i-1]))
			for id, v := range visited[i-1] {
				seeds = append(seeds, seed{parts[i-1].addresses[id], v.hops})
			}
		}
		if len(seeds) == 0 {
			continue
		}
		var wg sync.WaitGroup
		for j := i; j < len(parts); j++ {
			slots <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				t.expand(parts[j], seeds, visited[j])
				<-slots
			}()
		}
		wg.Wait()
	}
	for i := range parts {
		parts[i].paths = visited[i]
	}
}

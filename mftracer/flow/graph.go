// Package flow propagates traced USDT through time-ordered TRON transfers.
package flow

import (
	"bytes"
	"fmt"
	"math"
	"math/big"
	"sort"

	"mftracer/model"
)

// Addresses in the flow graph are strings of raw TRON address bytes.
type Config struct {
	Threshold       float64
	AgeLimit        int
	LabelLimit      int
	SourceAddresses map[string]struct{} // Optional addresses to attach as labels.
	Window          Window
}

// FlowDigest records the on-chain transfer and the portion that was traced.
// Bit k of Age means that at least one contributing path has k hops.
type FlowDigest struct {
	Transfer  *model.Transfer
	UsedValue float64
	Age       uint64
}

type FlowGraph struct {
	Nodes        map[string]*FlowNode
	config       Config
	sources      map[string]struct{}
	destinations map[string]struct{}
}

func NewFlowGraph(config Config, sources, destinations []string) *FlowGraph {
	g := &FlowGraph{
		Nodes:        make(map[string]*FlowNode),
		config:       config,
		sources:      make(map[string]struct{}, len(sources)),
		destinations: make(map[string]struct{}, len(destinations)),
	}
	for _, address := range sources {
		g.sources[address] = struct{}{}
		g.activate(address)
	}
	for _, address := range destinations {
		g.destinations[address] = struct{}{}
	}
	return g
}

func (g *FlowGraph) activate(address string) *FlowNode {
	if n := g.Nodes[address]; n != nil {
		return n
	}
	n := &FlowNode{address: address, labelLimit: g.config.LabelLimit}
	_, n.labelSource = g.config.SourceAddresses[address]
	g.Nodes[address] = n
	return n
}

func (g *FlowGraph) IsSource(address string) bool {
	_, ok := g.sources[address]
	return ok
}

func (g *FlowGraph) IsDestination(address string) bool {
	_, ok := g.destinations[address]
	return ok
}

// Process filters and sorts one partition in place. Node state persists across
// calls. Reverse tracing visits later transfers first and swaps the endpoints
// for propagation while preserving the original transfer in each digest.
func (g *FlowGraph) Process(transfers []*model.Transfer, reverse bool) ([]FlowDigest, error) {
	selected := transfers[:0]
	for _, t := range transfers {
		if t == nil {
			return nil, fmt.Errorf("nil transfer")
		}
		if !g.config.Window.contains(t.Pos) {
			continue
		}
		if t.Value == nil || t.Value.Sign() < 0 || len(t.From) == 0 || len(t.From) != len(t.To) {
			return nil, fmt.Errorf("invalid transfer at position %d", t.Pos)
		}
		selected = append(selected, t)
	}
	sort.Slice(selected, func(i, j int) bool {
		if reverse {
			return selected[i].Pos > selected[j].Pos
		}
		return selected[i].Pos < selected[j].Pos
	})

	var digests []FlowDigest
	for _, t := range selected {
		if t.Value.Sign() == 0 || !bytes.Equal(t.Token, model.USDTAddress) {
			continue
		}
		from, to := t.From, t.To
		if reverse {
			from, to = to, from
		}
		sender := g.Nodes[string(from)]
		if sender == nil {
			continue
		}
		f := sender.send(usdtValue(t.Value), g.config, g.IsSource(sender.address))
		if f.value == 0 {
			continue
		}
		g.activate(string(to)).receive(f, g.config.Threshold)
		digests = append(digests, FlowDigest{Transfer: t, UsedValue: f.value, Age: f.age})
	}
	return digests, nil
}

// USDT is valued at one dollar. Retain the original fixed-price conversion
// and int64 cap so that rounding near the threshold is consistent.
func usdtValue(amount *big.Int) float64 {
	scale := math.Pow10(model.DollarDecimals)
	price := big.NewFloat(scale)
	value, _ := price.Mul(price, big.NewFloat(0).SetInt(amount)).Int(nil)
	value.Div(value, big.NewInt(int64(scale)))
	if !value.IsInt64() {
		return float64(math.MaxInt64) / scale
	}
	return float64(value.Int64()) / scale
}

func (g *FlowGraph) TotalVolume() float64 {
	var total float64
	for address := range g.sources {
		total += g.Nodes[address].TotalO()
	}
	return total
}

func (g *FlowGraph) TotalRemaining() float64 {
	var total float64
	for _, n := range g.Nodes {
		total += max(0, n.TotalI()-n.TotalO())
	}
	return total
}

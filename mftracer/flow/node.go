package flow

import "math/bits"

// A node keeps the balance available to forward across transfers and the
// cumulative amounts reported in the output. Sources can inject fresh funds.
type FlowNode struct {
	address           string
	balance           float64
	totalIn, totalOut float64
	age               uint64
	labelSource       bool
	labelLimit        int
	labels, history   []byte
}

func (n *FlowNode) Address() string { return n.address }
func (n *FlowNode) TotalI() float64 { return n.totalIn }
func (n *FlowNode) TotalO() float64 { return n.totalOut }

type contribution struct {
	value  float64
	age    uint64
	labels []byte
}

func (n *FlowNode) send(value float64, cfg Config, source bool) contribution {
	// Forward all path ages together if at least one can take another hop.
	// A source only tries its existing balance for a strictly smaller payment.
	used := min(n.balance, value)
	canForward := n.age&((uint64(1)<<cfg.AgeLimit)-1) != 0
	var f contribution
	switch {
	case (!source || value < n.balance) && used >= cfg.Threshold && canForward:
		n.balance -= used
		f = contribution{value: used, age: n.age << 1, labels: n.labels}
	case source && value >= cfg.Threshold:
		f = contribution{value: value, age: 1 << 1}
	default:
		return contribution{}
	}
	n.totalOut += f.value
	if n.labelSource {
		f.labels = append(f.labels, n.address...)
	}
	return f
}

func (n *FlowNode) receive(f contribution, threshold float64) {
	if n.balance < threshold {
		// A new active period starts. Keep old labels only for the final report.
		n.age = f.age
		n.history = n.compact(append(n.history, n.labels...))
		n.growLabelLimit()
		n.labels = n.labels[:0]
	} else {
		n.age |= f.age
	}
	n.labels = n.compact(append(n.labels, f.labels...))
	n.growLabelLimit()
	n.balance += f.value
	n.totalIn += f.value
}

// The label limit triggers deduplication. Distinct sources are never dropped.
func (n *FlowNode) compact(labels []byte) []byte {
	width := len(n.address)
	if len(labels) == 0 || len(labels)/width <= n.labelLimit {
		return labels
	}
	seen := make(map[string]struct{})
	unique := labels[:0]
	for i := 0; i < len(labels); i += width {
		label := string(labels[i : i+width])
		if _, ok := seen[label]; !ok {
			unique = append(unique, label...)
			seen[label] = struct{}{}
		}
	}
	return unique
}

func (n *FlowNode) growLabelLimit() {
	if len(n.labels) > 0 && len(n.labels)/len(n.address) > n.labelLimit {
		n.labelLimit *= 2
	}
}

// RawLabels returns the concatenated binary addresses from all active periods.
func (n *FlowNode) RawLabels() []byte {
	all := append([]byte(nil), n.history...)
	return n.compact(append(all, n.labels...))
}

// AgeBitMapToAgeList expands a path-length bitmap in ascending hop order.
func AgeBitMapToAgeList(age uint64) []uint64 {
	var ages []uint64
	for age != 0 {
		ages = append(ages, uint64(bits.TrailingZeros64(age)))
		age &= age - 1
	}
	return ages
}

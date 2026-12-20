package experiment

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"mftracer/flow"
	"mftracer/model"
)

const (
	nodeHeader       = "address,total_in,total_out,remaining,label_len,label\n"
	edgeHeader       = "pos,from,to,value,used_value,timestamp,tx_hash,age,age_list\n"
	topNodes         = 100
	unknownThreshold = 10_000
)

type resultFile struct {
	*bufio.Writer
	file *os.File
}

type results struct {
	prefix, dir string
	files       map[string]*resultFile
}

// Stage the reports next to their final paths so a failed trace leaves
// previous results intact. Each finished CSV is published by a rename.
func newResults(prefix string, reverse bool) (*results, error) {
	parent := filepath.Dir(prefix)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(parent, ".mftracer-")
	if err != nil {
		return nil, err
	}
	r := &results{prefix: prefix, dir: dir, files: make(map[string]*resultFile)}
	names := []string{"topn", "alln", "unknown", "stop", "alle"}
	if reverse {
		names = append(names, "alle.reversed")
	}
	for _, name := range names {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			return nil, errors.Join(err, r.close())
		}
		w := bufio.NewWriterSize(f, 256<<10)
		r.files[name] = &resultFile{w, f}
		if name == "alle" || name == "alle.reversed" {
			w.WriteString(edgeHeader)
		} else {
			w.WriteString(nodeHeader)
		}
	}
	return r, nil
}

func (r *results) close() error {
	var err error
	for _, w := range r.files {
		if w.file != nil {
			err = errors.Join(err, w.file.Close())
		}
	}
	return errors.Join(err, os.RemoveAll(r.dir))
}

func (r *results) publish() error {
	for _, w := range r.files {
		err := errors.Join(w.Flush(), w.file.Close())
		w.file = nil
		if err != nil {
			return err
		}
	}
	for name := range r.files {
		if err := os.Rename(filepath.Join(r.dir, name), r.prefix+"."+name+".csv"); err != nil {
			return err
		}
	}
	return nil
}

func (r *results) writeEdges(edges []flow.FlowDigest) error {
	all, reversed := r.files["alle"], r.files["alle.reversed"]
	for _, edge := range edges {
		t := edge.Transfer
		from, to := t.From.String(), t.To.String()
		var ages []byte
		for i, age := range flow.AgeBitMapToAgeList(edge.Age) {
			if i != 0 {
				ages = append(ages, '|')
			}
			ages = strconv.AppendUint(ages, age, 10)
		}
		value := float64(t.Value.Uint64()) / math.Pow10(model.DollarDecimals)
		fields := fmt.Sprintf("%.2f,%.2f,%s,%s,%d,%s\n", value, edge.UsedValue, t.Timestamp, t.TxHash.Hex(), edge.Age, ages)
		if _, err := fmt.Fprintf(all, "%d,%s,%s,%s", t.Pos, from, to, fields); err != nil {
			return err
		}
		if reversed != nil {
			if _, err := fmt.Fprintf(reversed, "%d,%s,%s,%s", t.Pos, to, from, fields); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *results) writeNodes(g *flow.FlowGraph) error {
	nodes := make([]*flow.FlowNode, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool {
		a, b := nodes[i], nodes[j]
		x, y := a.TotalI()-a.TotalO(), b.TotalI()-b.TotalO()
		if x == y {
			return a.Address() < b.Address()
		}
		return x > y
	})

	unknownCount, unknownVolume := 0, 0.0
	for i, n := range nodes {
		address := n.Address()
		balance := n.TotalI() - n.TotalO()
		raw := n.RawLabels()
		var labels strings.Builder
		for j := 0; j < len(raw); j += len(address) {
			labels.WriteString(model.Address(raw[j : j+len(address)]).String())
			labels.WriteByte('|')
		}
		line := fmt.Sprintf("%s,%.2f,%.2f,%.2f,%d,\"%s\"\n", model.Address(address).String(),
			n.TotalI(), n.TotalO(), balance, len(raw)/len(address), labels.String())
		if _, err := r.files["alln"].WriteString(line); err != nil {
			return err
		}
		if i < topNodes {
			if _, err := r.files["topn"].WriteString(line); err != nil {
				return err
			}
		}
		if g.IsDestination(address) {
			if _, err := r.files["stop"].WriteString(line); err != nil {
				return err
			}
		} else if balance > unknownThreshold && !g.IsSource(address) {
			if _, err := r.files["unknown"].WriteString(line); err != nil {
				return err
			}
			unknownCount++
			unknownVolume += balance
		}
	}
	slog.Info("Wrote node reports", "nodes", len(nodes), "unknown_count", unknownCount, "unknown_volume", unknownVolume)
	return nil
}

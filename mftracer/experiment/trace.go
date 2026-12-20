// Package experiment runs MFTracer's light USDT tracing pipeline.
package experiment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"

	"mftracer/flow"
	"mftracer/graph"
	"mftracer/model"
	"mftracer/search"
)

// TraceDownstreamLight traces USDT across block partitions [start, end).
// Set reverse for upstream tracing. The target, allowed and forbidden files
// are optional. Configuration is loaded from config.toml in the working directory.
func TraceDownstreamLight(start, end uint16, reverse bool, source, target, allowed, forbidden, prefix string) (err error) {
	if start >= end || prefix == "" {
		return errors.New("a nonempty block range and output prefix are required")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	window, err := flow.WindowFromEnv()
	if err != nil {
		return err
	}
	in, err := readInputs(source, target, allowed, forbidden)
	if err != nil {
		return err
	}

	db, err := graph.Open(cfg.Database.Path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	if err := os.MkdirAll(cfg.Database.Cache, 0o755); err != nil {
		return err
	}
	cache, err := os.MkdirTemp(cfg.Database.Cache, "mftracer-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(cache)) }()

	out, err := newResults(prefix, reverse)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.close()) }()

	slog.Info("Searching transfer graphs", "start", start, "end", end, "reverse", reverse, "sources", len(in.sources))
	ctx := context.Background()
	if err := prepareGraphs(ctx, db, cache, start, end, reverse, cfg.Search, in); err != nil {
		return err
	}
	// Release the partition indexes before materializing individual transfers.
	runtime.GC()

	// The light experiment leaves source labeling disabled.
	fg := flow.NewFlowGraph(flow.Config{
		Threshold:  cfg.Flow.Threshold,
		AgeLimit:   cfg.Flow.AgeLimit,
		LabelLimit: cfg.Flow.LabelLimit,
		Window:     window,
	}, addressKeys(in.sources), addressKeys(in.targets))
	for offset := range end - start {
		id := start + offset
		if reverse {
			id = end - 1 - offset
		}
		mg, err := readGraph(cache, id)
		if err != nil {
			return err
		}
		transfers, err := db.Transfers(ctx, mg, id, model.USDTAddress)
		if err != nil {
			return err
		}
		digests, err := fg.Process(transfers, reverse)
		if err != nil {
			return fmt.Errorf("process partition %d: %w", id, err)
		}
		if err := out.writeEdges(digests); err != nil {
			return err
		}
		slog.Info("Processed partition", "id", id, "transfers", len(transfers), "traced", len(digests))
	}
	if err := out.writeNodes(fg); err != nil {
		return err
	}
	if err := out.publish(); err != nil {
		return err
	}
	slog.Info("Trace completed", "volume", fg.TotalVolume(), "remaining", fg.TotalRemaining(), "output", prefix)
	return nil
}

func prepareGraphs(ctx context.Context, db *graph.GraphDB, cache string, start, end uint16, reverse bool, cfg model.SearchConfig, in inputs) error {
	parts, err := db.Subgraphs(ctx, start, end, model.USDTAddress)
	if err != nil {
		return err
	}
	graphs := search.GetMainGraphPrune(parts, in.sources, in.targets, in.allowed, in.forbidden, reverse, cfg, 20)
	for i, g := range graphs {
		if err := writeGraph(cache, start+uint16(i), g); err != nil {
			return err
		}
		graphs[i] = nil
	}
	return nil
}

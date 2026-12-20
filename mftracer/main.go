// Command mftracer builds local TRON graphs and traces USDT flows.
package main

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"os"

	"mftracer/experiment"
	"mftracer/graph"

	"github.com/BurntSushi/toml"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "build" {
		if err := build(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "mftracer build:", err)
			os.Exit(1)
		}
		return
	}
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Build: mftracer build -input FILE [-db DIR]")
		fmt.Fprintln(os.Stderr, "Trace: mftracer -start ID -end ID -source FILE -out PREFIX [options]")
		flag.PrintDefaults()
	}
	start := flag.Int("start", -1, "first block partition ID (inclusive)")
	end := flag.Int("end", -1, "last block partition boundary (exclusive)")
	reverse := flag.Bool("reverse", false, "trace upstream from the source addresses")
	sources := flag.String("source", "", "source address file (required)")
	targets := flag.String("destination", "", "optional target address file for pruning")
	allowed := flag.String("allowed", "", "addresses exempt from the degree limit")
	forbidden := flag.String("forbidden", "", "addresses where expansion stops")
	out := flag.String("out", "", "output path prefix (required)")
	flag.Parse()
	if flag.NArg() != 0 || *start < 0 || *end <= *start || *end > math.MaxUint16 || *sources == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := experiment.TraceDownstreamLight(uint16(*start), uint16(*end), *reverse,
		*sources, *targets, *allowed, *forbidden, *out); err != nil {
		fmt.Fprintln(os.Stderr, "mftracer:", err)
		os.Exit(1)
	}
}

func build(args []string) error {
	flags := flag.NewFlagSet("mftracer build", flag.ContinueOnError)
	input := flags.String("input", "", "USDT CSV with block,from,to,amount columns or - for stdin")
	dir := flags.String("db", "", "dataset directory containing db/ (defaults to database.path in config.toml or data/graph)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *input == "" {
		return errors.New("usage: mftracer build -input FILE [-db DIR]")
	}
	if *dir == "" {
		var cfg struct{ Database struct{ Path string } }
		_, err := toml.DecodeFile("config.toml", &cfg)
		switch {
		case errors.Is(err, os.ErrNotExist):
			*dir = "data/graph"
		case err != nil:
			return err
		case cfg.Database.Path == "":
			return errors.New("missing database.path in config.toml, specify -db DIR")
		default:
			*dir = cfg.Database.Path
		}
	}
	f := os.Stdin
	if *input != "-" {
		var err error
		f, err = os.Open(*input)
		if err != nil {
			return err
		}
		defer f.Close()
	}
	stats, err := graph.BuildCSV(f, *dir)
	if err != nil {
		return err
	}
	fmt.Printf("Built %s/db with %d transfers. Trace with -start %d -end %d\n", *dir, stats.Transfers, stats.Start, stats.End)
	return nil
}

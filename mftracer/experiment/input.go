package experiment

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"mftracer/model"

	"github.com/BurntSushi/toml"
)

type config struct {
	Database struct {
		Path  string `toml:"path"`
		Cache string `toml:"cache"`
	} `toml:"database"`
	Search model.SearchConfig `toml:"search"`
	Flow   struct {
		Threshold  float64 `toml:"activate_threshold"`
		AgeLimit   int     `toml:"age_limit"`
		LabelLimit int     `toml:"label_limit"`
	} `toml:"flow"`
}

func loadConfig() (config, error) {
	var c config
	if _, err := toml.DecodeFile("config.toml", &c); err != nil {
		return c, fmt.Errorf("load config.toml: %w", err)
	}
	switch {
	case c.Database.Path == "" || c.Database.Cache == "":
		return c, errors.New("database.path and database.cache are required")
	case c.Search.Depth < 1 || c.Search.Depth > math.MaxUint8:
		return c, errors.New("search.depth must be between 1 and 255")
	case c.Search.OutDegreeLimit < 0 || uint64(c.Search.OutDegreeLimit) > math.MaxUint32:
		return c, errors.New("search.out_degree_limit must be a non-negative uint32")
	case c.Flow.AgeLimit < 1 || c.Flow.AgeLimit > 63:
		return c, errors.New("flow.age_limit must be between 1 and 63")
	case math.IsNaN(c.Flow.Threshold) || math.IsInf(c.Flow.Threshold, 0) || c.Flow.Threshold < 0:
		return c, errors.New("flow.activate_threshold must be finite and non-negative")
	case c.Flow.LabelLimit < 0:
		return c, errors.New("flow.label_limit must be non-negative")
	}
	return c, nil
}

type inputs struct {
	sources, targets, allowed, forbidden []model.Address
}

func readInputs(source, target, allowed, forbidden string) (inputs, error) {
	var in inputs
	var err error
	if in.sources, err = readAddresses(source, nil); err != nil {
		return in, err
	}
	if len(in.sources) == 0 {
		return in, errors.New("at least one source address is required")
	}

	// Seeds always take precedence over targets and expansion stops.
	seeds := make(map[string]struct{}, len(in.sources))
	for _, addr := range in.sources {
		seeds[string(addr)] = struct{}{}
	}
	if in.targets, err = readAddresses(target, seeds); err != nil {
		return in, err
	}
	if in.allowed, err = readAddresses(allowed, nil); err != nil {
		return in, err
	}
	in.forbidden, err = readAddresses(forbidden, seeds)
	return in, err
}

func readAddresses(path string, exclude map[string]struct{}) ([]model.Address, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = 1
	var addrs []model.Address
	for {
		row, err := r.Read()
		if err == io.EOF {
			return addrs, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		s := strings.TrimSpace(strings.TrimPrefix(row[0], "\ufeff"))
		if s == "" || s == "address" {
			continue
		}
		a, err := model.Base58ToAddress(s)
		if err != nil {
			line, _ := r.FieldPos(0)
			return nil, fmt.Errorf("%s:%d: invalid TRON address: %w", path, line, err)
		}
		if _, skip := exclude[string(a)]; !skip {
			addrs = append(addrs, a)
		}
	}
}

func addressKeys(addrs []model.Address) []string {
	keys := make([]string, len(addrs))
	for i, addr := range addrs {
		keys[i] = string(addr)
	}
	return keys
}

package flow

import (
	"fmt"
	"os"
	"strconv"
)

// Window limits propagation to positions in [min, max). Both bounds are
// optional. A position encodes the block number and transaction index.
type Window struct {
	min, max *uint64
}

// WindowFromEnv reads the observation window used by the paper's RQ2 runs.
func WindowFromEnv() (Window, error) {
	minPos, err := readPosition("RQ2_TRACE_MIN_POS")
	if err != nil {
		return Window{}, err
	}
	maxPos, err := readPosition("RQ2_TRACE_MAX_POS")
	if err != nil {
		return Window{}, err
	}
	return Window{min: minPos, max: maxPos}, nil
}

func readPosition(name string) (*uint64, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return nil, nil
	}
	pos, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &pos, nil
}

func (w Window) contains(pos uint64) bool {
	return (w.min == nil || pos >= *w.min) && (w.max == nil || pos < *w.max)
}

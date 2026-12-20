package experiment

import (
	"encoding/gob"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"mftracer/search"
)

// Persist only the selected edge pairs. This lets the flow phase read one
// partition at a time while retaining node balances across the entire trace.
func cachePath(dir string, id uint16) string {
	return filepath.Join(dir, fmt.Sprintf("%05d.mgob", id))
}

func writeGraph(dir string, id uint16, g search.MainGraph) error {
	f, err := os.Create(cachePath(dir, id))
	if err != nil {
		return err
	}
	err = gob.NewEncoder(f).Encode(g)
	return errors.Join(err, f.Close())
}

func readGraph(dir string, id uint16) (search.MainGraph, error) {
	f, err := os.Open(cachePath(dir, id))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var g search.MainGraph
	if err := gob.NewDecoder(f).Decode(&g); err != nil {
		return nil, fmt.Errorf("decode partition %d: %w", id, err)
	}
	return g, nil
}

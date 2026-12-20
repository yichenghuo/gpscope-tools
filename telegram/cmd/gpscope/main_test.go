package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotd/td/tgerr"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestSeedFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "seeds.txt")
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("# example\n \n@Example_Group\n")
	links, err := readSeeds(file)
	if err != nil || len(links) != 1 || links[0].Value != "example_group" {
		t.Fatalf("seed parsing failed, %v", err)
	}
	write("@Example_Group\nnot a valid seed\n")
	if _, err := readSeeds(file); err == nil || err.Error() != "invalid seed on line 2" {
		t.Fatalf("missing redacted line number, %v", err)
	}
}

func TestSafeError(t *testing.T) {
	for _, err := range []error{
		errors.New("connection with sensitive_input failed"),
		&pgconn.PgError{Code: "23502", Detail: "sensitive_input"},
		tgerr.New(400, "sensitive_input"),
	} {
		if strings.Contains(safeError("failed", err).Error(), "sensitive_input") {
			t.Fatal("a diagnostic exposed the raw error")
		}
	}
}

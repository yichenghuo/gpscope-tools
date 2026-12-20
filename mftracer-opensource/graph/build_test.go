package graph

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mftracer/model"
	"mftracer/search"
)

func TestBuildUnsortedCSV(t *testing.T) {
	const other = "TAF8dttxK5iPKbvYC626aDBytrWANpLRXp"
	var csv strings.Builder
	csv.WriteString("block,from,to,amount\n")
	fmt.Fprintf(&csv, "2000002,%s,%s,2\n", csvRecipient, other)
	fmt.Fprintf(&csv, "20,%s,%s,100.000001\n", csvSender, csvRecipient)
	fmt.Fprintf(&csv, "5,%s,%s,1\n", csvSender, csvRecipient)
	fmt.Fprintf(&csv, "20,%s,%s,10\n", csvSender, other)
	fmt.Fprintf(&csv, "20,%s,%s,1.5\n", csvSender, csvRecipient)
	dir := t.TempDir()
	stats, err := BuildCSV(strings.NewReader(csv.String()), dir)
	if err != nil || stats != (BuildStats{Start: 0, End: 3, Transfers: 5}) {
		t.Fatalf("build returned %+v, %v", stats, err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	parts, err := db.Subgraphs(t.Context(), stats.Start, stats.End, model.USDTAddress)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(parts[0].NodePtrs, []uint32{0, 2, 2, 2}) || !slices.Equal(parts[0].Columns, []uint32{1, 2}) ||
		!slices.Equal(parts[0].Timestamps, [][2]uint32{{5, 20}, {20, 20}}) ||
		!slices.Equal(parts[1].NodePtrs, []uint32{0}) || !slices.Equal(parts[2].Timestamps, [][2]uint32{{2, 2}}) {
		t.Fatalf("unexpected indexes: %+v, %+v, %+v", parts[0], parts[1], parts[2])
	}
	ts, err := db.Transfers(t.Context(), search.MainGraph{0: {1: {}}}, 0, model.USDTAddress)
	if err != nil || len(ts) != 3 {
		t.Fatalf("read %d transfers, err %v", len(ts), err)
	}
	// The transfer to another recipient took index 1 in block 20.
	if ts[0].Pos != 5<<16 || ts[1].Pos != 20<<16 || ts[2].Pos != 20<<16|2 || ts[1].Value.Int64() != 100000001 {
		t.Fatal("wrong position, order or amount")
	}
}

func TestBuildContinuation(t *testing.T) {
	var csv strings.Builder
	csv.WriteString("block,index,from,to,amount\n")
	for i := transfersPerRecord; i >= 0; i-- {
		fmt.Fprintf(&csv, "3,%d,%s,%s,1\n", i, csvSender, csvRecipient)
	}
	dir := t.TempDir()
	if _, err := BuildCSV(strings.NewReader(csv.String()), dir); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ts, err := db.Transfers(t.Context(), search.MainGraph{0: {1: {}}}, 0, model.USDTAddress)
	if err != nil || len(ts) != transfersPerRecord+1 {
		t.Fatalf("read %d transfers, err %v", len(ts), err)
	}
	for i, tx := range ts {
		if tx.Pos != 3<<16|uint64(i) {
			t.Fatalf("transfer %d has position %d", i, tx.Pos)
		}
	}
}

func TestBuildFailureAndRetry(t *testing.T) {
	dir := t.TempDir()
	header := "block,index,from,to,amount\n"
	first := fmt.Sprintf("8,1,%s,%s,50\n", csvSender, csvRecipient)
	conflict := fmt.Sprintf("8,1,%s,%s,20\n", csvRecipient, csvSender)
	for _, data := range []string{header, header + first + conflict, header + first + "bad,row\n"} {
		if _, err := BuildCSV(strings.NewReader(data), dir); err == nil {
			t.Fatal("accepted invalid input")
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatalf("failed build left files %v, err %v", files, err)
		}
	}
	if _, err := BuildCSV(strings.NewReader(header+first), dir); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(dir, "db", "CURRENT")
	before, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := BuildCSV(strings.NewReader(header+conflict), dir); err == nil {
		t.Fatal("accepted an existing database")
	}
	if after, err := os.ReadFile(current); err != nil || !slices.Equal(before, after) {
		t.Fatal("existing database was modified")
	}
}

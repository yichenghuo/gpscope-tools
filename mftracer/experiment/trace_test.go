package experiment

import (
	"bytes"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"mftracer/graph"

	"github.com/cockroachdb/pebble"
)

// The fixture was encoded with the original graph writer. A sends 20,000
// USDT to B in partition 7. B sends 5,000 to C in partition 8, where B has
// a different node ID. Each line holds a hex-encoded Pebble key and value.
const (
	a = "TA4Wt1DUCqz6YegbnsmqsWC5uUfbdBqPxm"
	b = "TA9pkx4DFxrEw8JZzUtyDrh2uAat1LDuJL"
	c = "TAF8dttxK5iPKbvYC626aDBytrWANpLRXp"
)

func setupTrace(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile("testdata/graph.hex")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	db, err := pebble.Open("graph/db", &pebble.Options{})
	if err != nil {
		t.Fatal(err)
	}
	decode := func(s string) []byte {
		raw, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for line := range strings.Lines(string(data)) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			t.Fatal("invalid graph fixture")
		}
		if err := db.Set(decode(key), decode(value), pebble.NoSync); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	setupTraceFiles(t)
}

func setupTraceFiles(t *testing.T) {
	t.Helper()
	t.Setenv("RQ2_TRACE_MIN_POS", "")
	t.Setenv("RQ2_TRACE_MAX_POS", "")
	if err := os.Mkdir("cache", 0o700); err != nil {
		t.Fatal(err)
	}
	for file, contents := range map[string]string{
		"cache/keep": "unrelated file",
		"a.csv":      "address\n" + a + "\n",
		"c.csv":      c + "\n",
		"config.toml": `[database]
path = "graph"
cache = "cache"
[search]
out_degree_limit = 100
depth = 10
[flow]
activate_threshold = 100
age_limit = 10
label_limit = 2000
`,
	} {
		if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTraceDownstreamLight(t *testing.T) {
	setupTrace(t)
	checkTraceReports(t)
}

// The public CSV example must yield the same reports as the original writer.
func TestTraceFromCSV(t *testing.T) {
	f, err := os.Open("../examples/transfers.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	t.Chdir(t.TempDir())
	if _, err := graph.BuildCSV(f, "graph"); err != nil {
		t.Fatal(err)
	}
	setupTraceFiles(t)
	checkTraceReports(t)
}

func checkTraceReports(t *testing.T) {
	t.Helper()
	// A seed in the forbidden list is still allowed to expand.
	if err := TraceDownstreamLight(7, 9, false, "a.csv", "c.csv", "a.csv", "a.csv", "out/down"); err != nil {
		t.Fatal(err)
	}
	if err := TraceDownstreamLight(7, 9, true, "c.csv", "", "c.csv", "", "out/up"); err != nil {
		t.Fatal(err)
	}

	const nodes = "address,total_in,total_out,remaining,label_len,label\n"
	const edges = "pos,from,to,value,used_value,timestamp,tx_hash,age,age_list\n"
	const unknown = b + ",20000.00,5000.00,15000.00,0,\"\"\n"
	const stop = c + ",5000.00,0.00,5000.00,0,\"\"\n"
	const down = nodes + unknown + stop + a + ",0.00,20000.00,-20000.00,0,\"\"\n"
	const up = nodes + a + ",5000.00,0.00,5000.00,0,\"\"\n" + b + ",5000.00,5000.00,0.00,0,\"\"\n" + c + ",0.00,5000.00,-5000.00,0,\"\"\n"
	tx1 := ",2024-01-01T00:00:00Z,0x" + strings.Repeat("01", 32)
	tx2 := ",2024-01-02T00:00:00Z,0x" + strings.Repeat("02", 32)
	for file, want := range map[string]string{
		"down.alln":    down,
		"down.topn":    down,
		"down.unknown": nodes + unknown,
		"down.stop":    nodes + stop,
		"down.alle": edges + "458758553601," + a + "," + b + ",20000.00,20000.00" + tx1 + ",2,1\n" +
			"524294619137," + b + "," + c + ",5000.00,5000.00" + tx2 + ",4,2\n",
		"up.alln":    up,
		"up.topn":    up,
		"up.unknown": nodes,
		"up.stop":    nodes,
		"up.alle": edges + "524294619137," + b + "," + c + ",5000.00,5000.00" + tx2 + ",2,1\n" +
			"458758553601," + a + "," + b + ",20000.00,5000.00" + tx1 + ",4,2\n",
		"up.alle.reversed": edges + "524294619137," + c + "," + b + ",5000.00,5000.00" + tx2 + ",2,1\n" +
			"458758553601," + b + "," + a + ",20000.00,5000.00" + tx1 + ",4,2\n",
	} {
		got, err := os.ReadFile("out/" + file + ".csv")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, []byte(want)) {
			t.Errorf("%s\ngot\n%s\nwant\n%s", file, got, want)
		}
	}
	entries, err := os.ReadDir("cache")
	if err != nil || len(entries) != 1 || entries[0].Name() != "keep" {
		t.Fatalf("unexpected cache contents %v, error %v", entries, err)
	}
}

func TestMissingPartition(t *testing.T) {
	setupTrace(t)
	if err := os.WriteFile("trace.alle.csv", []byte("previous report"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := TraceDownstreamLight(7, 10, false, "a.csv", "", "", "", "trace"); err == nil {
		t.Fatal("accepted a missing partition")
	}
	if data, err := os.ReadFile("trace.alle.csv"); err != nil || string(data) != "previous report" {
		t.Fatal("failed trace replaced the previous report")
	}
}

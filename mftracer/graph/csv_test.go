package graph

import (
	"bytes"
	"io"
	"math"
	"strings"
	"testing"

	"mftracer/model"
)

const (
	csvSender    = "TA4Wt1DUCqz6YegbnsmqsWC5uUfbdBqPxm"
	csvRecipient = "TA9pkx4DFxrEw8JZzUtyDrh2uAat1LDuJL"
)

func TestTransferCSV(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	data := "\ufeff\"Amount\", to, from,block,INDEX,extra,timestamp,tx_hash\r\n" +
		"9223372036854.775807," + csvRecipient + ", " + csvSender + ",65534999999,65535,x,\"2024-01-01T00:00:00,25Z\",0x" + hash + "\r\n"
	c, err := newTransferCSV(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tx, line, err := c.next()
	if err != nil {
		t.Fatal(err)
	}
	if !c.indexed || line != 2 || tx.Pos != 65534999999<<16|65535 || tx.Value.Int64() != math.MaxInt64 ||
		tx.From.String() != csvSender || tx.To.String() != csvRecipient || !bytes.Equal(tx.Token, model.USDTAddress) ||
		tx.Timestamp != "2024-01-01T00:00:00.25Z" || tx.TxHash.Hex() != "0x"+hash {
		t.Fatalf("unexpected transfer on line %d: %+v", line, tx)
	}
	if _, _, err := c.next(); err != io.EOF {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestMinimalTransferCSV(t *testing.T) {
	c, err := newTransferCSV(strings.NewReader("block,from,to,amount\n\n9," + csvSender + "," + csvRecipient + ",0.000001"))
	if err != nil {
		t.Fatal(err)
	}
	tx, line, err := c.next()
	if err != nil {
		t.Fatal(err)
	}
	if c.indexed || line != 3 || tx.Pos != 9<<16 || tx.Value.Int64() != 1 || tx.Timestamp != "" || tx.TxHash != [32]byte{} {
		t.Fatalf("unexpected transfer on line %d: %+v", line, tx)
	}
}

func TestInvalidTransferCSV(t *testing.T) {
	for _, header := range []string{"", "block,from,to", "block,from,to,amount,AMOUNT"} {
		if _, err := newTransferCSV(strings.NewReader(header)); err == nil {
			t.Errorf("accepted header %q", header)
		}
	}
	header := []string{"block", "from", "to", "amount", "index", "timestamp", "tx_hash"}
	for _, bad := range []struct {
		i     int
		value string
	}{
		{0, "65535000000"}, {1, "bad"}, {2, csvRecipient[:33] + "M"},
		{3, "0"}, {3, "-1"}, {3, "1e3"}, {3, "0.0000001"}, {3, "9223372036854.775808"},
		{4, ""}, {4, "65536"}, {5, "2024"}, {6, "0x10"}, {6, strings.Repeat("z", 64)},
	} {
		row := []string{"1", csvSender, csvRecipient, "2.5", "3", "", ""}
		row[bad.i] = bad.value
		c, err := newTransferCSV(strings.NewReader(strings.Join(header, ",") + "\n" + strings.Join(row, ",")))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.next(); err == nil || !strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), header[bad.i]) {
			t.Errorf("expected field and line for %s=%q, got %v", header[bad.i], bad.value, err)
		}
	}
}

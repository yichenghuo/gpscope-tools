package graph

import (
	"bufio"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"mftracer/model"
)

type transferCSV struct {
	reader  *csv.Reader
	columns map[string]int
	indexed bool
}

func newTransferCSV(r io.Reader) (*transferCSV, error) {
	// Remove a UTF-8 BOM before parsing, including for quoted headers.
	b := bufio.NewReader(r)
	if start, _ := b.Peek(3); string(start) == "\ufeff" {
		b.Discard(3)
	}
	reader := csv.NewReader(b)
	reader.TrimLeadingSpace = true
	reader.ReuseRecord = true
	header, err := reader.Read()
	if err == io.EOF {
		return nil, errors.New("CSV line 1: missing header")
	}
	if err != nil {
		return nil, fmt.Errorf("CSV header: %w", err)
	}
	line, _ := reader.FieldPos(0)
	columns := make(map[string]int, len(header))
	for i, name := range header {
		name = strings.ToLower(strings.TrimSpace(name))
		if _, exists := columns[name]; exists {
			return nil, fmt.Errorf("CSV line %d: duplicate column %q", line, name)
		}
		columns[name] = i
	}
	for _, name := range []string{"block", "from", "to", "amount"} {
		if _, ok := columns[name]; !ok {
			return nil, fmt.Errorf("CSV line %d: missing column %q", line, name)
		}
	}
	_, indexed := columns["index"]
	return &transferCSV{reader: reader, columns: columns, indexed: indexed}, nil
}

func (c *transferCSV) next() (*model.Transfer, int, error) {
	row, err := c.reader.Read()
	if err != nil {
		return nil, 0, err
	}
	line, _ := c.reader.FieldPos(0)
	field := func(name string) string {
		if i, ok := c.columns[name]; ok {
			return strings.TrimSpace(row[i])
		}
		return ""
	}

	// The exclusive end of a trace must still fit in a uint16.
	const maxBlock = math.MaxUint16*blocksPerPartition - 1
	block, err := strconv.ParseUint(field("block"), 10, 64)
	if err != nil || block > maxBlock {
		return nil, line, fmt.Errorf("CSV line %d: block must be an integer between 0 and %d", line, maxBlock)
	}
	t := &model.Transfer{Pos: block << 16, Token: model.USDTAddress}
	if c.indexed {
		index, err := strconv.ParseUint(field("index"), 10, 16)
		if err != nil {
			return nil, line, fmt.Errorf("CSV line %d: index must be an integer between 0 and 65535", line)
		}
		t.Pos |= index
	}
	t.From, err = model.Base58ToAddress(field("from"))
	if err != nil {
		return nil, line, fmt.Errorf("CSV line %d: invalid from address: %w", line, err)
	}
	t.To, err = model.Base58ToAddress(field("to"))
	if err != nil {
		return nil, line, fmt.Errorf("CSV line %d: invalid to address: %w", line, err)
	}
	t.Value, err = parseAmount(field("amount"))
	if err != nil {
		return nil, line, fmt.Errorf("CSV line %d: amount: %w", line, err)
	}
	if stamp := field("timestamp"); stamp != "" {
		instant, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return nil, line, fmt.Errorf("CSV line %d: timestamp must be RFC3339: %w", line, err)
		}
		t.Timestamp = instant.Format(time.RFC3339Nano)
	}
	if hash := field("tx_hash"); hash != "" {
		if len(hash) >= 2 && strings.EqualFold(hash[:2], "0x") {
			hash = hash[2:]
		}
		if len(hash) != 2*len(t.TxHash) {
			return nil, line, fmt.Errorf("CSV line %d: tx_hash must contain 64 hex digits", line)
		}
		if _, err := hex.Decode(t.TxHash[:], []byte(hash)); err != nil {
			return nil, line, fmt.Errorf("CSV line %d: invalid tx_hash: %w", line, err)
		}
	}
	return t, line, nil
}

// Convert decimal USDT directly to integer micro-units, preserving every digit.
func parseAmount(s string) (*big.Int, error) {
	whole, fraction, dot := strings.Cut(s, ".")
	if whole == "" || (dot && fraction == "") || len(fraction) > model.DollarDecimals {
		return nil, errors.New("expected a decimal with up to six fractional digits")
	}
	digits := whole + fraction + strings.Repeat("0", model.DollarDecimals-len(fraction))
	units, err := strconv.ParseUint(digits, 10, 63)
	if err != nil || units == 0 {
		return nil, errors.New("expected a positive USDT value that fits in signed 64-bit micro-units")
	}
	return big.NewInt(int64(units)), nil
}

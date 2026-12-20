// Package model contains the TRON data shared by graph search and flow tracing.
package model

import (
	"math/big"
	"slices"

	"github.com/fbsobreira/gotron-sdk/pkg/common"
)

const DollarDecimals = 6

var USDTAddress, _ = Base58ToAddress("TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t")

// Address holds the 21 raw bytes used as graph keys, including the TRON prefix.
type Address []byte

func Base58ToAddress(s string) (Address, error) {
	return common.DecodeCheck(s)
}

func BytesToAddress(b []byte) Address {
	return slices.Clone(b)
}

func (a Address) Bytes() []byte {
	return a
}

func (a Address) String() string {
	// EncodeCheck appends a checksum. Keep adjacent addresses in a shared
	// buffer intact by limiting the capacity of its input.
	return common.EncodeCheck(a[:len(a):len(a)])
}

type Transfer struct {
	Pos       uint64 // block height << 16 | index
	From      Address
	To        Address
	Token     Address
	Value     *big.Int // raw token units
	Timestamp string
	TxHash    common.Hash
}

type SearchConfig struct {
	OutDegreeLimit int `toml:"out_degree_limit"`
	Depth          int `toml:"depth"`
}

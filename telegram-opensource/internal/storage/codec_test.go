package storage_test

import (
	"bytes"
	"strings"
	"testing"

	"gpscope/internal/storage"
)

func TestPayloadCodecRoundTrip(t *testing.T) {
	original := []byte(strings.Repeat("compressible payload ", 100))
	encoded, codec, size, err := storage.EncodePayload(original)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) >= len(original) || codec == storage.PayloadRaw {
		t.Fatalf("payload was not compressed: codec=%d stored=%d original=%d", codec, len(encoded), len(original))
	}
	decoded, err := storage.DecodePayload(encoded, codec, size)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, original) {
		t.Fatal("decoded payload differs from original")
	}
}

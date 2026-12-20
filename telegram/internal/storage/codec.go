package storage

import (
	"fmt"
	"sync"

	"github.com/klauspost/compress/zstd"
)

const (
	PayloadRaw  uint8 = 0
	PayloadZstd uint8 = 1
)

var encoders sync.Pool
var decoders sync.Pool

func EncodePayload(value []byte) ([]byte, uint8, int64, error) {
	size := int64(len(value))
	if len(value) < 64 {
		return append([]byte(nil), value...), PayloadRaw, size, nil
	}
	pooled := encoders.Get()
	var encoder *zstd.Encoder
	if pooled == nil {
		var err error
		encoder, err = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderCRC(false))
		if err != nil {
			return nil, 0, 0, err
		}
	} else {
		encoder = pooled.(*zstd.Encoder)
	}
	compressed := encoder.EncodeAll(value, nil)
	encoders.Put(encoder)
	if len(compressed) >= len(value) {
		return append([]byte(nil), value...), PayloadRaw, size, nil
	}
	return compressed, PayloadZstd, size, nil
}

func DecodePayload(value []byte, codec uint8, size int64) ([]byte, error) {
	if codec == PayloadRaw {
		if int64(len(value)) != size {
			return nil, fmt.Errorf("stored payload size %d, expected %d", len(value), size)
		}
		return append([]byte(nil), value...), nil
	}
	if codec != PayloadZstd {
		return nil, fmt.Errorf("unsupported stored payload codec %d", codec)
	}
	pooled := decoders.Get()
	var decoder *zstd.Decoder
	if pooled == nil {
		var err error
		decoder, err = zstd.NewReader(nil)
		if err != nil {
			return nil, err
		}
	} else {
		decoder = pooled.(*zstd.Decoder)
	}
	decoded, err := decoder.DecodeAll(value, make([]byte, 0, size))
	decoders.Put(decoder)
	if err != nil {
		return nil, err
	}
	if int64(len(decoded)) != size {
		return nil, fmt.Errorf("decoded payload size %d, expected %d", len(decoded), size)
	}
	return decoded, nil
}

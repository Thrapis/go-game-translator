// Package kraken reads independently encoded Oodle Kraken blocks.
package kraken

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

const maxBlockSize = 256 << 10

// ErrCompressedPayload indicates that a block uses an unimplemented coding mode.
var ErrCompressedPayload = errors.New("unsupported Kraken coding mode")

// DecodeBlock decodes one independently framed block with a known output size.
// Only supported coding modes are accepted.
func DecodeBlock(src []byte, size int) ([]byte, error) {
	if size <= 0 || size > maxBlockSize {
		return nil, fmt.Errorf("invalid Kraken output size %d", size)
	}
	if len(src) < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	if src[0]&0x3f != 0x0c || src[1]&0x7f != 6 {
		return nil, fmt.Errorf("invalid Kraken block header %02x %02x", src[0], src[1])
	}
	stored := src[0]&0x40 != 0
	checksummed := src[1]&0x80 != 0
	src = src[2:]
	if stored {
		return storedBytes(src, size)
	}
	if len(src) < 3 {
		return nil, io.ErrUnexpectedEOF
	}
	header := uint24(src)
	src = src[3:]
	const lengthMask = (1 << 18) - 1
	if header == 1<<18|lengthMask {
		if len(src) != 1 {
			return nil, fmt.Errorf("expected one Kraken fill byte, got %d", len(src))
		}
		return bytes.Repeat(src, size), nil
	}
	length := (header & lengthMask) + 1
	if length > size {
		return nil, fmt.Errorf("invalid Kraken quantum size %d for output size %d", length, size)
	}
	if checksummed {
		return nil, errors.New("checksummed Kraken quanta are unsupported")
	}
	if len(src) != length {
		return nil, fmt.Errorf("expected %d Kraken payload bytes, got %d", length, len(src))
	}
	if length == size {
		return storedBytes(src, size)
	}
	return decodeQuantum(src, size)
}

func decodeQuantum(src []byte, size int) ([]byte, error) {
	const maxChunkSize = 128 << 10
	out := make([]byte, 0, size)
	for len(out) < size {
		want := min(maxChunkSize, size-len(out))
		if len(src) < 3 {
			return nil, io.ErrUnexpectedEOF
		}
		if src[0]&0x80 == 0 {
			array, used, err := decodeArray(src, want)
			if err != nil {
				return nil, err
			}
			if len(array) != want {
				return nil, fmt.Errorf("Kraken entropy chunk decoded %d bytes; expected %d", len(array), want)
			}
			out = append(out, array...)
			src = src[used:]
			continue
		}
		header := uint24(src)
		packed := header & 0x7ffff
		mode := (header >> 19) & 15
		src = src[3:]
		if packed > len(src) {
			return nil, io.ErrUnexpectedEOF
		}
		if packed < want {
			var err error
			out, err = decodeLZ(out, src[:packed], want, mode)
			if err != nil {
				return nil, fmt.Errorf("LZ mode %d: %w", mode, err)
			}
		} else if packed != want || mode != 0 {
			return nil, fmt.Errorf("invalid stored Kraken chunk: mode %d, size %d", mode, packed)
		} else {
			out = append(out, src[:packed]...)
		}
		src = src[packed:]
	}
	if len(src) != 0 {
		return nil, fmt.Errorf("%d trailing bytes in Kraken quantum", len(src))
	}
	return out, nil
}

func storedBytes(src []byte, size int) ([]byte, error) {
	if len(src) != size {
		return nil, fmt.Errorf("expected %d stored Kraken bytes, got %d", size, len(src))
	}
	return bytes.Clone(src), nil
}

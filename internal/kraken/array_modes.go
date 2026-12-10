package kraken

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
)

func decodeRLE(src []byte, size, depth int) ([]byte, error) {
	if len(src) == 1 {
		return bytes.Repeat(src, size), nil
	}
	if len(src) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	if src[0] == 0 {
		src = src[1:]
	} else {
		prefix, used, err := decodeArrayDepth(src, maxBlockSize, depth+1)
		if err != nil {
			return nil, err
		}
		src = append(bytes.Clone(prefix), src[used:]...)
	}
	out := make([]byte, 0, size)
	var value byte
	for len(src) > 0 {
		end := len(src) - 1
		command := src[end]
		src = src[:end]
		if command == 1 {
			if len(src) == 0 {
				return nil, io.ErrUnexpectedEOF
			}
			value, src = src[0], src[1:]
			continue
		}
		var literal, run int
		if command == 0 || command >= 48 {
			literal, run = int(^command&15), int(command>>4)
		} else {
			if len(src) == 0 {
				return nil, io.ErrUnexpectedEOF
			}
			word := int(command)<<8 | int(src[len(src)-1])
			src = src[:len(src)-1]
			switch {
			case command >= 16:
				literal, run = word&63, (word-4096)>>6
			case command >= 9:
				run = (word - 2303) * 128
			default:
				literal = (word - 511) * 64
			}
		}
		if literal > len(src) || literal+run > size-len(out) {
			return nil, fmt.Errorf("Kraken run exceeds input or output")
		}
		out = append(out, src[:literal]...)
		src = src[literal:]
		for range run {
			out = append(out, value)
		}
	}
	if len(out) != size {
		return nil, fmt.Errorf("Kraken runs produced %d bytes; expected %d", len(out), size)
	}
	return out, nil
}

func decodeRecursive(src []byte, size, depth int) ([]byte, error) {
	if len(src) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	if src[0]&0x80 != 0 {
		return decodeInterleaved(src, size, depth)
	}
	count := int(src[0])
	if count < 2 {
		return nil, fmt.Errorf("invalid Kraken recursive array count %d", count)
	}
	src = src[1:]
	out := make([]byte, 0, size)
	for range count {
		part, used, err := decodeArrayDepth(src, size-len(out), depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		src = src[used:]
	}
	if len(out) != size || len(src) != 0 {
		return nil, fmt.Errorf("Kraken recursive array length mismatch")
	}
	return out, nil
}

// An interleaved array is built by taking runs from decoded source arrays.
// The final zero selector terminates the single output array.
func decodeInterleaved(src []byte, size, depth int) ([]byte, error) {
	count := int(src[0] & 63)
	src = src[1:]
	if count == 0 {
		out, used, err := decodeArrayDepth(src, size, depth+1)
		if err == nil && (used != len(src) || len(out) != size) {
			err = fmt.Errorf("Kraken interleaved array length mismatch")
		}
		return out, err
	}
	parts := make([][]byte, count)
	remaining := size
	for i := range parts {
		part, used, err := decodeArrayDepth(src, remaining, depth+1)
		if err != nil {
			return nil, err
		}
		parts[i] = part
		remaining -= len(part)
		src = src[used:]
	}
	if len(src) < 2 || remaining != 0 {
		return nil, fmt.Errorf("invalid Kraken interleaved source sizes")
	}
	control := binary.LittleEndian.Uint16(src)
	src = src[2:]
	indexes, consumed, err := decodeArrayDepth(src, size, depth+1)
	if err != nil {
		return nil, err
	}
	src = src[consumed:]
	if len(indexes) < 2 {
		return nil, fmt.Errorf("missing Kraken interleaved selectors")
	}
	inline := control&0x8000 != 0
	var widths []byte
	if !inline {
		widths, consumed, err = decodeArrayDepth(src, len(indexes)-1, depth+1)
		if err != nil {
			return nil, err
		}
		if len(widths) != len(indexes)-1 {
			return nil, fmt.Errorf("invalid Kraken interleaved run widths")
		}
		src = src[consumed:]
	}
	if int(control&0x3fff) != len(src) {
		return nil, fmt.Errorf("invalid Kraken interleaved bitstream length")
	}
	readers := [2]bitReader{{data: src}, {data: src, reverse: true}}
	out := make([]byte, 0, size)
	for i, selector := range indexes {
		width := byte(0)
		if inline {
			width, selector = selector>>4, selector&15
		} else if i < len(widths) {
			width = widths[i]
		}
		if selector == 0 {
			if i != len(indexes)-1 {
				return nil, fmt.Errorf("early end of Kraken interleaved selectors")
			}
			break
		}
		if int(selector) > count || width > 16 || i == len(indexes)-1 {
			return nil, fmt.Errorf("invalid Kraken interleaved selector or width")
		}
		reader := &readers[i%2]
		length := 1<<width | reader.read(int(width))
		part := &parts[selector-1]
		if reader.err != nil || length > len(*part) {
			return nil, fmt.Errorf("Kraken interleaved run exceeds source")
		}
		out = append(out, (*part)[:length]...)
		*part = (*part)[length:]
	}
	if len(out) != size {
		return nil, fmt.Errorf("Kraken interleaved output has %d bytes; expected %d", len(out), size)
	}
	return out, nil
}

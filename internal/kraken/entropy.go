package kraken

import (
	"encoding/binary"
	"fmt"
	"io"
)

func uint24(src []byte) int {
	return int(src[0])<<16 | int(src[1])<<8 | int(src[2])
}

func decodeArray(src []byte, limit int) ([]byte, int, error) {
	return decodeArrayDepth(src, limit, 0)
}

func decodeArrayDepth(src []byte, limit, depth int) ([]byte, int, error) {
	if depth > 16 {
		return nil, 0, fmt.Errorf("Kraken entropy arrays are nested too deeply")
	}
	if len(src) < 2 {
		return nil, 0, io.ErrUnexpectedEOF
	}
	mode := src[0] >> 4 & 7
	short := src[0]&0x80 != 0
	var header, packed, unpacked int
	switch {
	case mode == 0 && short:
		header = 2
		packed = int(binary.BigEndian.Uint16(src)) & 0xfff
		unpacked = packed
	case mode == 0:
		if len(src) < 3 {
			return nil, 0, io.ErrUnexpectedEOF
		}
		header = 3
		packed = uint24(src)
		if packed >= 1<<18 {
			return nil, 0, fmt.Errorf("reserved bits set in stored Kraken array")
		}
		unpacked = packed
	case short:
		if len(src) < 3 {
			return nil, 0, io.ErrUnexpectedEOF
		}
		header = 3
		sizes := uint24(src)
		packed = sizes & 0x3ff
		unpacked = packed + ((sizes >> 10) & 0x3ff) + 1
	default:
		if len(src) < 5 {
			return nil, 0, io.ErrUnexpectedEOF
		}
		header = 5
		sizes := uint64(src[0]&15)<<32 | uint64(binary.BigEndian.Uint32(src[1:]))
		packed = int(sizes & 0x3ffff)
		unpacked = int(sizes>>18) + 1
	}
	if packed > len(src)-header {
		return nil, 0, io.ErrUnexpectedEOF
	}
	if unpacked > limit || (mode != 0 && packed >= unpacked) {
		return nil, 0, fmt.Errorf("invalid Kraken array size: %d packed, %d unpacked, %d limit", packed, unpacked, limit)
	}
	end := header + packed
	payload := src[header:end]
	switch {
	case mode == 0:
		return payload, end, nil
	case mode == 1:
		data, err := decodeANS(payload, unpacked)
		return data, end, err
	case mode == 3:
		data, err := decodeRLE(payload, unpacked, depth)
		return data, end, err
	case mode == 2 || mode == 4:
		data, err := decodeHuffman(payload, unpacked, mode == 4)
		return data, end, err
	case mode == 5:
		data, err := decodeRecursive(payload, unpacked, depth)
		return data, end, err
	default:
		return nil, 0, fmt.Errorf("%w: entropy array mode %d (%d bytes)", ErrCompressedPayload, mode, packed)
	}
}

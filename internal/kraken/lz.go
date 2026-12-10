package kraken

import (
	"fmt"
	"io"
)

func decodeLZ(out, src []byte, size, mode int) ([]byte, error) {
	if mode > 1 {
		return nil, fmt.Errorf("%w: LZ mode %d", ErrCompressedPayload, mode)
	}
	end := len(out) + size
	if len(out) == 0 {
		if len(src) < 8 || size < 8 {
			return nil, io.ErrUnexpectedEOF
		}
		out = append(out, src[:8]...)
		src = src[8:]
	}
	if len(src) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	if src[0]&0x80 != 0 {
		return nil, fmt.Errorf("%w: LZ excess-length flag", ErrCompressedPayload)
	}
	readArray := func(name string, limit int) ([]byte, error) {
		data, used, err := decodeArray(src, limit)
		if err != nil {
			return nil, fmt.Errorf("%s array: %w", name, err)
		}
		src = src[used:]
		return data, nil
	}
	literals, err := readArray("literal", size)
	if err != nil {
		return nil, err
	}
	commands, err := readArray("command", size)
	if err != nil {
		return nil, err
	}
	if len(src) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	scale := 0
	if src[0]&0x80 != 0 {
		scale = int(src[0]) - 127
		src = src[1:]
	}
	distances, err := readArray("distance", len(commands))
	if err != nil {
		return nil, err
	}
	var remainders []byte
	if scale > 1 {
		remainders, err = readArray("distance remainder", len(distances))
		if err != nil {
			return nil, err
		}
		if len(remainders) != len(distances) {
			return nil, fmt.Errorf("Kraken distance arrays have different lengths")
		}
	}
	packedLengths, err := readArray("length", size/4)
	if err != nil {
		return nil, err
	}
	offsets, lengths, err := unpackLZCodes(src, distances, remainders, packedLengths, scale)
	if err != nil {
		return nil, err
	}
	return replayLZ(out, end, mode, literals, commands, offsets, lengths)
}

func unpackLZCodes(src, distances, remainders, packedLengths []byte, scale int) ([]int, []int, error) {
	readers := [2]bitReader{{data: src}, {data: src, reverse: true}}
	gammaWidth := readers[1].unary(18)
	longCount := (1 << gammaWidth) + readers[1].read(gammaWidth) - 1
	if longCount > 512 {
		return nil, nil, fmt.Errorf("too many extended Kraken lengths")
	}
	offsets := make([]int, len(distances))
	for i, code := range distances {
		reader := &readers[i%2]
		switch {
		case scale != 0:
			width := int(code >> 3)
			if width > 26 {
				return nil, nil, fmt.Errorf("invalid scaled Kraken distance")
			}
			distance := ((8+int(code&7))<<width | reader.read(width)) - 8
			// A back-reference cannot exceed the enclosing quantum.
			if distance > maxBlockSize/scale {
				return nil, nil, fmt.Errorf("Kraken scaled distance exceeds quantum")
			}
			offsets[i] = distance * scale
			if scale > 1 {
				offsets[i] += int(remainders[i])
			}
		case code < 240:
			width := int(code>>4) + 4
			offsets[i] = ((1<<width | reader.read(width)) << 4) + int(code&15) - 248
		default:
			return nil, nil, fmt.Errorf("Kraken distance exceeds independent quantum")
		}
	}
	longLengths := make([]int, longCount)
	for i := range longLengths {
		reader := &readers[i%2]
		width := reader.unary(12)
		longLengths[i] = (1 << (width + 6)) + reader.read(width+6) - 64
	}
	for _, reader := range readers {
		if reader.err != nil {
			return nil, nil, reader.err
		}
	}
	if readers[0].bytesUsed()+readers[1].bytesUsed() != len(src) {
		return nil, nil, fmt.Errorf("Kraken LZ bitstreams did not meet at their boundaries")
	}
	lengths := make([]int, len(packedLengths))
	for i, code := range packedLengths {
		lengths[i] = int(code) + 3
		if code == 255 {
			if len(longLengths) == 0 {
				return nil, nil, fmt.Errorf("missing extended Kraken length")
			}
			lengths[i] += longLengths[0]
			longLengths = longLengths[1:]
		}
	}
	if len(longLengths) != 0 {
		return nil, nil, fmt.Errorf("unused extended Kraken lengths")
	}
	return offsets, lengths, nil
}

func replayLZ(out []byte, end, mode int, literals, commands []byte, offsets, lengths []int) ([]byte, error) {
	recent := [3]int{8, 8, 8}
	copyLiterals := func(count int) error {
		if count > len(literals) || count > end-len(out) {
			return fmt.Errorf("Kraken literal run exceeds array or output")
		}
		for _, value := range literals[:count] {
			if mode == 0 {
				if recent[0] > len(out) {
					return fmt.Errorf("invalid Kraken literal history")
				}
				value += out[len(out)-recent[0]]
			}
			out = append(out, value)
		}
		literals = literals[count:]
		return nil
	}
	for _, command := range commands {
		literalCount := int(command & 3)
		if literalCount == 3 {
			if len(lengths) == 0 {
				return nil, fmt.Errorf("missing Kraken literal length")
			}
			literalCount, lengths = lengths[0], lengths[1:]
		}
		if err := copyLiterals(literalCount); err != nil {
			return nil, err
		}
		index := int(command >> 6)
		var distance int
		if index == len(recent) {
			if len(offsets) == 0 {
				return nil, fmt.Errorf("missing Kraken match distance")
			}
			distance, offsets = offsets[0], offsets[1:]
			index--
		} else {
			distance = recent[index]
		}
		copy(recent[1:index+1], recent[:index])
		recent[0] = distance
		match := int(command>>2&15) + 2
		if match == 17 {
			if len(lengths) == 0 {
				return nil, fmt.Errorf("missing Kraken match length")
			}
			match, lengths = 14+lengths[0], lengths[1:]
		}
		if distance <= 0 || distance > len(out) || match > end-len(out) {
			return nil, fmt.Errorf("Kraken match exceeds history or output")
		}
		for range match {
			out = append(out, out[len(out)-distance])
		}
	}
	if len(offsets) != 0 || len(lengths) != 0 || len(literals) != end-len(out) {
		return nil, fmt.Errorf("Kraken commands and arrays do not agree")
	}
	if err := copyLiterals(len(literals)); err != nil {
		return nil, err
	}
	return out, nil
}

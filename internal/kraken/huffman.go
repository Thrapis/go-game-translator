package kraken

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/bits"
)

type codeLengths [12][]byte

func (c *codeLengths) add(symbol, length int) error {
	if length < 1 || length > 11 || symbol < 0 || symbol > 255 {
		return fmt.Errorf("invalid Kraken Huffman symbol or length")
	}
	c[length] = append(c[length], byte(symbol))
	return nil
}

func decodeHuffman(src []byte, size int, split bool) ([]byte, error) {
	reader := bitReader{data: src}
	var lengths codeLengths
	var single *byte
	var err error
	switch {
	case reader.read(1) == 0:
		single, err = readLegacyCodeLengths(&reader, &lengths)
	case reader.read(1) == 0:
		err = readRiceCodeLengths(&reader, &lengths)
	default:
		err = fmt.Errorf("invalid Kraken Huffman table format")
	}
	if err != nil {
		return nil, err
	}
	if reader.err != nil {
		return nil, reader.err
	}
	src = src[reader.bytesUsed():]
	if single != nil {
		if len(src) != 0 {
			return nil, fmt.Errorf("trailing bytes in single-symbol Kraken Huffman array")
		}
		return bytes.Repeat([]byte{*single}, size), nil
	}
	var first [12]int
	var seen [256]bool
	code := 0
	for length := 1; length <= 11; length++ {
		first[length] = code
		for _, symbol := range lengths[length] {
			if seen[symbol] {
				return nil, fmt.Errorf("duplicate Kraken Huffman symbol")
			}
			seen[symbol] = true
		}
		code = (code + len(lengths[length])) * 2
	}
	if code != 1<<12 {
		return nil, fmt.Errorf("invalid Kraken Huffman tree")
	}
	out := make([]byte, size)
	if !split {
		return out, decodeHuffmanStreams(src, out, lengths, first)
	}
	if len(src) < 3 {
		return nil, io.ErrUnexpectedEOF
	}
	mid := int(src[0]) | int(src[1])<<8 | int(src[2])<<16
	src = src[3:]
	if mid > len(src) {
		return nil, io.ErrUnexpectedEOF
	}
	half := (size + 1) / 2
	if err := decodeHuffmanStreams(src[:mid], out[:half], lengths, first); err != nil {
		return nil, err
	}
	return out, decodeHuffmanStreams(src[mid:], out[half:], lengths, first)
}

func decodeHuffmanStreams(src, dst []byte, lengths codeLengths, first [12]int) error {
	if len(src) < 2 {
		return io.ErrUnexpectedEOF
	}
	left := int(binary.LittleEndian.Uint16(src))
	src = src[2:]
	if left > len(src) {
		return io.ErrUnexpectedEOF
	}
	streams := [3]bitReader{
		{data: src[:left], lowFirst: true},
		{data: src[left:], lowFirst: true, reverse: true},
		{data: src[left:], lowFirst: true},
	}
	for i := range dst {
		reader := &streams[i%3]
		code := 0
		found := false
		for length := 1; length <= 11; length++ {
			code = code<<1 | reader.read(1)
			index := code - first[length]
			if index >= 0 && index < len(lengths[length]) {
				dst[i], found = lengths[length][index], true
				break
			}
		}
		if reader.err != nil {
			return reader.err
		}
		if !found {
			return fmt.Errorf("invalid Kraken Huffman code")
		}
	}
	if streams[0].bytesUsed() != left || streams[1].bytesUsed()+streams[2].bytesUsed() != len(src)-left {
		return fmt.Errorf("Kraken Huffman streams did not meet at their boundaries")
	}
	return nil
}

func readLegacyCodeLengths(r *bitReader, lengths *codeLengths) (*byte, error) {
	if r.read(1) == 0 {
		count := r.read(8)
		if count == 0 {
			return nil, fmt.Errorf("empty Kraken Huffman table")
		}
		if count == 1 {
			symbol := byte(r.read(8))
			return &symbol, r.err
		}
		width := r.read(3)
		if width > 4 {
			return nil, fmt.Errorf("invalid sparse Kraken Huffman length width")
		}
		for range count {
			if err := lengths.add(r.read(8), r.read(width)+1); err != nil {
				return nil, err
			}
		}
		return nil, r.err
	}
	width := r.read(2)
	hasSymbols := r.read(1) != 0
	average := 32
	for symbol := 0; symbol < 256; hasSymbols = !hasSymbols {
		zeros := r.unary(7)
		count := (1 << (zeros + 1)) + r.read(zeros+1) - 1
		if r.err != nil || count > 256-symbol {
			return nil, fmt.Errorf("invalid Kraken Huffman symbol run")
		}
		end := symbol + count
		if !hasSymbols {
			symbol = end
			continue
		}
		for ; symbol < end; symbol++ {
			q := r.unary(20 >> width)
			value := (q << width) | r.read(width)
			length := signedRice(value) + (average+2)/4
			if err := lengths.add(symbol, length); err != nil {
				return nil, err
			}
			average = length + (3*average+2)/4
		}
	}
	return nil, r.err
}

func signedRice(value int) int { return (value >> 1) ^ -(value & 1) }

func readRiceCodeLengths(r *bitReader, lengths *codeLengths) error {
	width, count := r.read(2), r.read(8)+1
	values, runs := readRiceRuns(r, count)
	average := 30
	for i := range count {
		delta := signedRice(values[i]<<width | r.read(width))
		values[i] = delta + average/4 + 1
		average += delta
	}
	symbols, err := symbolsFromRuns(r, runs, count)
	if err != nil {
		return err
	}
	for i, symbol := range symbols {
		if err := lengths.add(symbol, values[i]); err != nil {
			return err
		}
	}
	return r.err
}

func readRiceRuns(r *bitReader, count int) (values, ranges []int) {
	runs := 0
	if count != 256 {
		options := 2 * min(count, 257-count)
		n := bits.Len(uint(options - 1))
		short := (1 << n) - options
		runs = r.read(n - 1)
		if runs >= short {
			runs = 2*runs + r.read(1) - short
		}
	}
	values = make([]int, count+runs)
	for i := range values {
		values[i] = r.unary(255)
	}
	return values[:count], values[count:]
}

func symbolsFromRuns(r *bitReader, run []int, count int) ([]int, error) {
	symbol := 0
	symbols := make([]int, 0, count)
	if len(run)%2 != 0 {
		width := run[0] + 1
		if width > 8 {
			return nil, fmt.Errorf("invalid Kraken initial symbol gap")
		}
		symbol = (1 << width) - 1 + r.read(width)
		run = run[1:]
	}
	for len(run) > 0 {
		width, gapWidth := run[0], run[1]+1
		if width > 8 || gapWidth > 8 {
			return nil, fmt.Errorf("invalid Kraken symbol range")
		}
		length := (1 << width) + r.read(width)
		gap := (1 << gapWidth) - 1 + r.read(gapWidth)
		if len(symbols)+length >= count {
			return nil, fmt.Errorf("Kraken range exceeds symbol count")
		}
		for range length {
			symbols = append(symbols, symbol)
			symbol++
		}
		symbol += gap
		run = run[2:]
	}
	for len(symbols) < count {
		symbols = append(symbols, symbol)
		symbol++
	}
	if symbol > 256 {
		return nil, fmt.Errorf("Kraken symbol exceeds byte range")
	}
	return symbols, r.err
}

package kraken

import (
	"fmt"
	"math/bits"
)

type ansEntry struct {
	base, width int
	symbol      byte
}

func decodeANS(src []byte, size int) ([]byte, error) {
	if size < 5 || len(src) < 8 {
		return nil, fmt.Errorf("truncated Kraken ANS array")
	}
	header := bitReader{data: src}
	if header.read(1) != 0 {
		return nil, fmt.Errorf("reserved Kraken ANS bit is set")
	}
	width := header.read(2) + 8
	weights, err := readANSWeights(&header, width)
	if err != nil {
		return nil, err
	}
	table := makeANSTable(weights, width)
	src = src[header.bytesUsed():]
	readers := [2]bitReader{{data: src, lowFirst: true}, {data: src, lowFirst: true, reverse: true}}
	readLow := func(reader *bitReader, width int) int {
		return int(bits.Reverse32(uint32(reader.read(width))) >> (32 - width))
	}
	var states [5]int
	for i := range states {
		states[i] = readLow(&readers[i%2], width)
	}
	out := make([]byte, size)
	for i := range out[:size-5] {
		slot := i % 5
		entry := table[states[slot]]
		out[i] = entry.symbol
		states[slot] = entry.base + readLow(&readers[(i/5)%2], entry.width)
	}
	for _, reader := range readers {
		if reader.err != nil {
			return nil, reader.err
		}
	}
	if readers[0].bytesUsed()+readers[1].bytesUsed() != len(src) {
		return nil, fmt.Errorf("Kraken ANS streams did not meet at their boundaries")
	}
	for i, state := range states {
		if state > 255 {
			return nil, fmt.Errorf("invalid terminal Kraken ANS state")
		}
		out[size-5+i] = byte(state)
	}
	return out, nil
}

func readANSWeights(r *bitReader, width int) ([256]int, error) {
	var weights [256]int
	total := 1 << width
	if r.read(1) == 0 {
		count := r.read(3) + 1
		deltaWidth := r.read(bits.Len(uint(width)))
		if deltaWidth == 0 || deltaWidth > width {
			return weights, fmt.Errorf("invalid Kraken ANS weight width")
		}
		weight := 0
		for range count {
			symbol := r.read(8)
			weight += r.read(deltaWidth)
			if weight == 0 || weights[symbol] != 0 || weight >= total {
				return weights, fmt.Errorf("invalid Kraken ANS weight")
			}
			weights[symbol] = weight
			total -= weight
		}
		symbol := r.read(8)
		if weights[symbol] != 0 || total < weight || total <= 1 {
			return weights, fmt.Errorf("invalid final Kraken ANS weight")
		}
		weights[symbol] = total
		return weights, r.err
	}
	q, count := r.read(3), r.read(8)+1
	if count < 2 {
		return weights, fmt.Errorf("invalid Kraken ANS symbol count")
	}
	values, runs := readRiceRuns(r, count)
	symbols, err := symbolsFromRuns(r, runs, count)
	if err != nil {
		return weights, err
	}
	average := 6
	for i, symbol := range symbols {
		n := q + values[i]
		if n > 15 {
			return weights, fmt.Errorf("invalid Kraken ANS Rice width")
		}
		value := r.read(n) + (1 << n) - (1 << q)
		mean := average >> 2
		if value <= 2*mean {
			value = mean + signedRice(value)
		}
		average += min(2*mean, value) - mean
		weights[symbol] = value + 1
		total -= value + 1
	}
	if total != 0 {
		return weights, fmt.Errorf("Kraken ANS weights do not fill table")
	}
	return weights, r.err
}

func makeANSTable(weights [256]int, width int) []ansEntry {
	size := 1 << width
	singles := 0
	for _, weight := range weights {
		if weight == 1 {
			singles++
		}
	}
	table := make([]ansEntry, size)
	multiple := size - singles
	var slots [4]int
	for lane := 1; lane < len(slots); lane++ {
		slots[lane] = slots[lane-1] + (multiple+4-lane)/4
	}
	placed := 0
	for symbol, weight := range weights {
		switch {
		case weight == 1:
			table[multiple] = ansEntry{width: width, symbol: byte(symbol)}
			multiple++
		case weight > 1:
			state := weight
			for lane := range slots {
				count := (weight + ((placed - lane - 1) & 3)) / 4
				for range count {
					n := width - bits.Len(uint(state)) + 1
					table[slots[lane]] = ansEntry{base: (state << n) & (size - 1), width: n, symbol: byte(symbol)}
					slots[lane]++
					state++
				}
			}
			placed += weight
		}
	}
	return table
}

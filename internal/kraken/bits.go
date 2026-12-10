package kraken

import "io"

// bitReader can consume bytes from either end. Bits within each byte are
// read in the order selected by lowFirst.
type bitReader struct {
	data     []byte
	consumed int
	reverse  bool
	lowFirst bool
	err      error
}

func (r *bitReader) read(n int) int {
	if r.err != nil {
		return 0
	}
	if n < 0 || n > 30 || n > len(r.data)*8-r.consumed {
		r.err = io.ErrUnexpectedEOF
		return 0
	}
	value := 0
	for range n {
		index, bit := r.consumed/8, r.consumed%8
		if r.reverse {
			index = len(r.data) - 1 - index
		}
		if !r.lowFirst {
			bit = 7 - bit
		}
		value = value<<1 | int(r.data[index]>>bit&1)
		r.consumed++
	}
	return value
}

func (r *bitReader) unary(limit int) int {
	for zeros := 0; zeros <= limit; zeros++ {
		if r.read(1) != 0 || r.err != nil {
			return zeros
		}
	}
	r.err = io.ErrUnexpectedEOF
	return 0
}

func (r *bitReader) bytesUsed() int { return (r.consumed + 7) / 8 }

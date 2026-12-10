// Package iohash computes Unreal's 20-byte truncation of the BLAKE3 hash.
package iohash

import (
	"encoding/binary"
	"math/bits"
)

const (
	chunkStart uint32 = 1 << iota
	chunkEnd
	parent
	root
)

var iv = [8]uint32{0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19}
var permutation = [16]int{2, 6, 3, 10, 7, 0, 4, 13, 1, 11, 12, 5, 9, 14, 15, 8}

type output struct {
	cv      [8]uint32
	block   [16]uint32
	counter uint64
	length  uint32
	flags   uint32
}

// Sum returns the 160-bit Unreal IoHash for data.
func Sum(data []byte) [20]byte {
	out := subtree(data, 0)
	out.flags |= root
	words := out.compress()
	var hash [20]byte
	for i := 0; i < len(hash)/4; i++ {
		binary.LittleEndian.PutUint32(hash[i*4:], words[i])
	}
	return hash
}

func subtree(data []byte, counter uint64) output {
	const chunkSize = 1024
	if len(data) > chunkSize {
		chunks := (len(data)-1)/chunkSize + 1
		left := 1 << (bits.Len(uint(chunks-1)) - 1)
		a := subtree(data[:left*chunkSize], counter).compress()
		b := subtree(data[left*chunkSize:], counter+uint64(left)).compress()
		out := output{cv: iv, length: 64, flags: parent}
		copy(out.block[:8], a[:8])
		copy(out.block[8:], b[:8])
		return out
	}
	out := output{cv: iv, counter: counter, flags: chunkStart}
	for len(data) > 64 {
		out.block = blockWords(data[:64])
		out.length = 64
		compressed := out.compress()
		copy(out.cv[:], compressed[:8])
		out.flags = 0
		data = data[64:]
	}
	out.block = blockWords(data)
	out.length = uint32(len(data))
	out.flags |= chunkEnd
	return out
}

func blockWords(data []byte) [16]uint32 {
	var buf [64]byte
	copy(buf[:], data)
	var words [16]uint32
	for i := range words {
		words[i] = binary.LittleEndian.Uint32(buf[i*4:])
	}
	return words
}

func (out output) compress() [16]uint32 {
	var state [16]uint32
	copy(state[:8], out.cv[:])
	copy(state[8:12], iv[:4])
	state[12] = uint32(out.counter)
	state[13] = uint32(out.counter >> 32)
	state[14], state[15] = out.length, out.flags
	message := out.block
	mix := func(a, b, c, d int, x, y uint32) {
		state[a] += state[b] + x
		state[d] = bits.RotateLeft32(state[d]^state[a], -16)
		state[c] += state[d]
		state[b] = bits.RotateLeft32(state[b]^state[c], -12)
		state[a] += state[b] + y
		state[d] = bits.RotateLeft32(state[d]^state[a], -8)
		state[c] += state[d]
		state[b] = bits.RotateLeft32(state[b]^state[c], -7)
	}
	for round := range 7 {
		for i := range 4 {
			mix(i, i+4, i+8, i+12, message[2*i], message[2*i+1])
		}
		for i := range 4 {
			mix(i, 4+(i+1)%4, 8+(i+2)%4, 12+(i+3)%4, message[8+2*i], message[9+2*i])
		}
		if round < 6 {
			var next [16]uint32
			for i, index := range permutation {
				next[i] = message[index]
			}
			message = next
		}
	}
	for i := range 8 {
		state[i] ^= state[i+8]
		state[i+8] ^= out.cv[i]
	}
	return state
}

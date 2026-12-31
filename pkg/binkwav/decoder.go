package binkwav

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/cmplx"
)

var le = binary.LittleEndian

// Codec equations and tables: https://github.com/codingkoala/bink2-decoder/blob/main/docs/AUDIO.md
const (
	frameSize = 2048
	overlap   = frameSize / 16
	step      = frameSize - overlap
	rate      = 48000
)

var bandStarts = [...]int{2, 8, 16, 24, 34, 42, 52, 64, 78, 92, 108, 126, 146, 170, 196, 230, 268, 314, 374, 452, 546, 656, 810, 1024, 1322, frameSize}
var runLengths = [...]int{2, 3, 4, 5, 6, 8, 9, 10, 11, 12, 13, 14, 15, 16, 32, 64}

type bitReader struct {
	data []byte
	pos  int
}

func (r *bitReader) read(n int) uint32 {
	start := r.pos
	r.pos += n
	if r.pos > len(r.data)*8 {
		return 0
	}
	var value uint32
	for i := start / 8; i < (r.pos+7)/8; i++ {
		value |= uint32(r.data[i]) << (8 * (i - start/8))
	}
	return value >> (start % 8) & ((1 << n) - 1)
}

func (r *bitReader) coefficient() float64 {
	exponent := int(r.read(5)) - 23
	value := math.Ldexp(float64(r.read(23)), exponent)
	if r.read(1) != 0 {
		return -value
	}
	return value
}

func readChannel(r *bitReader, out []float64, quantizers *[96]float64) {
	out[0], out[1] = r.coefficient(), r.coefficient()
	var scales [len(bandStarts) - 1]float64
	for i := range scales {
		scales[i] = quantizers[min(r.read(7), 95)]
	}
	band := 0
	scale := scales[0]
	for i := 2; i < len(out); {
		count := 8
		if r.read(1) != 0 {
			count *= runLengths[r.read(4)]
		}
		end := min(i+count, len(out))
		width := int(r.read(4))
		if width == 0 {
			clear(out[i:end])
			for bandStarts[band] < end {
				scale = scales[band]
				band++
			}
		} else {
			for j := i; j < end; j++ {
				out[j] = float64(r.read(width))
			}
			for j := i; j < end; j++ {
				if bandStarts[band] == j {
					scale = scales[band]
					band++
				}
				if out[j] != 0 && r.read(1) != 0 {
					out[j] = -out[j]
				}
				out[j] *= scale
			}
		}
		i = end
	}
}

type dct struct {
	work, phase, roots []complex128
	reversed           []int
}

func newDCT(n int) dct {
	d := dct{make([]complex128, 2*n), make([]complex128, n), make([]complex128, n), make([]int, 2*n)}
	for i := range n {
		d.phase[i] = cmplx.Rect(1, math.Pi*float64(i)/float64(2*n))
		d.roots[i] = cmplx.Rect(1, math.Pi*float64(i)/float64(n))
	}
	for i := 1; i < len(d.reversed); i++ {
		d.reversed[i] = d.reversed[i/2]/2 + (i%2)*n
	}
	return d
}

func (d dct) run(values []float64) {
	n := len(values)
	d.work[0] = complex(2*values[0], 0)
	d.work[d.reversed[n]] = 0
	for k := 1; k < n; k++ {
		v := complex(values[k], 0) * d.phase[k]
		d.work[d.reversed[k]] = v
		d.work[d.reversed[2*n-k]] = cmplx.Conj(v)
	}
	d.fft()
}

func (d dct) fft() {
	for width := 2; width <= len(d.work); width *= 2 {
		half, stride := width/2, len(d.work)/width
		for start := 0; start < len(d.work); start += width {
			for k := range half {
				a, b := start+k, start+k+half
				v := d.work[b] * d.roots[k*stride]
				d.work[a], d.work[b] = d.work[a]+v, d.work[a]-v
			}
		}
	}
}

func convert(asset, bulk []byte) ([]byte, error) {
	at := bytes.LastIndex(asset, []byte("ABEU"))
	if at < 0 || len(asset)-at < 28 {
		return nil, fmt.Errorf("missing Bink Audio header")
	}
	header := asset[at:]
	channels := int(header[5])
	if header[4] != 1 || channels < 1 || channels > 2 || le.Uint32(header[8:]) != rate {
		return nil, fmt.Errorf("unsupported Bink Audio version, channels or sample rate")
	}
	frames := int(le.Uint32(header[12:]))
	if frames <= 0 || int64(frames)*int64(2*channels) > 1<<32-45 {
		return nil, fmt.Errorf("invalid WAV sample count")
	}
	var quantizers [96]float64
	for i := range quantizers {
		quantizers[i] = math.Exp(float64(i) * 0.15289164787221953823)
	}
	transform := newDCT(frameSize)
	coefficients := make([]float64, frameSize)
	var previous [2][overlap]int
	wav := wavHeader(channels, frames)
	if !bytes.HasPrefix(bulk, []byte("SEEK")) {
		return nil, fmt.Errorf("missing Bink seek table")
	}
	written := 0
	for len(bulk) > 0 {
		if bytes.HasPrefix(bulk, []byte("SEEK")) {
			if len(bulk) < 15 {
				return nil, fmt.Errorf("truncated Bink seek header")
			}
			size := 15 + 2*int(le.Uint16(bulk[11:]))
			if size >= len(bulk) {
				return nil, fmt.Errorf("truncated Bink seek table")
			}
			bulk = bulk[size:]
		}
		if len(bulk) < 4 || le.Uint16(bulk) != 0x9999 {
			return nil, fmt.Errorf("invalid Bink packet at sample %d", written)
		}
		length, offset, count := int(le.Uint16(bulk[2:])), 4, step
		if length == 0xffff {
			if len(bulk) < 8 {
				return nil, fmt.Errorf("truncated final Bink packet")
			}
			length, offset, count = int(le.Uint16(bulk[4:])), 8, int(le.Uint16(bulk[6:]))
		}
		if length > len(bulk)-offset || count <= 0 || count > step {
			return nil, fmt.Errorf("invalid Bink packet length at sample %d", written)
		}
		r := bitReader{data: bulk[offset : offset+length]}
		r.read(2)
		var pcm [2][step]int16
		for ch := range channels {
			readChannel(&r, coefficients, &quantizers)
			transform.run(coefficients)
			for i := range frameSize {
				sample := int(max(-32768, min(32767, math.RoundToEven(real(transform.work[i])/math.Sqrt(frameSize)))))
				if i >= step {
					previous[ch][i-step] = sample
					continue
				}
				if written > 0 && i < overlap {
					weight := i*channels + ch
					total := overlap * channels
					sum := previous[ch][i]*(total-weight) + sample*weight
					sample = sum >> (7 + channels - 1)
				}
				pcm[ch][i] = int16(sample)
			}
		}
		if ((r.pos+31)/32)*4 != length {
			return nil, fmt.Errorf("invalid Bink coefficients at sample %d", written)
		}
		if count > frames-written {
			return nil, fmt.Errorf("Bink packet exceeds declared sample count at sample %d", written)
		}
		for i := range count {
			for ch := range channels {
				wav = le.AppendUint16(wav, uint16(pcm[ch][i]))
			}
		}
		written += count
		bulk = bulk[offset+length:]
	}
	if written != frames {
		return nil, fmt.Errorf("decoded %d samples, expected %d", written, frames)
	}
	return wav, nil
}

func wavHeader(channels, frames int) []byte {
	size := uint32(frames) * uint32(channels*2)
	h := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x10\x00data\x00\x00\x00\x00")
	le.PutUint32(h[4:], 36+size)
	le.PutUint16(h[22:], uint16(channels))
	le.PutUint32(h[24:], rate)
	le.PutUint32(h[28:], uint32(rate*channels*2))
	le.PutUint16(h[32:], uint16(channels*2))
	le.PutUint32(h[40:], size)
	return h
}

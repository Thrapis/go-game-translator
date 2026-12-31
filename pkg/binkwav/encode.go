package binkwav

import (
	"bytes"
	"fmt"
	"math"
)

type bitWriter struct {
	data []byte
	pos  int
}

func (w *bitWriter) write(value, bits int) {
	for range bits {
		if w.pos%8 == 0 {
			w.data = append(w.data, 0)
		}
		w.data[w.pos/8] |= byte(value&1) << (w.pos % 8)
		w.pos++
		value >>= 1
	}
}

func (w *bitWriter) coefficient(value float64) {
	fraction, exponent := math.Frexp(math.Abs(value))
	w.write(max(0, exponent), 5)
	w.write(int(math.Ldexp(fraction, 23+min(0, exponent))), 23)
	sign := 0
	if value < 0 {
		sign = 1
	}
	w.write(sign, 1)
}

func (d dct) forward(samples []float64, out []float64) {
	n := len(samples)
	for i, v := range samples {
		d.work[d.reversed[i]] = complex(v, 0)
		d.work[d.reversed[2*n-1-i]] = complex(v, 0)
	}
	d.fft()
	scale := 1 / (2 * math.Sqrt(float64(n)))
	out[0] = real(d.work[0]) * scale / 2
	for i := 1; i < n; i++ {
		out[i] = real(d.work[i]*d.phase[i]) * scale
	}
}

func encodeChannel(w *bitWriter, x []float64, floor int, quantizers *[96]float64) {
	w.coefficient(x[0])
	w.coefficient(x[1])
	var magnitudes [frameSize]int
	for i, start := range bandStarts[:len(bandStarts)-1] {
		end := bandStarts[i+1]
		peak := 0.0
		for _, value := range x[start:end] {
			peak = max(peak, math.Abs(value))
		}
		index := floor
		for index < 95 && peak/quantizers[index] > 511 {
			index++
		}
		w.write(index, 7)
		for j := start; j < end; j++ {
			magnitudes[j] = int(math.Round(x[j] / quantizers[index]))
		}
	}
	for i := 2; i < frameSize; {
		end := min(i+8, frameSize)
		peak := 0
		for _, m := range magnitudes[i:end] {
			peak = max(peak, m, -m)
		}
		if peak == 0 {
			// Collapse consecutive zero runs when their length is representable.
			for j := len(runLengths) - 1; j >= 0; j-- {
				candidate := min(i+8*runLengths[j], frameSize)
				if candidate > end && allZero(magnitudes[end:candidate]) {
					end = candidate
					w.write(1, 1)
					w.write(j, 4)
					break
				}
			}
		}
		if end == min(i+8, frameSize) {
			w.write(0, 1)
		}
		width := 0
		for m := peak; m > 0; m >>= 1 {
			width++
		}
		w.write(width, 4)
		for _, m := range magnitudes[i:end] {
			w.write(max(m, -m), width)
		}
		for _, m := range magnitudes[i:end] {
			if m < 0 {
				w.write(1, 1)
			} else if m > 0 {
				w.write(0, 1)
			}
		}
		i = end
	}
}

func allZero(values []int) bool {
	for _, v := range values {
		if v != 0 {
			return false
		}
	}
	return true
}

type encodedPacket struct {
	data    []byte
	samples int
}

func encodePackets(pcm []int16, channels, target int) ([]encodedPacket, int) {
	var q [96]float64
	for i := range q {
		q[i] = math.Exp(float64(i) * 0.15289164787221953823)
	}
	d := newDCT(frameSize)
	var samples [frameSize]float64
	var coefficients [2][frameSize]float64
	var packets []encodedPacket
	largest := 0
	total := len(pcm) / channels
	for start := 0; start < total; start += step {
		for ch := range channels {
			clear(samples[:])
			for i := 0; i < min(frameSize, total-start); i++ {
				samples[i] = float64(pcm[(start+i)*channels+ch])
			}
			d.forward(samples[:], coefficients[ch][:])
		}
		var w bitWriter
		for floor := 0; ; floor = min(floor+4, 95) {
			w.pos, w.data = 0, w.data[:0]
			w.write(0, 2)
			for ch := range channels {
				encodeChannel(&w, coefficients[ch][:], floor, &q)
			}
			w.write(0, (32-w.pos%32)%32)
			if len(w.data) <= target || floor == 95 {
				break
			}
		}
		largest = max(largest, len(w.data))
		packets = append(packets, encodedPacket{w.data, min(step, total-start)})
	}
	return packets, largest
}

func makeSeekChunk(packets []encodedPacket, start uint32) []byte {
	out := make([]byte, 15+2*len(packets))
	copy(out, "SEEK")
	le.PutUint16(out[5:], step)
	le.PutUint32(out[7:], start)
	le.PutUint32(out[11:], uint32(len(packets)))
	for i, packet := range packets {
		offset := len(out)
		out = le.AppendUint16(out, 0x9999)
		if packet.samples != step {
			out = le.AppendUint16(out, 0xffff)
		}
		out = le.AppendUint16(out, uint16(len(packet.data)))
		if packet.samples != step {
			out = le.AppendUint16(out, uint16(packet.samples))
		}
		out = append(out, packet.data...)
		le.PutUint16(out[15+2*i:], uint16(len(out)-offset))
	}
	return out
}

func cookVoice(template, audio []byte, ext string) ([]byte, []byte, error) {
	at := bytes.LastIndex(template, []byte("ABEU"))
	if at < 66 || len(template)-at < 60 {
		return nil, nil, fmt.Errorf("missing Bink streaming template")
	}
	header := template[at:]
	channels := int(header[5])
	if header[4] != 1 || channels < 1 || channels > 2 || le.Uint32(header[8:]) != rate {
		return nil, nil, fmt.Errorf("unsupported Bink template format")
	}
	chunks := (len(header) - 40) / 20
	if chunks < 1 || len(header) != 40+20*chunks || le.Uint32(header[28:]) != 28 || le.Uint32(header[32:]) != 28 {
		return nil, nil, fmt.Errorf("unsupported Bink streaming metadata layout")
	}
	oldFrames := float32(le.Uint32(header[12:]))
	oldDuration := oldFrames / rate
	durationAt := -1
	for _, delta := range []int{56, 66} {
		if le.Uint32(template[at-delta:]) == math.Float32bits(oldDuration) &&
			le.Uint32(template[at-delta+4:]) == math.Float32bits(oldDuration*rate) {
			durationAt = at - delta
			break
		}
	}
	if durationAt < 0 {
		return nil, nil, fmt.Errorf("could not locate SoundWave duration and frame count")
	}
	pcm, err := readVoiceAudio(audio, ext, channels)
	if err != nil {
		return nil, nil, err
	}
	frames := len(pcm) / channels
	packetCount := (frames + step - 1) / step
	if packetCount < chunks {
		return nil, nil, fmt.Errorf("clip is too short for the template's %d chunk slots", chunks)
	}
	const streamLimit = 256 << 10
	target := min(1400, (streamLimit-19)/((packetCount+chunks-1)/chunks)-6)
	if target < 80 {
		return nil, nil, fmt.Errorf("clip is too long for the template's %d chunk slots", chunks)
	}
	packets, largest := encodePackets(pcm, channels, target)
	asset := bytes.Clone(template)
	header = asset[at:]
	var bulk []byte
	for i := range chunks {
		start, end := i*len(packets)/chunks, (i+1)*len(packets)/chunks
		data := makeSeekChunk(packets[start:end], uint32(start*step))
		if len(data) > streamLimit {
			return nil, nil, fmt.Errorf("Bink streaming chunk exceeds 256 KiB")
		}
		row := header[36+i*20:]
		if le.Uint32(row) != 3 || le.Uint32(row[4:]) != uint32(i+1) {
			return nil, nil, fmt.Errorf("unexpected chunk descriptor %d", i)
		}
		le.PutUint32(row[8:], uint32(len(data)))
		le.PutUint32(row[12:], uint32(len(data)))
		le.PutUint32(row[16:], uint32(start*step))
		bulk = append(bulk, data...)
	}
	duration := float32(frames) / rate
	le.PutUint32(asset[durationAt:], math.Float32bits(duration))
	le.PutUint32(asset[durationAt+4:], math.Float32bits(duration*rate))
	le.PutUint32(header[12:], uint32(frames))
	le.PutUint16(header[16:], uint16(largest))
	le.PutUint32(header[20:], uint32(len(bulk)+28-15*chunks))
	return asset, bulk, nil
}

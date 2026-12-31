package binkwav

import (
	"bytes"
	"math"
	"testing"
)

func TestCookStockInlineVoiceRemovesStreamDescriptors(t *testing.T) {
	const header, payload, bulkStart, streamCount = 490, 590, 176, 2
	const bulkEnd = bulkStart + 32*(streamCount+1) + 8
	template := make([]byte, payload+40+20*streamCount)
	le.PutUint32(template[4:], header)
	le.PutUint32(template[20:], 1000)
	le.PutUint32(template[28:], bulkEnd)
	le.PutUint32(template[32:], bulkEnd+40)
	le.PutUint32(template[36:], bulkEnd+112)
	copy(template[106:], "BINKA")
	le.PutUint64(template[bulkStart-8:], 32*(streamCount+1))
	le.PutUint64(template[bulkStart:], payload-header)
	le.PutUint64(template[bulkStart+8:], ^uint64(0))
	le.PutUint64(template[bulkStart+16:], 28)
	le.PutUint64(template[bulkStart+24:], 64)
	le.PutUint32(template[payload-56:], math.Float32bits(float32(10)/rate))
	le.PutUint32(template[payload-52:], math.Float32bits(10))
	le.PutUint32(template[payload-20:], streamCount+1)
	copy(template[payload:], "ABEU\x01\x01")
	le.PutUint32(template[payload+8:], rate)
	le.PutUint32(template[payload+12:], 10)
	le.PutUint32(template[len(template)-4:], 0x9e2a83c1)

	wav := append(wavHeader(1, 25), make([]byte, 50)...)
	asset, err := cookInlineVoice(template, wav, ".wav", nil)
	if err != nil {
		t.Fatal(err)
	}
	const removed = 32 * streamCount
	inlineAt := payload - removed
	if string(asset[106:111]) != "ADPCM" || le.Uint64(asset[76:]) != 0xdd0ef2a1f1e26852 ||
		le.Uint32(asset[4:]) != header-removed ||
		le.Uint32(asset[20:]) != 1000-45*streamCount ||
		le.Uint64(asset[bulkStart-8:]) != 32 || le.Uint32(asset[inlineAt-20:]) != 1 ||
		!bytes.Equal(asset[inlineAt:len(asset)-12], wav) {
		t.Fatal("stock asset did not convert to a single inline WAV")
	}
}

func TestCookInlineVoiceResizesSoundWave(t *testing.T) {
	const header, riffAt, bulkMap, exportMap = 458, 540, 248, 288
	const oldFrames, newFrames = 10, 25
	wav := append(wavHeader(1, oldFrames), make([]byte, 2*oldFrames)...)
	template := make([]byte, riffAt)
	copy(template[106:], "ADPCM")
	le.PutUint32(template[4:], header)
	le.PutUint32(template[28:], bulkMap)
	le.PutUint32(template[32:], exportMap)
	le.PutUint32(template[36:], exportMap+72)
	le.PutUint64(template[bulkMap-40:], riffAt-header)
	le.PutUint64(template[bulkMap-32:], ^uint64(0))
	le.PutUint64(template[bulkMap-24:], uint64(len(wav)))
	le.PutUint64(template[bulkMap-16:], 64)
	le.PutUint32(template[riffAt-56:], math.Float32bits(float32(oldFrames)/rate))
	le.PutUint32(template[riffAt-52:], math.Float32bits(oldFrames))
	template = append(template, wav...)
	template = le.AppendUint32(template, uint32(len(wav)))
	template = le.AppendUint32(template, uint32(len(wav)))
	template = le.AppendUint32(template, 0x9e2a83c1)
	le.PutUint64(template[exportMap+8:], uint64(len(template)-header-4))

	input := append(wavHeader(1, newFrames), make([]byte, 2*newFrames)...)
	got, err := cookInlineVoice(template, input, ".wav", nil)
	if err != nil {
		t.Fatal(err)
	}
	size := uint64(len(input))
	if le.Uint64(got[bulkMap-24:]) != size ||
		le.Uint64(got[exportMap+8:]) != uint64(len(got)-header-4) ||
		le.Uint32(got[riffAt+len(input):]) != uint32(size) ||
		le.Uint32(got[riffAt+len(input)+4:]) != uint32(size) ||
		math.Abs(float64(math.Float32frombits(le.Uint32(got[riffAt-52:]))-newFrames)) > 0.001 {
		t.Fatal("inline audio metadata did not follow replacement WAV")
	}
}

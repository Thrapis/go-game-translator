package binkwav

import (
	"bytes"
	"fmt"
	"math"
)

// cookInlineVoice replaces the inline PCM payload of a cooked Zen SoundWave.
func cookInlineVoice(template, audio []byte, ext string, referenceWAV []byte) ([]byte, error) {
	if len(template) >= 111 && string(template[106:111]) == "BINKA" {
		return cookStockInlineVoice(template, audio, ext, referenceWAV)
	}
	if len(template) < 40 {
		return nil, fmt.Errorf("truncated Zen package summary")
	}
	headerSize := int(le.Uint32(template[4:]))
	bulkMapEnd := int(le.Uint32(template[28:]))
	exportMap := int(le.Uint32(template[32:]))
	exportMapEnd := int(le.Uint32(template[36:]))
	if bulkMapEnd < 80 || exportMap != bulkMapEnd+40 ||
		exportMapEnd != exportMap+72 || headerSize < exportMapEnd || headerSize > len(template)-12 {
		return nil, fmt.Errorf("unsupported inline SoundWave package layout")
	}
	bulk := template[bulkMapEnd-40 : bulkMapEnd]
	offset, size := le.Uint64(bulk), le.Uint64(bulk[16:])
	if offset < 66 || offset > uint64(len(template)-headerSize-12) ||
		size < 44 || size != uint64(len(template)-headerSize-12)-offset ||
		le.Uint64(bulk[8:]) != ^uint64(0) || le.Uint64(bulk[24:]) != 64 ||
		le.Uint64(template[exportMap:]) != 0 ||
		le.Uint64(template[exportMap+8:]) != uint64(len(template)-headerSize-4) {
		return nil, fmt.Errorf("unsupported inline SoundWave bulk or export map")
	}
	wavAt := headerSize + int(offset)
	wav := template[wavAt : len(template)-12]
	footer := template[len(template)-12:]
	channels := int(le.Uint16(wav[22:]))
	if string(wav[:4]) != "RIFF" || string(wav[8:20]) != "WAVEfmt \x10\x00\x00\x00" ||
		le.Uint16(wav[20:]) != 1 || channels < 1 || channels > 2 || le.Uint32(wav[24:]) != rate ||
		le.Uint16(wav[34:]) != 16 || string(wav[36:40]) != "data" ||
		int(le.Uint32(wav[4:])) != len(wav)-8 || int(le.Uint32(wav[40:])) != len(wav)-44 ||
		le.Uint32(footer) != uint32(size) || le.Uint32(footer[4:]) != uint32(size) ||
		le.Uint32(footer[8:]) != 0x9e2a83c1 {
		return nil, fmt.Errorf("unsupported inline SoundWave WAV or footer")
	}
	oldFrames := float32((len(wav) - 44) / (2 * channels))
	durationAt := inlineDurationOffset(template, wavAt, oldFrames)
	if durationAt < 0 {
		return nil, fmt.Errorf("could not locate inline SoundWave duration")
	}
	return writeInlineVoice(template[:wavAt], audio, ext, referenceWAV, channels, durationAt, headerSize, bulkMapEnd, exportMap)
}

func inlineDurationOffset(template []byte, wavAt int, oldFrames float32) int {
	for _, delta := range []int{56, 66} {
		at := wavAt - delta
		duration := math.Float32frombits(le.Uint32(template[at:]))
		frameCount := math.Float32frombits(le.Uint32(template[at+4:]))
		if math.Abs(float64(duration*rate-oldFrames)) < 1 && math.Abs(float64(frameCount-oldFrames)) < 1 {
			return at
		}
	}
	return -1
}

func cookStockInlineVoice(template, audio []byte, ext string, referenceWAV []byte) ([]byte, error) {
	at := bytes.LastIndex(template, []byte("ABEU"))
	headerSize := int(le.Uint32(template[4:]))
	bulkMapEnd := int(le.Uint32(template[28:]))
	exportMap := int(le.Uint32(template[32:]))
	streamBytes := len(template) - at - 40
	if at < headerSize+66 || streamBytes < 20 || streamBytes%20 != 0 ||
		bulkMapEnd > headerSize || exportMap != bulkMapEnd+40 || exportMap+72 > headerSize {
		return nil, fmt.Errorf("unsupported stock SoundWave layout")
	}
	streamCount := streamBytes / 20
	removed := 32 * streamCount
	bulkStart := bulkMapEnd - 40 - removed
	header := template[at:]
	channels := int(header[5])
	if bulkStart < 119 || channels < 1 || channels > 2 || header[4] != 1 || le.Uint32(header[8:]) != rate ||
		le.Uint64(template[bulkStart-8:]) != uint64(32+removed) ||
		le.Uint64(template[bulkStart:]) != uint64(at-headerSize) ||
		le.Uint64(template[bulkStart+8:]) != ^uint64(0) ||
		le.Uint64(template[bulkStart+16:]) != 28 || le.Uint64(template[bulkStart+24:]) != 64 ||
		le.Uint32(template[at-20:]) != uint32(streamCount+1) ||
		le.Uint32(template[len(template)-4:]) != 0x9e2a83c1 {
		return nil, fmt.Errorf("unsupported stock SoundWave streaming metadata")
	}
	durationAt := inlineDurationOffset(template, at, float32(le.Uint32(header[12:])))
	if durationAt < 0 {
		return nil, fmt.Errorf("could not locate stock SoundWave duration")
	}
	// Keep the stock package metadata and first (inline) bulk descriptor. Drop
	// the external descriptors and switch the format name and its Zen name hash.
	prefix := make([]byte, 0, at-removed)
	prefix = append(prefix, template[:bulkStart+32]...)
	prefix = append(prefix, template[bulkMapEnd-8:at]...)
	copy(prefix[106:], "ADPCM")
	le.PutUint64(prefix[76:], 0xdd0ef2a1f1e26852)
	le.PutUint64(prefix[bulkStart-8:], 32)
	le.PutUint32(prefix[at-removed-20:], 1)
	// These are absolute Zen header offsets; the cooked package header uses
	// the original 45-byte bulk resource record size instead.
	for _, field := range []int{4, 24, 28, 32, 36, 40, 44, 48, 52, 56} {
		le.PutUint32(prefix[field:], le.Uint32(prefix[field:])-uint32(removed))
	}
	le.PutUint32(prefix[20:], le.Uint32(prefix[20:])-uint32(45*streamCount))
	return writeInlineVoice(prefix, audio, ext, referenceWAV, channels, durationAt-removed, headerSize-removed, bulkMapEnd-removed, exportMap-removed)
}

func writeInlineVoice(prefix, audio []byte, ext string, referenceWAV []byte, channels, durationAt, headerSize, bulkMapEnd, exportMap int) ([]byte, error) {
	pcm, err := readVoiceAudio(audio, ext, channels)
	if err != nil {
		return nil, err
	}
	if referenceWAV != nil {
		reference, err := readVoiceWAV(referenceWAV, channels)
		if err != nil {
			return nil, fmt.Errorf("level reference: %w", err)
		}
		matchVoiceLevel(pcm, channels, reference, channels)
	}
	frames := len(pcm) / channels
	replacement := wavHeader(channels, frames)
	size := uint64(len(replacement) + 2*len(pcm))
	asset := make([]byte, len(prefix), len(prefix)+int(size)+12)
	copy(asset, prefix)
	asset = append(asset, replacement...)
	for _, sample := range pcm {
		asset = le.AppendUint16(asset, uint16(sample))
	}
	asset = le.AppendUint32(asset, uint32(size))
	asset = le.AppendUint32(asset, uint32(size))
	asset = le.AppendUint32(asset, 0x9e2a83c1)
	le.PutUint64(asset[bulkMapEnd-24:], size)
	le.PutUint64(asset[exportMap+8:], uint64(len(asset)-headerSize-4))
	duration := float32(frames) / rate
	le.PutUint32(asset[durationAt:], math.Float32bits(duration))
	le.PutUint32(asset[durationAt+4:], math.Float32bits(duration*rate))
	return asset, nil
}

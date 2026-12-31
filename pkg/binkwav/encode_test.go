package binkwav

import (
	"math"
	"testing"
)

func TestCookRejectsInvalidMP3(t *testing.T) {
	if _, err := readVoiceAudio([]byte("not an MP3"), ".mp3", 1); err == nil {
		t.Fatal("accepted invalid MP3")
	}
}

func TestCookRoundTrip(t *testing.T) {
	for _, channels := range []int{1, 2} {
		const frames = 2200
		const originalFrames = 1100
		template := make([]byte, 126)
		header := template[66:]
		copy(header, "ABEU")
		header[4], header[5] = 1, byte(channels)
		le.PutUint32(header[8:], rate)
		le.PutUint32(header[12:], originalFrames)
		le.PutUint32(template, math.Float32bits(float32(originalFrames)/rate))
		le.PutUint32(template[4:], math.Float32bits(originalFrames))
		le.PutUint32(header[28:], 28)
		le.PutUint32(header[32:], 28)
		le.PutUint32(header[36:], 3)
		le.PutUint32(header[40:], 1)

		wav := wavHeader(channels, frames)
		for i := range frames {
			for ch := range channels {
				sample := int16(9000 * math.Sin(2*math.Pi*float64(i*(440+220*ch))/rate))
				wav = le.AppendUint16(wav, uint16(sample))
			}
		}
		asset, bulk, err := cookVoice(template, wav, ".wav")
		if err != nil {
			t.Fatal(err)
		}
		if gotFrames := math.Float32frombits(le.Uint32(asset[4:])); gotFrames != frames {
			t.Fatalf("SoundWave frame count = %g, want %d", gotFrames, frames)
		}
		got, err := convert(asset, bulk)
		if err != nil || len(got) != len(wav) {
			t.Fatalf("round trip: %d bytes, %v", len(got), err)
		}
		var squaredError float64
		for i := 44; i < len(wav); i += 2 {
			delta := float64(int16(le.Uint16(wav[i:]))) - float64(int16(le.Uint16(got[i:])))
			squaredError += delta * delta
		}
		if rms := math.Sqrt(squaredError / float64(channels*frames)); rms > 100 {
			t.Fatalf("%d channels: RMS error %g", channels, rms)
		}
	}
}

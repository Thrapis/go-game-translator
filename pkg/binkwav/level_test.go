package binkwav

import (
	"math"
	"testing"
)

func TestMatchVoiceLevel(t *testing.T) {
	voice, reference := make([]int16, rate), make([]int16, rate)
	for i := range voice {
		sine := math.Sin(float64(i) * 0.1)
		voice[i], reference[i] = int16(sine*5000), int16(sine*10000)
	}
	voice[rate/2] = 30000
	matchVoiceLevel(voice, 1, reference, 1)
	if voice[rate/2] < 0 || voice[rate/2] > 29204 {
		t.Fatal("peak was not limited")
	}
	if delta := math.Abs(10 * math.Log10(speechPower(voice, 1)/speechPower(reference, 1))); delta > 0.5 {
		t.Fatalf("speech level differs by %.2f dB", delta)
	}
}

package binkwav

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestDecodeSilence(t *testing.T) {
	asset := make([]byte, 28)
	copy(asset, "ABEU")
	asset[4], asset[5] = 1, 1
	binary.LittleEndian.PutUint32(asset[8:], 48000)
	binary.LittleEndian.PutUint32(asset[12:], 100)
	bulk := append([]byte("SEEK"), make([]byte, 11)...)
	// Four zero runs of up to 512 coefficients after the 235-bit prefix.
	packet := make([]byte, 36)
	for run := range 4 {
		for bit := range 5 {
			pos := 235 + run*9 + bit
			packet[pos/8] |= 1 << (pos % 8)
		}
	}
	bulk = append(bulk, 0x99, 0x99, 0xff, 0xff, 36, 0, 100, 0)
	bulk = append(bulk, packet...)
	wav, err := convert(asset, bulk)
	if err != nil {
		t.Fatal(err)
	}
	if len(wav) != 244 || string(wav[:4]) != "RIFF" {
		t.Fatalf("unexpected WAV, length %d", len(wav))
	}
	for _, v := range wav[44:] {
		if v != 0 {
			t.Fatal("silence decoded to nonzero PCM")
		}
	}
	if _, err := convert(asset, bulk[:len(bulk)-1]); err == nil {
		t.Fatal("accepted a truncated packet")
	}
}

func TestInverseDCT(t *testing.T) {
	values := []float64{2, -3, 5, 1, 2, 0, -4, 9}
	transform := newDCT(len(values))
	transform.run(values)
	for i := range values {
		want := values[0]
		for k := 1; k < len(values); k++ {
			want += values[k] * math.Cos(math.Pi*float64(k)*(float64(i)+0.5)/float64(len(values)))
		}
		if got := real(transform.work[i]) / 2; math.Abs(got-want) > 1e-10 {
			t.Fatalf("sample %d: got %g, want %g", i, got, want)
		}
	}
}

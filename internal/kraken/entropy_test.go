package kraken

import (
	"errors"
	"testing"
)

func TestEntropyArrayFraming(t *testing.T) {
	tests := []struct {
		src  []byte
		want string
		used int
	}{
		{[]byte{0x80, 2, 'a', 'b', 0xff}, "ab", 4},
		{[]byte{0, 0, 2, 'a', 'b', 0xff}, "ab", 5},
		{[]byte{0xb0, 8, 1, 'x', 0xff}, "xxxx", 4},
		{[]byte{0x30, 0, 12, 0, 1, 'x', 0xff}, "xxxx", 6},
	}
	for _, tt := range tests {
		got, used, err := decodeArray(tt.src, 4)
		if err != nil || string(got) != tt.want || used != tt.used {
			t.Fatalf("%x: got %q, consumed %d, error %v", tt.src, got, used, err)
		}
		if _, _, err := decodeArray(tt.src[:tt.used-1], 4); err == nil {
			t.Fatalf("%x: accepted truncated array", tt.src)
		}
		if _, _, err := decodeArray(tt.src, len(tt.want)-1); err == nil {
			t.Fatalf("%x: exceeded output limit", tt.src)
		}
	}
}

func TestDecodeEntropyOnlyQuantum(t *testing.T) {
	got, err := DecodeBlock([]byte{0x8c, 6, 0, 0, 5, 0x30, 0, 28, 0, 1, 'x'}, 8)
	if err != nil || string(got) != "xxxxxxxx" {
		t.Fatalf("got %q, %v; want xxxxxxxx", got, err)
	}
}

func TestDecodeBlockIdentifiesLZMode(t *testing.T) {
	src := []byte{0x8c, 6, 0, 0, 3, 0x90, 0, 1, 0}
	_, err := DecodeBlock(src, 16)
	if !errors.Is(err, ErrCompressedPayload) {
		t.Fatalf("got %v; want unsupported LZ payload", err)
	}
}

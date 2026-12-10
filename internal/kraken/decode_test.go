package kraken

import (
	"errors"
	"testing"
)

func TestDecodeBlock(t *testing.T) {
	tests := []struct {
		name string
		src  []byte
		want string
	}{
		{"stored block", []byte{0xcc, 6, 'a', 'b', 'c'}, "abc"},
		{"stored quantum", []byte{0x8c, 6, 0, 0, 2, 'a', 'b', 'c'}, "abc"},
		{"constant quantum", []byte{0x8c, 6, 7, 0xff, 0xff, 'x'}, "xxx"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DecodeBlock(tt.src, len(tt.want))
			if err != nil || string(got) != tt.want {
				t.Fatalf("DecodeBlock = %q, %v; want %q", got, err, tt.want)
			}
			for end := range tt.src {
				if _, err := DecodeBlock(tt.src[:end], len(tt.want)); err == nil {
					t.Fatalf("accepted truncation at byte %d", end)
				}
			}
		})
	}
}

func TestDecodeBlockRejectsUnsupportedEntropy(t *testing.T) {
	_, err := DecodeBlock([]byte{0x8c, 6, 0, 0, 5, 0x60, 0, 28, 0, 1, 0}, 8)
	if !errors.Is(err, ErrCompressedPayload) {
		t.Fatalf("got %v; want ErrCompressedPayload", err)
	}
}

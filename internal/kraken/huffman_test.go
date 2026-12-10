package kraken

import "testing"

func TestDecodeHuffmanSparse(t *testing.T) {
	// Sparse table: two one-bit symbols, A=0 and B=1. The three
	// interleaved streams encode AB, BA and AA respectively.
	src := []byte{0x00, 0x82, 0x0a, 0x10, 1, 0, 2, 0, 1}
	got, err := decodeHuffman(src, 6, false)
	if err != nil || string(got) != "ABABAA" {
		t.Fatalf("got %q, %v; want ABABAA", got, err)
	}
}

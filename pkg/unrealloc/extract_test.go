package unrealloc

import (
	"bytes"
	"errors"
	"testing"
)

func TestReadChunkCrossesStoredBlocks(t *testing.T) {
	toc := tocIndex{
		blockSize: 4,
		ranges:    []byte{0, 0, 0, 0, 2, 0, 0, 0, 0, 4},
		blocks: []byte{
			1, 0, 0, 0, 0, 4, 0, 0, 4, 0, 0, 0,
			7, 0, 0, 0, 0, 4, 0, 0, 4, 0, 0, 0,
		},
		methods: append([]byte("Zlib"), make([]byte, 28)...),
	}
	container := bytes.NewReader([]byte("_abcd__efgh"))
	got, err := toc.readChunk(container, 0)
	if err != nil || string(got) != "cdef" {
		t.Fatalf("read chunk = %q, %v; want cdef", got, err)
	}
	toc.blocks[23] = 1
	_, err = toc.readChunk(container, 0)
	if !errors.Is(err, errUnsupportedCompression) {
		t.Fatalf("compressed chunk: got %v", err)
	}
}

func TestReadKrakenBlockRange(t *testing.T) {
	src := []byte{0x8c, 6, 7, 0xff, 0xff, 'R'}
	block := compressedBlock{size: uint32(len(src)), rawSize: 64, method: "Oodle"}
	got, err := readBlockRange(bytes.NewReader(src), block, 8, 3)
	if err != nil || string(got) != "RRR" {
		t.Fatalf("read block range = %q, %v; want RRR", got, err)
	}
}

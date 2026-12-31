package unrealloc

import (
	"encoding/binary"
	"testing"
)

func TestReadIoStoreBlockTableAndDirectory(t *testing.T) {
	data := make([]byte, 190)
	copy(data, tocMagic)
	data[16] = 8
	for offset, value := range map[int]uint32{
		20: 144, 24: 1, 28: 1, 32: 12, 36: 1, 40: 32, 44: 65536, 48: 4, 52: 1, 96: 1,
	} {
		binary.LittleEndian.PutUint32(data[offset:], value)
	}
	data[144+12+9] = 20
	data[170] = 42
	data[175] = 12
	data[178] = 30
	data[181] = 1
	copy(data[182:], "Oodle")
	data = append(data, make([]byte, 52)...)
	copy(data[214:], "test")
	toc, err := readTOC(data)
	if err != nil {
		t.Fatal(err)
	}
	if string(toc.directory) != "test" || toc.assetSize(0) != 20 {
		t.Fatalf("unexpected directory or asset size: %q, %d", toc.directory, toc.assetSize(0))
	}
	block := toc.block(0)
	if block.offset != 42 || block.size != 12 || block.method != "Oodle" {
		t.Fatalf("unexpected block: %+v", block)
	}
	if _, err := readTOC(data[:213]); err == nil {
		t.Fatal("accepted a truncated directory")
	}
}

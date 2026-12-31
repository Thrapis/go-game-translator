package goddessloc

import (
	"encoding/binary"
	"testing"
)

func TestReadTablePreservesLanguageOrder(t *testing.T) {
	data := make([]byte, 8)
	binary.LittleEndian.PutUint32(data[4:], 8)
	data = append(data, 1, 5, 2, 0, 0, 0)
	data = append(data, 3, 0, 0, 0, 'j', 'a', 0)
	data = append(data, 3, 0, 0, 0, 'e', 'n', 0)
	data = append(data, 1, 0, 0, 0, 0, 5)
	data = append(data, 2, 0, 0, 0, 'K', 0, 2, 0, 0, 0)
	data = append(data, 254, 255, 255, 255, 0x42, 0x30, 0, 0)
	data = append(data, 3, 0, 0, 0, 'H', 'i', 0)
	data = append(data, 0, 0, 0, 0, 0xc1, 0x83, 0x2a, 0x9e)
	table, err := readTable(data)
	if err != nil {
		t.Fatal(err)
	}
	if table.languages[1] != "en" || table.rows[0].key != "K" ||
		table.rows[0].texts[0] != "あ" || table.rows[0].texts[1] != "Hi" {
		t.Fatalf("unexpected table: %+v", table)
	}
	if _, err := readTable(data[:len(data)-1]); err == nil {
		t.Fatal("accepted truncated table")
	}
}

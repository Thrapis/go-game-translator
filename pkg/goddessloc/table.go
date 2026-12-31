// Command goddessloc exports the custom text tables used by Drunken Goddess Reflux.
package goddessloc

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf16"
	"unicode/utf8"
)

var little = binary.LittleEndian

type textTable struct {
	languages []string
	rows      []textRow
}

type textRow struct {
	key   string
	texts []string
}

func readTable(data []byte) (textTable, error) {
	var table textTable
	if len(data) < 8 {
		return table, io.ErrUnexpectedEOF
	}
	start := uint64(little.Uint32(data[4:]))
	if start < 8 || start+2 > uint64(len(data)) || !bytes.Equal(data[start:start+2], []byte{1, 5}) {
		return table, fmt.Errorf("unsupported Zen text table header")
	}
	r := bytes.NewReader(data[start+2:])
	var languages, rows uint32
	if err := binary.Read(r, little, &languages); err != nil {
		return table, err
	}
	if languages == 0 || uint64(languages)*4 > uint64(r.Len()) {
		return table, fmt.Errorf("invalid language count %d", languages)
	}
	for range languages {
		language, err := readFString(r)
		if err != nil {
			return table, err
		}
		table.languages = append(table.languages, language)
	}
	if err := binary.Read(r, little, &rows); err != nil {
		return table, err
	}
	if uint64(rows)*(10+uint64(languages)*4) > uint64(r.Len()) {
		return table, fmt.Errorf("invalid row count %d", rows)
	}
	for i := range rows {
		var marker [2]byte
		if _, err := io.ReadFull(r, marker[:]); err != nil {
			return table, err
		}
		if marker != [2]byte{0, 5} {
			return table, fmt.Errorf("unsupported text row %d marker %x", i, marker)
		}
		key, err := readFString(r)
		if err != nil {
			return table, err
		}
		var count uint32
		if err := binary.Read(r, little, &count); err != nil {
			return table, err
		}
		if count != languages {
			return table, fmt.Errorf("%s: expected %d languages, got %d", key, languages, count)
		}
		row := textRow{key: key}
		for range count {
			text, err := readFString(r)
			if err != nil {
				return table, fmt.Errorf("%s: %w", key, err)
			}
			row.texts = append(row.texts, text)
		}
		table.rows = append(table.rows, row)
	}
	tail := make([]byte, r.Len())
	_, _ = r.Read(tail)
	if !bytes.Equal(tail, []byte{0, 0, 0, 0, 0xc1, 0x83, 0x2a, 0x9e}) {
		return table, fmt.Errorf("unsupported Zen text table footer")
	}
	return table, nil
}

func readFString(r *bytes.Reader) (string, error) {
	var count int32
	if err := binary.Read(r, little, &count); err != nil || count == 0 {
		return "", err
	}
	if count > 0 {
		if int64(count) > int64(r.Len()) {
			return "", io.ErrUnexpectedEOF
		}
		data := make([]byte, count)
		_, _ = io.ReadFull(r, data)
		if data[len(data)-1] != 0 || !utf8.Valid(data[:len(data)-1]) {
			return "", fmt.Errorf("invalid narrow FString")
		}
		return string(data[:len(data)-1]), nil
	}
	units := -int64(count)
	if units*2 > int64(r.Len()) {
		return "", io.ErrUnexpectedEOF
	}
	data := make([]uint16, units)
	if err := binary.Read(r, little, data); err != nil {
		return "", err
	}
	if data[len(data)-1] != 0 {
		return "", fmt.Errorf("unterminated wide FString")
	}
	return string(utf16.Decode(data[:len(data)-1])), nil
}

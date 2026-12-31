package unrealloc

import (
	"bytes"
	"context"
	"crypto/sha1"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/kraken"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func extractPak(ctx context.Context, path, out, entry string) error {
	pak, err := os.Open(path)
	if err != nil {
		return err
	}
	defer pak.Close()
	info, err := pak.Stat()
	if err != nil {
		return err
	}
	const footerSize = 204
	footer := make([]byte, footerSize+1)
	if _, err := pak.ReadAt(footer, info.Size()-int64(len(footer))); err != nil {
		return err
	}
	version := le.Uint32(footer[5:])
	if footer[0] != 0 || le.Uint32(footer[1:]) != 0x5a6f12e1 || (version != 11 && version != 12) {
		return fmt.Errorf("expected an unencrypted Pak v11 or v12 archive")
	}
	readIndex := func(ref []byte) ([]byte, error) {
		offset, size := le.Uint64(ref), le.Uint64(ref[8:])
		if size > 64<<20 || offset > uint64(info.Size()) || size > uint64(info.Size())-offset {
			return nil, fmt.Errorf("invalid Pak index bounds")
		}
		data := make([]byte, size)
		if _, err := pak.ReadAt(data, int64(offset)); err != nil {
			return nil, err
		}
		hash := sha1.Sum(data)
		if !bytes.Equal(hash[:], ref[16:36]) {
			return nil, fmt.Errorf("Pak index hash mismatch")
		}
		return data, nil
	}
	index, err := readIndex(footer[9:])
	if err != nil {
		return err
	}
	reader := bytes.NewReader(index)
	if _, err := readString(reader); err != nil {
		return err
	}
	if _, err := reader.Seek(12, io.SeekCurrent); err != nil {
		return err
	}
	if reader.Len() < 4 {
		return io.ErrUnexpectedEOF
	}
	tail := index[len(index)-reader.Len():]
	if le.Uint32(tail) != 0 {
		if len(tail) < 40 {
			return io.ErrUnexpectedEOF
		}
		tail = tail[40:]
	} else {
		tail = tail[4:]
	}
	if len(tail) < 44 || le.Uint32(tail) != 1 {
		return fmt.Errorf("Pak full directory index is required")
	}
	directory, err := readIndex(tail[4:])
	if err != nil {
		return err
	}
	size := int(le.Uint32(tail[40:]))
	if size > len(tail)-44 {
		return io.ErrUnexpectedEOF
	}
	entries := tail[44 : 44+size]
	reader = bytes.NewReader(directory)
	dirs, err := readCount(reader, 8)
	if err != nil {
		return err
	}
	type fontFile struct {
		dir, name string
		data      []byte
	}
	type pakEntry struct {
		dir, name, ext string
		offset         int
	}
	var selected []pakEntry
scanDirectory:
	for range dirs {
		dir, err := readString(reader)
		if err != nil {
			return err
		}
		files, err := readCount(reader, 8)
		if err != nil {
			return err
		}
		for range files {
			name, err := readString(reader)
			if err != nil {
				return err
			}
			var encoded [4]byte
			if _, err := io.ReadFull(reader, encoded[:]); err != nil {
				return err
			}
			ext := strings.ToLower(filepath.Ext(name))
			if entry != "" && strings.TrimLeft(dir, "/")+name != entry {
				continue
			}
			if entry == "" && ext != ".ufont" && ext != ".ttf" && ext != ".otf" {
				continue
			}
			offset := int(le.Uint32(encoded[:]))
			if offset >= len(entries) {
				return fmt.Errorf("%s: unsupported Pak entry reference", name)
			}
			selected = append(selected, pakEntry{dir, name, ext, offset})
			if entry != "" {
				break scanDirectory
			}
		}
	}
	if len(selected) == 0 {
		if entry != "" {
			return fmt.Errorf("Pak entry %q not found", entry)
		}
		return fmt.Errorf("no fonts found")
	}
	detail := entry
	if entry == "" {
		detail = "fonts"
	}
	extract := progress.Start(ctx, progress.Extract, detail, progress.Files, len(selected))
	var fonts []fontFile
	for _, item := range selected {
		dir, name, ext := item.dir, item.name, item.ext
		data, err := readPakFont(pak, entries[item.offset:], footer[45:])
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if entry != "" {
			file, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if err != nil {
				return err
			}
			_, err = file.Write(data)
			closeErr := file.Close()
			if err != nil {
				return err
			}
			if err := extract.Step(closeErr); err != nil {
				return err
			}
			extract.Finish()
			return nil
		}
		if ext == ".ufont" && len(data) >= 8 {
			size := uint64(le.Uint32(data))
			if size >= 4 && size+4 <= uint64(len(data)) {
				data = data[4 : size+4]
			}
		}
		switch string(data[:min(len(data), 4)]) {
		case "\x00\x01\x00\x00", "true":
			ext = ".ttf"
		case "OTTO":
			ext = ".otf"
		case "ttcf":
			ext = ".ttc"
		default:
			return fmt.Errorf("%s: unsupported font signature %x (size %d)", name, data[:min(len(data), 24)], len(data))
		}
		fonts = append(fonts, fontFile{dir, strings.TrimSuffix(name, filepath.Ext(name)) + ext, data})
		extract.Advance()
	}
	extract.Finish()
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	publish := progress.Start(ctx, progress.Publish, detail, progress.Files, len(fonts))
	for _, font := range fonts {
		rel := filepath.Join(filepath.FromSlash(strings.TrimLeft(font.dir, "/")), font.name)
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("unsafe font path %q", rel)
		}
		dest := filepath.Join(out, rel)
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		if err := publish.Step(os.WriteFile(dest, font.data, 0644)); err != nil {
			return err
		}
	}
	publish.Finish()
	fmt.Printf("Extracted %d fonts into %s\n", len(fonts), out)
	return nil
}

func readPakFont(pak io.ReaderAt, encoded, methods []byte) ([]byte, error) {
	if len(encoded) < 8 {
		return nil, io.ErrUnexpectedEOF
	}
	flags := le.Uint32(encoded)
	at := 4
	if flags&63 == 63 {
		at += 4
	}
	if flags&(1<<22) != 0 {
		return nil, fmt.Errorf("encrypted font")
	}
	address := func(bit uint) (uint64, error) {
		n := 8
		if flags&(1<<bit) != 0 {
			n = 4
		}
		if at+n > len(encoded) {
			return 0, io.ErrUnexpectedEOF
		}
		var value [8]byte
		copy(value[:], encoded[at:at+n])
		at += n
		return le.Uint64(value[:]), nil
	}
	offset, err := address(31)
	if err != nil || offset >= 1<<40 {
		return nil, fmt.Errorf("invalid Pak font offset")
	}
	var header [48]byte
	if _, err := pak.ReadAt(header[:], int64(offset)); err != nil {
		return nil, err
	}
	raw := le.Uint64(header[16:])
	method := le.Uint32(header[24:])
	if raw > 64<<20 {
		return nil, fmt.Errorf("font is too large")
	}
	if method == 0 {
		out := make([]byte, raw)
		_, err := pak.ReadAt(out, int64(offset+53))
		return out, err
	}
	if method > 5 || string(bytes.TrimRight(methods[(method-1)*32:method*32], "\x00")) != "Oodle" {
		return nil, fmt.Errorf("unsupported Pak compression method %d", method)
	}
	return readPakCompressedFont(pak, offset, raw)
}

func readPakCompressedFont(pak io.ReaderAt, offset, raw uint64) ([]byte, error) {
	var field [4]byte
	if _, err := pak.ReadAt(field[:], int64(offset+48)); err != nil {
		return nil, err
	}
	count := le.Uint32(field[:])
	if count == 0 || count > 32768 {
		return nil, fmt.Errorf("invalid Pak block count %d", count)
	}
	index := make([]byte, uint64(count)*16+5)
	if _, err := pak.ReadAt(index, int64(offset+52)); err != nil {
		return nil, err
	}
	flags := index[len(index)-5]
	blockSize := uint64(le.Uint32(index[len(index)-4:]))
	if flags != 0 || blockSize == 0 {
		return nil, fmt.Errorf("invalid or encrypted Pak compression blocks")
	}
	out := make([]byte, 0, raw)
	for i := uint32(0); i < count; i++ {
		start, end := le.Uint64(index[i*16:]), le.Uint64(index[i*16+8:])
		if start >= end || end-start > 1<<20 || end > 1<<40 || uint64(len(out)) >= raw {
			return nil, fmt.Errorf("invalid Pak compression block bounds")
		}
		input := make([]byte, end-start)
		if _, err := pak.ReadAt(input, int64(offset+start)); err != nil {
			return nil, err
		}
		data, err := kraken.DecodeBlock(input, int(min(blockSize, raw-uint64(len(out)))))
		if err != nil {
			return nil, err
		}
		out = append(out, data...)
	}
	if uint64(len(out)) != raw {
		return nil, fmt.Errorf("incorrect decoded font size")
	}
	return out, nil
}

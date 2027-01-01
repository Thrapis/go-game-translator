package unrealloc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/iohash"
	"github.com/Thrapis/go-game-translator/internal/kraken"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

var errUnsupportedCompression = errors.New("unsupported IoStore compression")

func (toc tocIndex) chunkRange(index uint32) (uint64, uint64, error) {
	if uint64(index) >= uint64(len(toc.ranges)/10) {
		return 0, 0, fmt.Errorf("invalid chunk index %d", index)
	}
	offset := bigEndian40(toc.ranges[uint64(index)*10:])
	size := toc.assetSize(index)
	if size > 0 && (offset+size-1)/toc.blockSize >= uint64(len(toc.blocks)/12) {
		return 0, 0, fmt.Errorf("chunk %d: invalid block range", index)
	}
	return offset, size, nil
}

func (toc tocIndex) readChunk(container io.ReaderAt, index uint32) ([]byte, error) {
	offset, size, err := toc.chunkRange(index)
	if err != nil {
		return nil, err
	}
	if size > uint64(^uint(0)>>1) {
		return nil, fmt.Errorf("chunk %d is too large", index)
	}
	var data []byte
	for remaining := size; remaining > 0; {
		blockIndex, withinBlock := offset/toc.blockSize, offset%toc.blockSize
		block := toc.block(blockIndex)
		length := min(remaining, toc.blockSize-withinBlock)
		if withinBlock+length > uint64(block.rawSize) {
			return nil, fmt.Errorf("chunk %d exceeds block %d", index, blockIndex)
		}
		part, err := readBlockRange(container, block, withinBlock, length)
		if err != nil {
			return nil, fmt.Errorf("read block %d: %w", blockIndex, err)
		}
		data = append(data, part...)
		offset += length
		remaining -= length
	}
	if len(toc.metadata) != 0 {
		hash := iohash.Sum(data)
		expected := toc.metadata[uint64(index)*24:][:20]
		if string(hash[:]) != string(expected) {
			return nil, fmt.Errorf("chunk %d: IoHash mismatch (got %x, expected %x)", index, hash, expected)
		}
	}
	return data, nil
}

func readBlockRange(container io.ReaderAt, block compressedBlock, offset, length uint64) ([]byte, error) {
	switch block.method {
	case "none":
		if offset+length > uint64(block.size) {
			return nil, io.ErrUnexpectedEOF
		}
		part := make([]byte, length)
		_, err := container.ReadAt(part, int64(block.offset+offset))
		return part, err
	case "Oodle":
		src := make([]byte, block.size)
		if _, err := container.ReadAt(src, int64(block.offset)); err != nil {
			return nil, err
		}
		decoded, err := kraken.DecodeBlock(src, int(block.rawSize))
		if err != nil {
			return nil, fmt.Errorf("%w: Oodle: %w", errUnsupportedCompression, err)
		}
		return decoded[offset : offset+length], nil
	default:
		return nil, fmt.Errorf("%w: %s", errUnsupportedCompression, block.method)
	}
}

func extractFile(tocPath, containerPath, name string, output io.Writer) error {
	toc, err := openTOC(tocPath)
	if err != nil {
		return err
	}
	var index uint32
	found := false
	err = toc.visitFiles(func(candidate string, chunk uint32) error {
		if candidate != name {
			return nil
		}
		if found {
			return fmt.Errorf("filename %q is ambiguous", name)
		}
		index, found = chunk, true
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("filename %q not found", name)
	}
	container, err := os.Open(containerPath)
	if err != nil {
		return err
	}
	defer container.Close()
	data, err := toc.readChunk(container, index)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	_, err = output.Write(data)
	return err
}

func extractMatching(ctx context.Context, tocPath, containerPath, match, out string, directory bool) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	toc, err := openTOC(tocPath)
	if err != nil {
		return err
	}
	container, err := os.Open(containerPath)
	if err != nil {
		return err
	}
	defer container.Close()
	type asset struct {
		name  string
		chunk uint32
	}
	var selected []asset
	names := make(map[string]bool)
	err = toc.visitPaths(func(fullPath string, chunk uint32) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := path.Base(fullPath)
		if directory {
			dir := path.Dir(fullPath)
			if dir != match && !strings.HasSuffix(dir, "/"+match) {
				return nil
			}
		} else if !strings.HasPrefix(name, match) {
			return nil
		}
		if filepath.Base(name) != name || strings.ContainsAny(name, `:\/`) || name == "." || name == ".." {
			return fmt.Errorf("invalid archive filename %q", name)
		}
		if names[name] {
			return fmt.Errorf("filename %q is ambiguous", name)
		}
		names[name] = true
		selected = append(selected, asset{name, chunk})
		return nil
	})
	if err != nil {
		return err
	}
	if len(selected) == 0 {
		return fmt.Errorf("no files matched %q", match)
	}
	extract := progress.Start(ctx, progress.Extract, match, progress.Files, len(selected))
	files := make(map[string][]byte, len(selected))
	for _, file := range selected {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := toc.readChunk(container, file.chunk)
		if err != nil {
			return fmt.Errorf("%s: %w", file.name, err)
		}
		files[file.name] = data
		extract.Advance()
	}
	extract.Finish()
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(out))
		}
	}()
	publish := progress.Start(ctx, progress.Publish, match, progress.Files, len(files))
	for name, data := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := publish.Step(os.WriteFile(filepath.Join(out, name), data, 0644)); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	publish.Finish()
	fmt.Printf("Extracted %d files into %s\n", len(files), out)
	return nil
}

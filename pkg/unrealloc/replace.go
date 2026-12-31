package unrealloc

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Thrapis/go-game-translator/internal/iohash"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// replaceContainer writes a separate pair with unchanged chunk IDs and package
// store, plus new uncompressed blocks for the edited assets.
func replaceContainer(ctx context.Context, tocPath, containerPath, edits, out string) error {
	data, err := os.ReadFile(tocPath)
	if err != nil {
		return err
	}
	toc, err := readTOC(data)
	if err != nil {
		return err
	}
	if le.Uint32(data[52:]) != 1 || data[80]&^byte(9) != 0 || toc.blockSize >= 1<<24 {
		return fmt.Errorf("container replacement requires a supported single-partition archive")
	}
	entries, err := os.ReadDir(edits)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("no replacements in %s", edits)
	}
	indexes := make(map[string]uint32)
	err = toc.visitFiles(func(name string, chunk uint32) error {
		if _, exists := indexes[name]; exists {
			indexes[name] = ^uint32(0)
		} else {
			indexes[name] = chunk
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if index, exists := indexes[entry.Name()]; !exists || index == ^uint32(0) || !entry.Type().IsRegular() {
			return fmt.Errorf("replacement %q is unmatched, ambiguous, or not a regular file", entry.Name())
		}
	}
	original, err := os.Open(containerPath)
	if err != nil {
		return err
	}
	defer original.Close()
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	casOut, err := os.Create(filepath.Join(out, filepath.Base(containerPath)))
	if err != nil {
		return err
	}
	defer casOut.Close()
	var destination io.Writer = casOut
	var copyPhase progress.Tracker
	if progress.Observed(ctx) {
		total := 0
		if info, err := original.Stat(); err == nil && info.Mode().IsRegular() {
			if size := int(info.Size()); int64(size) == info.Size() {
				total = size
			}
		}
		copyPhase = progress.Start(ctx, progress.Package, "stock container", progress.Bytes, total)
		destination = countingWriter{Writer: casOut, phase: &copyPhase}
	}
	physical, err := io.Copy(destination, original)
	if err != nil {
		return err
	}
	copyPhase.Finish()
	phase := progress.Start(ctx, progress.Package, "replacement assets", progress.Files, len(entries))
	var appended []byte
	for _, entry := range entries {
		name := entry.Name()
		chunk := indexes[name]
		contents, err := os.ReadFile(filepath.Join(edits, name))
		if err != nil {
			return err
		}
		logical := uint64((len(toc.blocks)+len(appended))/12) * toc.blockSize
		if logical >= 1<<40 || len(contents) == 0 || uint64(len(contents)) >= 1<<40 {
			return fmt.Errorf("invalid replacement size or offset: %s", name)
		}
		rng := toc.ranges[uint64(chunk)*10:]
		putBigEndian40(rng, logical)
		putBigEndian40(rng[5:], uint64(len(contents)))
		hash := iohash.Sum(contents)
		meta := toc.metadata[uint64(chunk)*24:]
		copy(meta, hash[:])
		meta[20] &^= 1 // The replacement chunk is stored without compression.
		for len(contents) != 0 {
			padding := (-physical) & 15
			if padding != 0 {
				if _, err := casOut.Write(make([]byte, padding)); err != nil {
					return err
				}
				physical += padding
			}
			size := min(len(contents), int(toc.blockSize))
			if physical >= 1<<40 {
				return fmt.Errorf("replacement container exceeds 40-bit offset range")
			}
			var block [12]byte
			le.PutUint32(block[:], uint32(physical))
			block[4] = byte(uint64(physical) >> 32)
			for i := range 3 {
				block[5+i] = byte(size >> (8 * i))
				block[8+i] = block[5+i]
			}
			appended = append(appended, block[:]...)
			if _, err := casOut.Write(contents[:size]); err != nil {
				return err
			}
			physical += int64(size)
			contents = contents[size:]
		}
		phase.Advance()
	}
	if err := casOut.Close(); err != nil {
		return err
	}
	le.PutUint32(data[28:], uint32((len(toc.blocks)+len(appended))/12))
	endBlocks := int(le.Uint32(data[20:])) + len(toc.ranges)/10*22 +
		4*int(le.Uint32(data[84:])+le.Uint32(data[96:])) + len(toc.blocks)
	tocOut, err := os.Create(filepath.Join(out, filepath.Base(tocPath)))
	if err != nil {
		return err
	}
	defer tocOut.Close()
	for _, part := range [][]byte{data[:endBlocks], appended, data[endBlocks:]} {
		if _, err := tocOut.Write(part); err != nil {
			return err
		}
	}
	if err := tocOut.Close(); err != nil {
		return err
	}
	phase.Finish()
	return nil
}

type countingWriter struct {
	io.Writer
	phase *progress.Tracker
}

func (w countingWriter) Write(data []byte) (int, error) {
	n, err := w.Writer.Write(data)
	if n > 0 {
		w.phase.Add(int64(n))
	}
	return n, err
}

func putBigEndian40(data []byte, value uint64) {
	for i := range 5 {
		data[4-i] = byte(value >> (8 * i))
	}
}

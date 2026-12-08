package steamdepot

import (
	"context"
	"errors"
	"io"
	"sort"
	"sync"
)

// OpenFile returns a reader that downloads and verifies only the chunks
// touched by ReadAt. It caches the most recently read chunk. Use Download if
// the whole file and its full-file hash are needed.
func (d *Depot) OpenFile(ctx context.Context, path string) (io.ReaderAt, error) {
	path, err := localPath(path)
	if err != nil {
		return nil, err
	}
	file, err := d.fileWithLayout(path)
	if err != nil {
		return nil, err
	}
	return &depotReader{ctx: ctx, depot: d, file: file, cachedIndex: -1}, nil
}

type depotReader struct {
	ctx   context.Context
	depot *Depot
	file  depotFile

	mu          sync.Mutex
	cachedIndex int
	data        []byte
}

func (r *depotReader) ReadAt(buf []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative depot read offset")
	}
	pos := uint64(off)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	index := sort.Search(len(r.file.chunks), func(i int) bool {
		chunk := r.file.chunks[i]
		return chunk.offset+chunk.size > pos
	})
	var read int
	for index < len(r.file.chunks) && read < len(buf) {
		chunk := r.file.chunks[index]
		if index != r.cachedIndex {
			data, err := r.depot.fetchChunk(r.ctx, chunk)
			if err != nil {
				return read, err
			}
			r.cachedIndex, r.data = index, data
		}
		n := copy(buf[read:], r.data[pos-chunk.offset:])
		read += n
		pos += uint64(n)
		index++
	}
	if read != len(buf) {
		return read, io.EOF
	}
	return read, nil
}

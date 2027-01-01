package unrealloc

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"hash/fnv"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/Thrapis/go-game-translator/internal/iohash"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

type patchChunk struct {
	id   [12]byte
	path string
	data []byte
}

func buildPatch(tocPath, casPath, edits, stem string, pak []byte) error {
	return buildAssetPatch(context.Background(), tocPath, casPath, edits, stem, pak, "", false)
}

func buildAssetPatch(ctx context.Context, tocPath, casPath, edits, stem string, pak []byte, directory string, pairedBulk bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasSuffix(stem, "_P") {
		return fmt.Errorf("Unreal patch stem must end in _P")
	}
	data, err := os.ReadFile(tocPath)
	if err != nil {
		return err
	}
	toc, err := readTOC(data)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(edits)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("no replacements in %s", edits)
	}
	paths := make(map[string]patchChunk)
	headerSize := int(le.Uint32(data[20:]))
	ids := data[headerSize:][:len(toc.ranges)/10*12]
	err = toc.visitPaths(func(fullPath string, chunk uint32) error {
		dir := path.Dir(fullPath)
		if directory != "" && dir != directory && !strings.HasSuffix(dir, "/"+directory) {
			return nil
		}
		name := path.Base(fullPath)
		if _, exists := paths[name]; exists {
			paths[name] = patchChunk{}
		} else {
			paths[name] = patchChunk{id: [12]byte(ids[chunk*12:][:12]), path: fullPath}
		}
		return nil
	})
	if err != nil {
		return err
	}
	chunks := make([]patchChunk, 0, len(entries)+1)
	prepare := progress.Start(ctx, progress.Convert, "replacement assets", progress.Files, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := paths[entry.Name()]
		isBulk := pairedBulk && chunk.id[11] == 2 && path.Ext(chunk.path) == ".ubulk"
		if chunk.path == "" || (chunk.id[11] != 1 && !isBulk) || !entry.Type().IsRegular() {
			return fmt.Errorf("replacement %q is unmatched, ambiguous, or has an unsupported chunk type", entry.Name())
		}
		chunk.data, err = os.ReadFile(filepath.Join(edits, entry.Name()))
		if err != nil {
			return err
		}
		chunks = append(chunks, chunk)
		prepare.Advance()
	}
	packages := chunks
	if pairedBulk {
		if err := validateVoicePairs(chunks); err != nil {
			return err
		}
		packages = slices.DeleteFunc(slices.Clone(chunks), func(chunk patchChunk) bool {
			return chunk.id[11] != 1
		})
	}
	prepare.Finish()
	if err := ctx.Err(); err != nil {
		return err
	}
	var sourceHeader uint32 = ^uint32(0)
	for i := 0; i < len(ids); i += 12 {
		if ids[i+11] == 6 && bytes.Equal(ids[i:i+8], data[56:64]) {
			sourceHeader = uint32(i / 12)
			break
		}
	}
	if sourceHeader == ^uint32(0) {
		return fmt.Errorf("source container header not found")
	}
	container, err := os.Open(casPath)
	if err != nil {
		return err
	}
	defer container.Close()
	header, err := toc.readChunk(container, sourceHeader)
	if err != nil {
		return err
	}
	containerID := sha256.Sum256([]byte(strings.ToLower(filepath.Base(stem))))
	patchHeader, err := subsetPackageStore(header, containerID[:8], packages)
	if err != nil {
		return err
	}
	directoryIndex := patchDirectory(chunks)
	var headerID [12]byte
	copy(headerID[:], containerID[:8])
	headerID[11] = 6
	chunks = append(chunks, patchChunk{id: headerID, data: patchHeader})
	archive := progress.Start(ctx, progress.Package, "IoStore chunks", progress.Entries, len(chunks))
	patchTOC, patchCAS, err := encodePatch(chunks, directoryIndex, containerID[:8], toc.blockSize, archive.Advance)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	archive.Finish()
	parts := []struct {
		ext  string
		data []byte
	}{{".ucas", patchCAS}, {".utoc", patchTOC}, {".pak", pak}}
	phase := progress.Start(ctx, progress.Publish, "IoStore overlay", progress.Files, len(parts))
	for _, part := range parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := os.OpenFile(stem+part.ext, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, err = file.Write(part.data)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		phase.Advance()
	}
	phase.Finish()
	return nil
}

func validateVoicePairs(chunks []patchChunk) error {
	byPath := make(map[string]patchChunk, len(chunks))
	for _, chunk := range chunks {
		byPath[chunk.path] = chunk
	}
	for _, chunk := range chunks {
		var extension, peerExtension string
		var peerType byte
		switch chunk.id[11] {
		case 1:
			extension, peerExtension, peerType = ".uasset", ".ubulk", 2
		case 2:
			extension, peerExtension, peerType = ".ubulk", ".uasset", 1
		default:
			return fmt.Errorf("unsupported paired chunk type for %s", chunk.path)
		}
		peer := byPath[strings.TrimSuffix(chunk.path, extension)+peerExtension]
		if !strings.HasSuffix(chunk.path, extension) || peer.id[11] != peerType || !bytes.Equal(peer.id[:8], chunk.id[:8]) {
			return fmt.Errorf("%s: missing matching %s replacement", chunk.path, peerExtension)
		}
	}
	return nil
}

func subsetPackageStore(header, id []byte, chunks []patchChunk) ([]byte, error) {
	if len(header) < 24 || string(header[:4]) != "nCoI" || le.Uint32(header[4:]) != 5 {
		return nil, fmt.Errorf("expected a version 5 IoStore container header")
	}
	count := int(le.Uint32(header[16:]))
	if count > (len(header)-24)/8 {
		return nil, fmt.Errorf("invalid package count")
	}
	sourceIDs := header[20 : 20+count*8]
	tableSize := int(le.Uint32(header[20+count*8:]))
	tail := header[24+count*8:]
	if tableSize > len(tail) || count > tableSize/16 {
		return nil, fmt.Errorf("invalid package store size")
	}
	sourceTable := tail[:tableSize]
	type packageReference struct {
		id    [8]byte
		index int
	}
	selected := make([]packageReference, 0, len(chunks))
	for _, chunk := range chunks {
		found := false
		for i := range count {
			if bytes.Equal(sourceIDs[i*8:][:8], chunk.id[:8]) {
				selected = append(selected, packageReference{id: [8]byte(chunk.id[:8]), index: i})
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("%s is absent from the source package store", chunk.path)
		}
	}
	slices.SortFunc(selected, func(a, b packageReference) int { return a.index - b.index })
	table := make([]byte, len(selected)*16)
	for j, entry := range selected {
		for field, elementSize := range []int{8, 20} {
			from, to := entry.index*16+field*8, j*16+field*8
			num := int(le.Uint32(sourceTable[from:]))
			if num == 0 {
				continue
			}
			begin := from + int(le.Uint32(sourceTable[from+4:]))
			if begin < count*16 || begin > len(sourceTable) || num > (len(sourceTable)-begin)/elementSize {
				return nil, fmt.Errorf("invalid package store dependency array")
			}
			le.PutUint32(table[to:], uint32(num))
			le.PutUint32(table[to+4:], uint32(len(table)-to))
			table = append(table, sourceTable[begin:begin+num*elementSize]...)
		}
	}
	out := append([]byte{}, header[:8]...)
	out = append(out, id...)
	out = le.AppendUint32(out, uint32(len(selected)))
	for _, entry := range selected {
		out = append(out, entry.id[:]...)
	}
	out = le.AppendUint32(out, uint32(len(table)))
	out = append(out, table...)
	// No optional segments, redirect names, localized packages, or redirects.
	out = append(out, make([]byte, 20)...)
	out = le.AppendUint64(out, uint64(len(out)+16))
	out = le.AppendUint64(out, 4)
	// Unreal archives serialize this bool as a 32-bit value.
	return le.AppendUint32(out, 0), nil
}

func patchDirectory(chunks []patchChunk) []byte {
	const none = ^uint32(0)
	dirs := [][4]uint32{{none, none, none, none}}
	known := map[string]uint32{"": 0}
	var files [][3]uint32
	var names []string
	for i, chunk := range chunks {
		parts := strings.Split(chunk.path, "/")
		parent := uint32(0)
		for n, component := range parts[:len(parts)-1] {
			key := strings.Join(parts[:n+1], "/")
			dir, exists := known[key]
			if !exists {
				dir = uint32(len(dirs))
				known[key] = dir
				dirs = append(dirs, [4]uint32{uint32(len(names)), none, dirs[parent][1], none})
				names = append(names, component)
				dirs[parent][1] = dir
			}
			parent = dir
		}
		files = append(files, [3]uint32{uint32(len(names)), dirs[parent][3], uint32(i)})
		names = append(names, parts[len(parts)-1])
		dirs[parent][3] = uint32(len(files) - 1)
	}
	out := appendPakString(nil, "../../../")
	out = le.AppendUint32(out, uint32(len(dirs)))
	for _, dir := range dirs {
		for _, field := range dir {
			out = le.AppendUint32(out, field)
		}
	}
	out = le.AppendUint32(out, uint32(len(files)))
	for _, file := range files {
		for _, field := range file {
			out = le.AppendUint32(out, field)
		}
	}
	out = le.AppendUint32(out, uint32(len(names)))
	for _, name := range names {
		out = appendPakString(out, name)
	}
	return out
}

func encodePatch(chunks []patchChunk, directory, id []byte, blockSize uint64, advance func()) ([]byte, []byte, error) {
	header := make([]byte, 144)
	copy(header, tocMagic)
	header[16] = 8
	for offset, value := range map[int]uint32{
		20: 144, 24: uint32(len(chunks)), 32: 12, 40: 32, 44: uint32(blockSize),
		48: uint32(len(directory)), 52: 1, 80: 8,
	} {
		le.PutUint32(header[offset:], value)
	}
	copy(header[56:], id)
	le.PutUint64(header[88:], ^uint64(0))
	var ids, ranges, blocks, metadata, cas []byte
	for _, chunk := range chunks {
		if len(chunk.data) == 0 || uint64(len(chunk.data)) >= 1<<40 {
			return nil, nil, fmt.Errorf("invalid patch chunk size")
		}
		ids = append(ids, chunk.id[:]...)
		var rng [10]byte
		putBigEndian40(rng[:], uint64(len(blocks)/12)*blockSize)
		putBigEndian40(rng[5:], uint64(len(chunk.data)))
		ranges = append(ranges, rng[:]...)
		hash := iohash.Sum(chunk.data)
		metadata = append(metadata, hash[:]...)
		metadata = append(metadata, 0, 0, 0, 0)
		for data := chunk.data; len(data) != 0; {
			cas = append(cas, make([]byte, -len(cas)&15)...)
			n := min(len(data), int(blockSize))
			var block [12]byte
			le.PutUint32(block[:], uint32(len(cas)))
			block[4] = byte(uint64(len(cas)) >> 32)
			for i := range 3 {
				block[5+i] = byte(n >> (8 * i))
				block[8+i] = block[5+i]
			}
			blocks = append(blocks, block[:]...)
			cas = append(cas, data[:n]...)
			data = data[n:]
		}
		advance()
	}
	le.PutUint32(header[28:], uint32(len(blocks)/12))
	// Unreal reads the container header through its 16-byte-aligned end.
	cas = append(cas, make([]byte, -len(cas)&15)...)
	return bytes.Join([][]byte{header, ids, ranges, blocks, directory, metadata}, nil), cas, nil
}

func appendPakString(data []byte, text string) []byte {
	data = le.AppendUint32(data, uint32(len(text)+1))
	return append(append(data, text...), 0)
}

// An empty Pak gives Unreal's Pak platform file a mount point from which
// to discover the matching IoStore patch container.
func mountPak() []byte {
	return patchPak("", nil)
}

func patchPak(entry string, data []byte) []byte {
	var payload, encoded []byte
	var count uint32
	pathIndex := le.AppendUint32(nil, 0)
	fullIndex := le.AppendUint32(nil, 0)
	if entry != "" {
		count = 1
		size := uint64(len(data))
		payload = le.AppendUint64(payload, 0)
		payload = le.AppendUint64(payload, size)
		payload = le.AppendUint64(payload, size)
		payload = le.AppendUint32(payload, 0)
		hash := sha1.Sum(data)
		payload = append(payload, hash[:]...)
		payload = append(payload, make([]byte, 5)...)
		payload = append(payload, data...)
		encoded = le.AppendUint32(encoded, 0xe0000000)
		encoded = le.AppendUint32(encoded, 0)
		encoded = le.AppendUint32(encoded, uint32(size))
		var lower []byte
		for _, unit := range utf16.Encode([]rune(strings.ToLower(entry))) {
			lower = le.AppendUint16(lower, unit)
		}
		hashPath := fnv.New64a()
		_, _ = hashPath.Write(lower)
		pathIndex = le.AppendUint32(nil, count)
		pathIndex = le.AppendUint64(pathIndex, hashPath.Sum64())
		pathIndex = le.AppendUint32(pathIndex, 0)
		dirs := strings.Split(path.Dir(entry), "/")
		fullIndex = le.AppendUint32(nil, uint32(len(dirs)+1))
		fullIndex = appendPakString(fullIndex, "/")
		fullIndex = le.AppendUint32(fullIndex, 0)
		for i := range dirs {
			fullIndex = appendPakString(fullIndex, strings.Join(dirs[:i+1], "/")+"/")
			if i < len(dirs)-1 {
				fullIndex = le.AppendUint32(fullIndex, 0)
			} else {
				fullIndex = le.AppendUint32(fullIndex, 1)
				fullIndex = appendPakString(fullIndex, path.Base(entry))
				fullIndex = le.AppendUint32(fullIndex, 0)
			}
		}
	}
	pathIndex = append(pathIndex, fullIndex...)
	index := appendPakString(nil, "../../../")
	index = le.AppendUint32(index, count)
	index = le.AppendUint64(index, 0) // path hash seed
	const descriptorsAndCounts = 2*40 + 2*4
	offset := uint64(len(payload) + len(index) + descriptorsAndCounts + len(encoded))
	for _, secondary := range [][]byte{pathIndex, fullIndex} {
		index = le.AppendUint32(index, 1)
		index = le.AppendUint64(index, offset)
		index = le.AppendUint64(index, uint64(len(secondary)))
		hash := sha1.Sum(secondary)
		index = append(index, hash[:]...)
		offset += uint64(len(secondary))
	}
	index = le.AppendUint32(index, uint32(len(encoded)))
	index = append(index, encoded...)
	index = le.AppendUint32(index, 0) // empty non-encoded entries
	hash := sha1.Sum(index)
	pak := bytes.Join([][]byte{payload, index, pathIndex, fullIndex, make([]byte, 17)}, nil)
	pak = le.AppendUint32(pak, 0x5a6f12e1)
	pak = le.AppendUint32(pak, 11)
	pak = le.AppendUint64(pak, uint64(len(payload)))
	pak = le.AppendUint64(pak, uint64(len(index)))
	pak = append(pak, hash[:]...)
	return append(pak, make([]byte, 160)...)
}

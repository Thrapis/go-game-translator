package steamdepot

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/progress"
	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz/lzma"
)

func TestDownloadSelectedFiles(t *testing.T) {
	first, second := []byte("hello "), []byte("world")
	chunk1, raw1 := fixtureChunk(t, first, 0)
	chunk2, raw2 := fixtureChunk(t, second, uint64(len(first)))
	unselected, _ := fixtureChunk(t, []byte("other"), 0)
	payload := fixtureFile(`game\loc.txt`, append(bytes.Clone(first), second...), chunk2, chunk1)
	payload = append(payload, fixtureFile("other.dat", []byte("other"), unselected)...)
	payload = append(payload, fixtureFile("empty.txt", nil)...)
	bodies := map[string][]byte{
		fmt.Sprintf("/depot/10/chunk/%x", sha1.Sum(first)):  raw1,
		fmt.Sprintf("/depot/10/chunk/%x", sha1.Sum(second)): raw2,
	}
	depot, requests := fixtureDepot(t, payload, bodies)
	expected := []File{{Path: "empty.txt"}, {Path: "game/loc.txt", Size: 11}, {Path: "other.dat", Size: 5}}
	if files := depot.Files(); !reflect.DeepEqual(files, expected) {
		t.Fatalf("Files() = %#v; want %#v", files, expected)
	}

	parent := t.TempDir()
	dir, err := depot.Download(context.Background(), parent, []string{`game\loc.txt`, "empty.txt"})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"game/loc.txt": "hello world", "empty.txt": ""} {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v; want %q", name, data, err, want)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("chunk requests = %d; want 2", requests.Load())
	}
}

func TestOpenFileReadsOnlyIntersectingChunks(t *testing.T) {
	first, second := []byte("hello "), []byte("world")
	chunk1, _ := fixtureChunk(t, first, 0)
	chunk2, raw2 := fixtureChunk(t, second, uint64(len(first)))
	payload := fixtureFile("archive.vpk", append(bytes.Clone(first), second...), chunk2, chunk1)
	depot, requests := fixtureDepot(t, payload, map[string][]byte{
		fmt.Sprintf("/depot/10/chunk/%x", sha1.Sum(second)): raw2,
	})
	reader, err := depot.OpenFile(context.Background(), "archive.vpk")
	if err != nil {
		t.Fatal(err)
	}
	for offset, expected := range map[int64]string{6: "wo", 9: "ld"} {
		data := make([]byte, len(expected))
		n, err := reader.ReadAt(data, offset)
		if err != nil || n != len(data) || string(data) != expected {
			t.Fatalf("ReadAt(%d) = %q, %d, %v; want %q", offset, data, n, err, expected)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("chunk requests = %d; want 1", requests.Load())
	}
}

func TestFileFingerprintReadsManifestOnly(t *testing.T) {
	first, second := []byte("hello"), []byte("world")
	payload := fixtureFile(`game\first.txt`, first,
		fixtureChunkFields(first[:2], 0, 100), fixtureChunkFields(first[2:], 2, 100))
	payload = append(payload, fixtureFile(`game\second.txt`, second,
		fixtureChunkFields(second, 0, 100))...)
	payload = append(payload, fixtureFile("empty.txt", nil)...)
	depot, requests := fixtureDepot(t, payload, nil)

	for path, content := range map[string][]byte{
		"game/first.txt":  first,
		`game\first.txt`:  first,
		"game/second.txt": second,
		"empty.txt":       nil,
	} {
		want := fmt.Sprintf("%x", sha1.Sum(content))
		if got, err := depot.FileFingerprint(path); err != nil || got != want {
			t.Errorf("FileFingerprint(%q) = %q, %v; want %q", path, got, err, want)
		}
		info, err := depot.FileInfo(path)
		if err != nil || info.Size != uint64(len(content)) || info.Fingerprint != want ||
			info.Path != strings.ReplaceAll(path, `\`, "/") {
			t.Errorf("FileInfo(%q) = %+v, %v", path, info, err)
		}
	}
	for _, path := range []string{"", `..\outside.txt`, "missing.txt"} {
		if got, err := depot.FileFingerprint(path); err == nil || got != "" {
			t.Errorf("FileFingerprint(%q) = %q, %v; want an empty fingerprint and an error", path, got, err)
		}
	}
	if requests.Load() != 0 {
		t.Errorf("content requests = %d; want 0", requests.Load())
	}
}

func TestDownloadSelectedReportsOnlyVerifiedBytesAcrossDepots(t *testing.T) {
	first, second := []byte("hello"), []byte("world!")
	newDepot := func(name string, content []byte, corrupt bool) *Depot {
		chunk, raw := fixtureChunk(t, content, 0)
		url := fmt.Sprintf("/depot/10/chunk/%x", sha1.Sum(content))
		if corrupt {
			// Valid chunk hashes, incorrect whole-file hash.
			content = bytes.Repeat([]byte("x"), len(content))
		}
		depot, _ := fixtureDepot(t, fixtureFile(name, content, chunk), map[string][]byte{
			url: raw,
		})
		return depot
	}
	for _, corrupt := range []bool{false, true} {
		var updates []progress.Update
		ctx := progress.WithObserver(t.Context(), func(u progress.Update) { updates = append(updates, u) })
		parent := t.TempDir()
		out, err := DownloadSelected(ctx, parent, []Selection{
			{Depot: newDepot("base/text", first, false), Paths: []string{"base/text"}},
			{Depot: newDepot("ep/text", second, corrupt), Paths: []string{"ep/text"}},
		})
		if corrupt {
			if err == nil || !strings.Contains(err.Error(), "file SHA-1") || len(updates) != 2 {
				t.Fatalf("corrupt download: %v, progress %+v", err, updates)
			}
			assertEmptyDir(t, parent)
		} else {
			if err != nil || len(updates) != 4 || !updates[3].Done || updates[3].Completed != 11 {
				t.Fatalf("verified download: %v, progress %+v", err, updates)
			}
			data, err := os.ReadFile(filepath.Join(out, "ep", "text"))
			if err != nil || !bytes.Equal(data, second) {
				t.Fatalf("expansion text = %q, %v", data, err)
			}
		}
		if updates[0].Unit != progress.Bytes || updates[0].Total != 11 || updates[0].Completed != 0 ||
			updates[1].Completed != 5 || updates[1].Done {
			t.Fatalf("unexpected progress: %+v", updates)
		}
	}
}

func TestDownloadValidatesSelectionBeforeFetching(t *testing.T) {
	chunk, _ := fixtureChunk(t, []byte("hello"), 0)
	payload := fixtureFile("valid.txt", []byte("hello"), chunk)
	payload = append(payload, fixtureFile("../outside.txt", nil)...)
	payload = append(payload, fixtureFile(".. /outside.txt", nil)...)
	depot, requests := fixtureDepot(t, payload, nil)
	parent := t.TempDir()
	for _, paths := range [][]string{nil, {"valid.txt", "missing.txt"}, {"../outside.txt"}} {
		if _, err := depot.Download(context.Background(), parent, paths); err == nil {
			t.Errorf("expected error for selection %q", paths)
		}
	}
	if runtime.GOOS == "windows" {
		_, err := depot.Download(context.Background(), parent, []string{".. /outside.txt"})
		if err == nil || !strings.Contains(err.Error(), "invalid depot file path") {
			t.Errorf("expected path validation error for Windows dot alias, got %v", err)
		}
	}
	if requests.Load() != 0 {
		t.Errorf("chunk requests = %d; want 0", requests.Load())
	}
	assertEmptyDir(t, parent)
}

func TestDownloadDiscardsCorruptDownload(t *testing.T) {
	chunk, _ := fixtureChunk(t, []byte("hello"), 0)
	_, corrupt := fixtureChunk(t, []byte("wrong"), 0)
	payload := fixtureFile("valid.txt", []byte("hello"), chunk)
	depot, _ := fixtureDepot(t, payload, map[string][]byte{
		fmt.Sprintf("/depot/10/chunk/%x", sha1.Sum([]byte("hello"))): corrupt,
	})
	parent := t.TempDir()
	if _, err := depot.Download(context.Background(), parent, []string{"valid.txt"}); err == nil ||
		!strings.Contains(err.Error(), "SHA-1") {
		t.Fatalf("expected chunk integrity error, got %v", err)
	}
	assertEmptyDir(t, parent)
}

func TestDownloadLZMAChunk(t *testing.T) {
	content := bytes.Repeat([]byte("Steam VZip fixture\n"), 256)
	var classic bytes.Buffer
	writer, err := (lzma.WriterConfig{Size: int64(len(content))}).NewWriter(&classic)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	crc := crc32.ChecksumIEEE(content)
	frame := binary.LittleEndian.AppendUint32([]byte("VZa"), crc)
	frame = append(frame, classic.Bytes()[:5]...)
	frame = append(frame, classic.Bytes()[lzma.HeaderLen:]...)
	frame = binary.LittleEndian.AppendUint32(frame, crc)
	frame = binary.LittleEndian.AppendUint32(frame, uint32(len(content)))
	frame = append(frame, "zv"...)

	testDownloadCompressedChunk(t, content, frame)
}

func TestDownloadZstandardChunk(t *testing.T) {
	content := bytes.Repeat([]byte("Steam Zstandard fixture\n"), 256)
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()

	crc := crc32.ChecksumIEEE(content)
	frame := binary.LittleEndian.AppendUint32([]byte("VSZa"), crc)
	frame = encoder.EncodeAll(content, frame)
	frame = binary.LittleEndian.AppendUint32(frame, crc)
	frame = binary.LittleEndian.AppendUint32(frame, uint32(len(content)))
	frame = binary.LittleEndian.AppendUint32(frame, 0)
	frame = append(frame, "zsv"...)

	testDownloadCompressedChunk(t, content, frame)

	t.Run("rejects wrong footer size", func(t *testing.T) {
		_, err := decodeChunk(frame, int64(len(content)-1))
		if err == nil || !strings.Contains(err.Error(), "size does not match manifest") {
			t.Fatalf("expected size mismatch, got %v", err)
		}
	})
	t.Run("limits decoded output to manifest size", func(t *testing.T) {
		shorter := bytes.Clone(frame)
		binary.LittleEndian.PutUint32(shorter[len(shorter)-11:], uint32(len(content)-1))
		if _, err := decodeChunk(shorter, int64(len(content)-1)); err == nil {
			t.Fatal("expected decoder to reject oversized output")
		}
	})
}

func testDownloadCompressedChunk(t *testing.T, content, frame []byte) {
	t.Helper()
	raw := fixtureEncrypt(frame)
	chunk := fixtureChunkFields(content, 0, len(raw))
	payload := fixtureFile("loc.txt", content, chunk)
	depot, _ := fixtureDepot(t, payload, map[string][]byte{
		fmt.Sprintf("/depot/10/chunk/%x", sha1.Sum(content)): raw,
	})
	dir, err := depot.Download(context.Background(), t.TempDir(), []string{"loc.txt"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "loc.txt"))
	if err != nil || !bytes.Equal(data, content) {
		t.Fatalf("downloaded %d bytes, err = %v; want %d exact bytes", len(data), err, len(content))
	}
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging parent entries = %v, %v; want empty", entries, err)
	}
}

// All fixture encryption uses a synthetic depot key.
var fixtureKey = bytes.Repeat([]byte{0x42}, 32)

func fixtureDepot(t *testing.T, payload []byte, chunks map[string][]byte) (*Depot, *atomic.Int32) {
	t.Helper()
	metadata := append(fixtureNumber(1, 10), fixtureNumber(2, 20)...)
	metadata = append(metadata, fixtureNumber(4, 1)...)
	var manifest []byte
	for _, section := range []struct {
		magic uint32
		body  []byte
	}{
		{0x71F617D0, payload}, {0x1F4812BE, metadata}, {0x1B81B817, nil},
	} {
		manifest = binary.LittleEndian.AppendUint32(manifest, section.magic)
		manifest = binary.LittleEndian.AppendUint32(manifest, uint32(len(section.body)))
		manifest = append(manifest, section.body...)
	}
	manifest = binary.LittleEndian.AppendUint32(manifest, 0x32C415AB)
	zipped := fixtureZip(t, manifest)
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/depot/10/manifest/20/5/30" {
			_, _ = w.Write(zipped)
			return
		}
		requests.Add(1)
		if data, ok := chunks[r.URL.Path]; ok {
			_, _ = w.Write(data)
			return
		}
		t.Errorf("unexpected chunk request: %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	depot, err := Open(context.Background(), server.Client(), server.URL, ManifestRef{
		DepotID: 10, ManifestID: 20, RequestCode: 30,
	}, fixtureKey)
	if err != nil {
		t.Fatal(err)
	}
	return depot, &requests
}

func fixtureChunk(t *testing.T, content []byte, offset uint64) (fields, raw []byte) {
	t.Helper()
	raw = fixtureEncrypt(fixtureZip(t, content))
	return fixtureChunkFields(content, offset, len(raw)), raw
}

func fixtureChunkFields(content []byte, offset uint64, packedSize int) []byte {
	hash := sha1.Sum(content)
	fields := fixtureBytes(1, hash[:])
	fields = append(fields, fixtureNumber(3, offset)...)
	fields = append(fields, fixtureNumber(4, uint64(len(content)))...)
	return append(fields, fixtureNumber(5, uint64(packedSize))...)
}

func fixtureFile(name string, content []byte, chunks ...[]byte) []byte {
	encoded := base64.StdEncoding.EncodeToString(fixtureEncrypt(append([]byte(name), 0)))
	hash := sha1.Sum(content)
	file := fixtureBytes(1, []byte(encoded))
	file = append(file, fixtureNumber(2, uint64(len(content)))...)
	file = append(file, fixtureBytes(5, hash[:])...)
	for _, chunk := range chunks {
		file = append(file, fixtureBytes(6, chunk)...)
	}
	return fixtureBytes(1, file)
}

func fixtureBytes(field uint64, b []byte) []byte {
	tag := binary.AppendUvarint(nil, field<<3|2)
	return append(binary.AppendUvarint(tag, uint64(len(b))), b...)
}

func fixtureNumber(field, value uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, field<<3), value)
}

func fixtureZip(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	entry, err := writer.Create("data")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func fixtureEncrypt(data []byte) []byte {
	block, _ := aes.NewCipher(fixtureKey)
	iv := bytes.Repeat([]byte{0x37}, aes.BlockSize)
	padding := aes.BlockSize - len(data)%aes.BlockSize
	plain := append(bytes.Clone(data), bytes.Repeat([]byte{byte(padding)}, padding)...)
	out := make([]byte, aes.BlockSize+len(plain))
	block.Encrypt(out, iv)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out[aes.BlockSize:], plain)
	return out
}

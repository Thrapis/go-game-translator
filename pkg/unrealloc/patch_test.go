package unrealloc

import (
	"bytes"
	"crypto/sha1"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func TestPatchContainerRoundTrip(t *testing.T) {
	first := patchChunk{id: [12]byte{1}, path: "Game/Content/Text/A.uasset", data: []byte("first asset")}
	second := patchChunk{id: [12]byte{2}, path: "Game/Content/Text/B.uasset", data: []byte("second")}
	header := patchChunk{id: [12]byte{3}, data: []byte("package store")}
	chunks := []patchChunk{first, second, header}
	rawTOC, cas, err := encodePatch(chunks, patchDirectory(chunks[:2]), []byte{1, 2, 3}, 8, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if len(cas)%16 != 0 {
		t.Fatalf("container ends at %d bytes; Unreal requires a complete aligned read", len(cas))
	}
	toc, err := readTOC(rawTOC)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	err = toc.visitPaths(func(path string, i uint32) error {
		seen++
		if path != chunks[i].path {
			t.Errorf("chunk %d path: %q, want %q", i, path, chunks[i].path)
		}
		return nil
	})
	if err != nil || seen != 2 {
		t.Fatalf("visited %d patch entries: %v", seen, err)
	}
	for i, chunk := range chunks {
		got, err := toc.readChunk(bytes.NewReader(cas), uint32(i))
		if err != nil || !bytes.Equal(got, chunk.data) {
			t.Fatalf("chunk %d: %q, %v", i, got, err)
		}
	}

	root := t.TempDir()
	tocPath := filepath.Join(root, "fixture.utoc")
	casPath := filepath.Join(root, "fixture.ucas")
	if err := os.WriteFile(tocPath, rawTOC, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(casPath, cas, 0o644); err != nil {
		t.Fatal(err)
	}
	var extracted []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) {
		if u.Phase == progress.Extract {
			extracted = append(extracted, u)
		}
	})
	out := filepath.Join(root, "selected")
	if err := extractMatching(ctx, tocPath, casPath, "A", out, false); err != nil {
		t.Fatal(err)
	}
	want := []progress.Update{
		{Phase: progress.Extract, Detail: "A", Unit: progress.Files, Total: 1},
		{Phase: progress.Extract, Detail: "A", Unit: progress.Files, Total: 1, Completed: 1},
		{Phase: progress.Extract, Detail: "A", Unit: progress.Files, Total: 1, Completed: 1, Done: true},
	}
	if !slices.Equal(extracted, want) {
		t.Fatalf("matched extraction updates = %+v; want %+v", extracted, want)
	}
	got, err := os.ReadFile(filepath.Join(out, "A.uasset"))
	if err != nil || !bytes.Equal(got, first.data) {
		t.Fatalf("extracted asset = %q, %v; want %q", got, err, first.data)
	}
}

func TestMountPakIndexes(t *testing.T) {
	data := mountPak()
	footer := data[len(data)-204:]
	indexSize := int(le.Uint64(footer[16:]))
	index := data[:indexSize]
	hash := sha1.Sum(index)
	if le.Uint32(footer) != 0x5a6f12e1 || !bytes.Equal(hash[:], footer[24:44]) {
		t.Fatal("invalid mount Pak footer")
	}
	for _, descriptor := range []int{26, 66} {
		offset := int(le.Uint64(index[descriptor+4:]))
		size := int(le.Uint64(index[descriptor+12:]))
		hash := sha1.Sum(data[offset : offset+size])
		if !bytes.Equal(hash[:], index[descriptor+20:descriptor+40]) {
			t.Fatal("invalid mount Pak secondary index")
		}
	}
}

// Package steamfixture serves synthetic, metadata-only manifests for adapter tests.
package steamfixture

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/steamdepot"
)

// Open serves a manifest and fails the test if any file content is requested.
// The supplied text values determine the advertised sizes and hashes.
func Open(t *testing.T, depotID uint32, manifestID uint64, files map[string]string) *steamdepot.Depot {
	t.Helper()
	var payload []byte
	for name, content := range files {
		hash := sha1.Sum([]byte(content))
		file := append(field(1, []byte(name)), number(2, uint64(len(content)))...)
		file = append(file, field(5, hash[:])...)
		payload = append(payload, field(1, file)...)
	}
	metadata := append(number(1, uint64(depotID)), number(2, manifestID)...)
	var raw []byte
	for _, section := range []struct {
		magic uint32
		body  []byte
	}{{0x71F617D0, payload}, {0x1F4812BE, metadata}, {0x1B81B817, nil}} {
		raw = binary.LittleEndian.AppendUint32(raw, section.magic)
		raw = binary.LittleEndian.AppendUint32(raw, uint32(len(section.body)))
		raw = append(raw, section.body...)
	}
	raw = binary.LittleEndian.AppendUint32(raw, 0x32C415AB)
	var compressed bytes.Buffer
	writer := zip.NewWriter(&compressed)
	entry, err := writer.Create("manifest")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	manifestPath := fmt.Sprintf("/depot/%d/manifest/%d/5/1", depotID, manifestID)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != manifestPath {
			t.Errorf("unexpected content request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(compressed.Bytes())
	}))
	t.Cleanup(server.Close)
	ref := steamdepot.ManifestRef{DepotID: depotID, ManifestID: manifestID, RequestCode: 1}
	depot, err := steamdepot.Open(t.Context(), server.Client(), server.URL, ref, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return depot
}

func number(tag, n uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, tag<<3), n)
}

func field(tag uint64, data []byte) []byte {
	key := binary.AppendUvarint(nil, tag<<3|2)
	return append(binary.AppendUvarint(key, uint64(len(data))), data...)
}

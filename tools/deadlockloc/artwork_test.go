package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractArtworkFromVPK(t *testing.T) {
	const hero = "panorama/images/heroes/hero_names/hero_localized.vsvg_c"
	const shop = "panorama/images/shop/shop_logo_psd.vtex_c"
	const unrelated = "panorama/images/heroes/hero_card_psd.vtex_c"
	pack, err := writeVPK(map[string][]byte{hero: []byte("hero"), unrelated: []byte("unrelated")})
	if err != nil {
		t.Fatal(err)
	}
	// A second fixture stores its body in a numbered archive with preload bytes.
	var tree bytes.Buffer
	tree.WriteString("vtex_c\x00panorama/images/shop\x00shop_logo_psd\x00")
	header := []any{crc32.ChecksumIEEE([]byte("logo")), uint16(1), uint16(7), uint32(2), uint32(3), uint16(0xffff)}
	for _, field := range header {
		if err := binary.Write(&tree, binary.LittleEndian, field); err != nil {
			t.Fatal(err)
		}
	}
	tree.WriteString("l\x00\x00\x00")
	index := make([]byte, 28)
	binary.LittleEndian.PutUint32(index, 0x55AA1234)
	binary.LittleEndian.PutUint32(index[4:], 2)
	binary.LittleEndian.PutUint32(index[8:], uint32(tree.Len()))
	index = append(index, tree.Bytes()...)

	for _, test := range []struct {
		name string
		vpk  []byte
		path string
		want string
	}{
		{"embedded", pack, hero, "hero"}, {"numbered", index, shop, "logo"},
	} {
		t.Run(test.name, func(t *testing.T) {
			out := t.TempDir()
			open := func(name string) (io.ReaderAt, error) {
				switch name {
				case "pak01_dir.vpk":
					return bytes.NewReader(test.vpk), nil
				case "pak01_007.vpk":
					return bytes.NewReader([]byte("xxogo")), nil
				default:
					t.Fatalf("unexpected archive %q", name)
					return nil, nil
				}
			}
			if err := extractArtwork(context.Background(), out, "pak01_dir.vpk", open); err != nil {
				t.Fatal(err)
			}
			base := filepath.Join(out, "images", "_compiled", "en")
			got, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(test.path)))
			if err != nil || string(got) != test.want {
				t.Fatalf("asset = %q, %v; want %q", got, err, test.want)
			}
			if _, err := os.Stat(filepath.Join(base, filepath.FromSlash(unrelated))); !os.IsNotExist(err) {
				t.Fatalf("unrelated image was selected: %v", err)
			}
		})
	}
}

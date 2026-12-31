package deadlockloc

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
		lang string
		vpk  []byte
		path string
		want string
	}{
		{"embedded", "uk", pack, hero, "hero"}, {"numbered", "pl", index, shop, "logo"},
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
			if err := extractArtwork(context.Background(), out, "pak01_dir.vpk", test.lang, open); err != nil {
				t.Fatal(err)
			}
			base := filepath.Join(out, "images", "_compiled", test.lang)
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

func TestExtractInstalledArtwork(t *testing.T) {
	root := t.TempDir()
	input, out := filepath.Join(root, "localization"), filepath.Join(root, "snapshot")
	const asset = "panorama/images/heroes/hero_names/hero_localized.vsvg_c"
	template := make([]byte, 34)
	binary.LittleEndian.PutUint32(template[:4], uint32(len(template)))
	binary.LittleEndian.PutUint32(template[8:], 8)
	binary.LittleEndian.PutUint32(template[12:], 1)
	copy(template[16:], "DATA")
	binary.LittleEndian.PutUint32(template[20:], 8)
	binary.LittleEndian.PutUint32(template[24:], 6)
	for _, lang := range []string{"en", "ru", "uk", "pl"} {
		writeFile(t, filepath.Join(input, "main_"+gameLang[lang]+".txt"), lang)
		if lang == "uk" {
			continue // An uninstalled language must not create an empty artwork tree.
		}
		vector, err := buildVSVG(template, []byte(`<svg id="`+lang+`"/>`))
		if err != nil {
			t.Fatal(err)
		}
		pack, err := writeVPK(map[string][]byte{asset: vector})
		if err != nil {
			t.Fatal(err)
		}
		folder := "citadel"
		if lang != "en" {
			folder += "_" + gameLang[lang]
		}
		writeFile(t, filepath.Join(root, folder, "pak01_dir.vpk"), string(pack))
	}
	index := filepath.Join(root, "citadel", "pak01_dir.vpk")
	if err := runExtract([]string{"-in", input, "-vpk", index, "-out", out}); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "ru", "pl"} {
		data, err := os.ReadFile(filepath.Join(out, "images", lang, "hero_names", "hero.svg"))
		if err != nil || string(data) != `<svg id="`+lang+`"/>` {
			t.Fatalf("%s SVG = %q, %v", lang, data, err)
		}
	}
	for _, folder := range []string{filepath.Join("images", "uk"), filepath.Join("images", "_compiled", "uk")} {
		if _, err := os.Stat(filepath.Join(out, folder)); !os.IsNotExist(err) {
			t.Fatalf("unexpected output for missing Ukrainian VPK: %s (%v)", folder, err)
		}
	}
}

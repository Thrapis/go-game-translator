package deadlockloc

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

const (
	deadlockVPK = "game/citadel/pak01_dir.vpk"
	imagePrefix = "panorama/images/"
)

type artworkEntry struct {
	name string
	vpkEntry
}

func extractArtwork(ctx context.Context, out, index, lang string, open func(string) (io.ReaderAt, error)) error {
	prefix, ok := strings.CutSuffix(index, "_dir.vpk")
	if !ok {
		return errors.New("artwork requires a *_dir.vpk index")
	}
	reader, err := open(index)
	if err != nil {
		return err
	}
	if closer, ok := reader.(io.Closer); ok {
		defer closer.Close()
	}
	var header [28]byte
	if _, err := reader.ReadAt(header[:], 0); err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(header[:4]) != 0x55aa1234 || binary.LittleEndian.Uint32(header[4:8]) != 2 {
		return errors.New("expected a VPK v2 index")
	}
	treeSize := binary.LittleEndian.Uint32(header[8:12])
	if treeSize > 64<<20 {
		return errors.New("VPK index is too large")
	}
	indexData := make([]byte, len(header)+int(treeSize))
	copy(indexData, header[:])
	if _, err := reader.ReadAt(indexData[len(header):], int64(len(header))); err != nil {
		return err
	}
	entries, embeddedStart, err := readVPKEntries(indexData)
	if err != nil {
		return err
	}
	textures := make(map[string]string, len(texturePaths))
	for editable, compiled := range texturePaths {
		localized := strings.Replace(compiled, "_english_", "_"+gameLang[lang]+"_", 1)
		if _, ok := entries[imagePrefix+localized]; ok {
			compiled = localized
		}
		textures[imagePrefix+compiled] = editable
	}
	var chosen []artworkEntry
	for name, entry := range entries {
		heroName := path.Dir(name) == imagePrefix+"heroes/hero_names" && strings.HasSuffix(name, ".vsvg_c")
		factionLogo := name == imagePrefix+"hud/objectives/team1_patron_logo.vsvg_c"
		if textures[name] != "" || heroName || factionLogo {
			chosen = append(chosen, artworkEntry{name, entry})
		}
	}
	if len(chosen) == 0 {
		return errors.New("no Deadlock localization artwork found in VPK")
	}
	slices.SortFunc(chosen, func(a, b artworkEntry) int {
		if order := cmp.Compare(a.archive, b.archive); order != 0 {
			return order
		}
		return cmp.Compare(a.offset, b.offset)
	})
	phase := progress.Start(ctx, progress.Extract, lang, progress.Entries, len(chosen))
	for group := chosen; len(group) > 0; {
		end := 1
		for end < len(group) && group[end].archive == group[0].archive {
			end++
		}
		if group[0].archive == 0x7fff {
			embeddedSize := int64(binary.LittleEndian.Uint32(header[12:16]))
			embedded := io.NewSectionReader(reader, int64(embeddedStart), embeddedSize)
			err = writeArtwork(ctx, out, lang, embedded, group[:end], textures, &phase)
		} else {
			err = extractArtworkArchive(ctx, out, lang, fmt.Sprintf("%s_%03d.vpk", prefix, group[0].archive), group[:end], textures, open, &phase)
		}
		if err != nil {
			return err
		}
		group = group[end:]
	}
	phase.Finish()
	fmt.Printf("extracted %d compiled images to %s\n", len(chosen), filepath.Join(out, "images", "_compiled", lang))
	return nil
}

func extractArtworkArchive(ctx context.Context, out, lang, name string, entries []artworkEntry, textures map[string]string,
	open func(string) (io.ReaderAt, error), phase *progress.Tracker,
) error {
	reader, err := open(name)
	if err != nil {
		return err
	}
	if closer, ok := reader.(io.Closer); ok {
		defer closer.Close()
	}
	return writeArtwork(ctx, out, lang, reader, entries, textures, phase)
}

func writeArtwork(ctx context.Context, out, lang string, reader io.ReaderAt, entries []artworkEntry, textures map[string]string, phase *progress.Tracker) error {
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		relative, err := filepath.Localize(entry.name)
		if err != nil || strings.ContainsAny(entry.name, "\\:\x00") || entry.offset < 0 || entry.size < 0 || entry.size > 64<<20 {
			return fmt.Errorf("invalid VPK artwork entry %q", entry.name)
		}
		data := make([]byte, len(entry.preload)+entry.size)
		copy(data, entry.preload)
		if entry.size != 0 {
			if _, err := reader.ReadAt(data[len(entry.preload):], int64(entry.offset)); err != nil {
				return fmt.Errorf("read VPK artwork %s: %w", entry.name, err)
			}
		}
		if crc32.ChecksumIEEE(data) != entry.crc {
			return fmt.Errorf("VPK artwork CRC mismatch: %s", entry.name)
		}
		target := filepath.Join(out, "images", "_compiled", lang, relative)
		if err := writeArtworkFile(target, data); err != nil {
			return err
		}
		var editable string
		var decoded []byte
		switch {
		case textures[entry.name] != "":
			editable, decoded = textures[entry.name], editableTexture(data)
		case strings.HasSuffix(entry.name, "_localized.vsvg_c"):
			editable = "hero_names/" + strings.TrimSuffix(path.Base(entry.name), "_localized.vsvg_c") + ".svg"
			decoded = editableVector(data)
		}
		if editable != "" {
			if decoded == nil {
				fmt.Fprintf(os.Stderr, "warn: kept %s as a compiled image; no editable copy could be decoded\n", entry.name)
			} else if err := writeArtworkFile(filepath.Join(out, "images", lang, filepath.FromSlash(editable)), decoded); err != nil {
				return err
			}
		}
		phase.Advance()
	}
	return nil
}

func writeArtworkFile(target string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0644)
}

func editableVector(data []byte) []byte {
	blocks, err := resourceBlocks(data)
	block, ok := blocks["DATA"]
	if err != nil || !ok || block.size < 6 || block.dataAt < 0 || block.dataAt > len(data)-block.size {
		return nil
	}
	raw := data[block.dataAt+6 : block.dataAt+block.size]
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	for {
		token, err := decoder.Token()
		if err != nil {
			return nil
		}
		if start, ok := token.(xml.StartElement); ok {
			if start.Name.Local == "svg" {
				return raw
			}
			return nil
		}
	}
}

func editableTexture(data []byte) []byte {
	blocks, err := resourceBlocks(data)
	block, ok := blocks["DATA"]
	if err != nil || !ok || block.size < 28 || block.dataAt < 0 || block.dataAt > len(data)-block.size {
		return nil
	}
	header := uint64(binary.LittleEndian.Uint32(data[:4]))
	if header > uint64(len(data)) {
		return nil
	}
	pixels := data[header:]
	meta := data[block.dataAt : block.dataAt+28]
	switch meta[26] {
	case 16, 18:
		if _, err := png.DecodeConfig(bytes.NewReader(pixels)); err == nil {
			return pixels
		}
	case 28: // premultiplied BGRA8888, one face and one mip
		w, h := int(binary.LittleEndian.Uint16(meta[20:])), int(binary.LittleEndian.Uint16(meta[22:]))
		if w == 0 || h == 0 || uint64(w)*uint64(h)*4 != uint64(len(pixels)) ||
			binary.LittleEndian.Uint16(meta[24:]) != 1 || meta[27] != 1 {
			return nil
		}
		im := image.NewRGBA(image.Rect(0, 0, w, h))
		for i := 0; i < len(pixels); i += 4 {
			im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = pixels[i+2], pixels[i+1], pixels[i], pixels[i+3]
		}
		var out bytes.Buffer
		if err := png.Encode(&out, im); err == nil {
			return out.Bytes()
		}
	}
	return nil
}

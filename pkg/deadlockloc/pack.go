package deadlockloc

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"flag"
	"fmt"
	"hash/crc32"
	"image"
	_ "image/png"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/valvekv"
	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

var texturePaths = map[string]string{
	"hud/killing_blow.png":             "hud/text_images/killing_blow/killing_blow_english_png.vtex_c",
	"npe/npe_heroes3.png":              "npe/text_images/npe_heroes/npe_heroes3_english_png.vtex_c",
	"objectives/team1_patron_logo.png": "hud/objectives/team1_patron_logo_psd.vtex_c",
	"objectives/team2_patron_logo.png": "hud/objectives/team2_patron_logo_psd.vtex_c",
	"shop/logo_broker.png":             "shop/corrupted_items/logo_broker_psd.vtex_c",
	"shop/shop_logo.png":               "shop/shop_logo_psd.vtex_c",
	"shop/shop_logo_ui.png":            "shop/shop_logo_ui_psd.vtex_c",
	"shop/sticker_upgrade.png":         "shop/catalog/sticker_discount_psd.vtex_c",
}

func runPack(args []string) error {
	fl := flag.NewFlagSet("pack", flag.ContinueOnError)
	in := fl.String("in", "", "project folder (required)")
	out := fl.String("out", "", "output VPK path (required)")
	xlfDir := fl.String("xliff", "", "XLIFF directory (default <in>/xliff/en-be-out)")
	images := fl.String("images", "", "localized artwork directory (default <in>/images/be)")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *in == "" || *out == "" {
		return errorsUsage("pack requires -in and -out")
	}
	result, err := Pack(context.Background(), PackOptions{Project: *in, Output: *out, XLIFF: *xlfDir, Images: *images})
	if err != nil {
		return err
	}
	fmt.Printf("built %s (%d bytes): %d strings, %d image resources, %d VPK entries\n", *out, result.Bytes, result.Strings, result.Images, result.Entries)
	if result.Skipped > 0 {
		fmt.Printf("skipped %d targets marked needs-review-translation; refreshed source text remains in the VPK\n", result.Skipped)
	}
	fmt.Printf("SHA256 %x\n", result.SHA256)
	return nil
}

// PackOptions selects the project, output VPK and optional input directories.
// XLIFF defaults to Project/xliff/en-be-out and Images to Project/images/be.
// TextOnly skips artwork entirely.
// DestinationLanguage selects the stock text files to patch, using a Deadlock
// project locale code (default "en"). XLIFF still uses English as its source.
type PackOptions struct {
	Project, Output, XLIFF, Images string
	DestinationLanguage            string
	TextOnly                       bool
}

// PackResult reports what the written VPK contains.
type PackResult struct {
	Bytes, Strings, Skipped, Images, Entries int
	SHA256                                   [sha256.Size]byte
}

// Pack builds, verifies and writes a Deadlock VPK.
func Pack(ctx context.Context, opts PackOptions) (PackResult, error) {
	return pack(ctx, opts, true)
}

// PackFiltered builds a VPK using the targets already selected by the caller.
// XLIFF review states do not affect inclusion, and invalid targets are errors.
func PackFiltered(ctx context.Context, opts PackOptions) (PackResult, error) {
	return pack(ctx, opts, false)
}

func pack(ctx context.Context, opts PackOptions, skipReview bool) (PackResult, error) {
	if opts.Project == "" || opts.Output == "" {
		return PackResult{}, fmt.Errorf("pack requires a project and output path")
	}
	if err := ctx.Err(); err != nil {
		return PackResult{}, err
	}
	if opts.DestinationLanguage == "" {
		opts.DestinationLanguage = "en"
	}
	if _, ok := gameLang[opts.DestinationLanguage]; !ok {
		return PackResult{}, fmt.Errorf("unknown destination language %q", opts.DestinationLanguage)
	}
	if opts.XLIFF == "" {
		opts.XLIFF = filepath.Join(opts.Project, "xliff", "en-be-out")
	}
	if opts.TextOnly {
		opts.Images = ""
	} else if opts.Images == "" {
		opts.Images = filepath.Join(opts.Project, "images", "be")
	}
	files, stringsCount, skippedCount, imageCount, err := packFiles(ctx, opts, skipReview)
	if err != nil {
		return PackResult{}, err
	}
	archive := progress.Start(ctx, progress.Package, "VPK", progress.Entries, len(files))
	data, err := encodeVPK(files, archive.Advance)
	if err != nil {
		return PackResult{}, err
	}
	if err := verifyVPK(data, files); err != nil {
		return PackResult{}, err
	}
	archive.Finish()
	if err := ctx.Err(); err != nil {
		return PackResult{}, err
	}
	if err := os.MkdirAll(filepath.Dir(opts.Output), 0o755); err != nil {
		return PackResult{}, err
	}
	publish := progress.Start(ctx, progress.Publish, "VPK", progress.Files, 1)
	if err := publish.Step(os.WriteFile(opts.Output, data, 0o644)); err != nil {
		return PackResult{}, err
	}
	publish.Finish()
	return PackResult{
		Bytes: len(data), Strings: stringsCount, Skipped: skippedCount, Images: imageCount,
		Entries: len(files), SHA256: sha256.Sum256(data),
	}, nil
}

func errorsUsage(s string) error { return fmt.Errorf("%s", s) }

func packFiles(ctx context.Context, opts PackOptions, skipReview bool) (map[string][]byte, int, int, int, error) {
	project, xlfDir, images := opts.Project, opts.XLIFF, opts.Images
	destination := opts.DestinationLanguage
	files := map[string][]byte{}
	xlfs, err := filepath.Glob(filepath.Join(xlfDir, "*.xlf"))
	if err != nil {
		return nil, 0, 0, 0, err
	}
	if len(xlfs) == 0 {
		return nil, 0, 0, 0, fmt.Errorf("no XLIFF files in %s", xlfDir)
	}
	sort.Strings(xlfs)
	textRoot := localizationRoot(project)
	stringCount, skippedCount := 0, 0
	text := progress.Start(ctx, progress.Convert, "text", progress.Files, len(xlfs))
	for _, path := range xlfs {
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, 0, err
		}
		f, problems, err := readXLIFF(path)
		if err != nil {
			return nil, 0, 0, 0, err
		}
		targets, skipped, err := packTargets(f, problems, skipReview)
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("%s: %w", path, err)
		}
		skippedCount += skipped
		if len(targets) == 0 {
			text.Advance()
			continue
		}
		rel := filepath.ToSlash(f.Original)
		if destination != "en" {
			stem, ok := strings.CutSuffix(rel, "_"+gameLang["en"]+".txt")
			if f.SourceLang != "en" || !ok {
				return nil, 0, 0, 0, fmt.Errorf("%s: expected English-source XLIFF with an English stock file, got %q and %q", path, f.SourceLang, rel)
			}
			rel = stem + "_" + gameLang[destination] + ".txt"
		}
		local, err := filepath.Localize(rel)
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("%s: invalid destination localization path %q: %w", path, rel, err)
		}
		stock := filepath.Join(textRoot, destination, local)
		raw, err := os.ReadFile(stock)
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("%s: reading stock text for destination language %q: %w", path, destination, err)
		}
		content, err := applyTargets(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), targets, destination != "en")
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("%s: patching stock text %s: %w", path, stock, err)
		}
		files["resource/localization/"+rel] = content
		stringCount += len(targets)
		text.Advance()
	}
	text.Finish()

	if images == "" {
		return files, stringCount, skippedCount, 0, nil
	}
	base := filepath.Join(project, "images", "_compiled", "en", "panorama", "images")
	imageCount := 0
	svgs, err := filepath.Glob(filepath.Join(images, "hero_names", "*.svg"))
	if err != nil {
		return nil, 0, 0, 0, err
	}
	sort.Strings(svgs)
	vectors := progress.Start(ctx, progress.Convert, "SVG", progress.Files, len(svgs))
	for _, path := range svgs {
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, 0, err
		}
		stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		template, err := os.ReadFile(filepath.Join(base, "heroes", "hero_names", stem+"_localized.vsvg_c"))
		if err != nil {
			return nil, 0, 0, 0, err
		}
		svg, err := os.ReadFile(path)
		if err != nil {
			return nil, 0, 0, 0, err
		}
		compiled, err := buildVSVG(template, svg)
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("%s: %w", path, err)
		}
		for _, name := range []string{stem + ".vsvg_c", stem + "_localized.vsvg_c"} {
			files["panorama/images/heroes/hero_names/"+name] = compiled
			imageCount++
		}
		vectors.Advance()
	}
	vectors.Finish()
	var pngs []string
	err = filepath.WalkDir(images, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".png") {
			rel, e := filepath.Rel(images, path)
			if e != nil {
				return e
			}
			pngs = append(pngs, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		return nil, 0, 0, 0, err
	}
	sort.Strings(pngs)
	textures := progress.Start(ctx, progress.Convert, "PNG", progress.Files, len(pngs))
	for _, rel := range pngs {
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, 0, err
		}
		gamePath, ok := texturePaths[rel]
		if !ok {
			return nil, 0, 0, 0, fmt.Errorf("PNG asset has no game resource mapping: %s", rel)
		}
		template, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(gamePath)))
		if err != nil {
			return nil, 0, 0, 0, err
		}
		png, err := os.ReadFile(filepath.Join(images, filepath.FromSlash(rel)))
		if err != nil {
			return nil, 0, 0, 0, err
		}
		compiled, err := buildVTEX(template, png)
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("%s: %w", rel, err)
		}
		files["panorama/images/"+gamePath] = compiled
		imageCount++
		textures.Advance()
	}
	textures.Finish()
	return files, stringCount, skippedCount, imageCount, nil
}

func packTargets(f *xliff.File, problems []xliff.Problem, skipReview bool) (map[string]string, int, error) {
	states := map[string]string{}
	for _, u := range f.Units {
		states[u.ID] = u.State
	}
	var fatal []xliff.Problem
	for _, problem := range problems {
		if !skipReview || states[problem.ID] != "needs-review-translation" {
			fatal = append(fatal, problem)
		}
	}
	if len(fatal) > 0 {
		return nil, 0, fmt.Errorf("invalid targets: %v", fatal)
	}
	targets := map[string]string{}
	skipped := 0
	for _, u := range f.Units {
		if skipReview && u.State == "needs-review-translation" {
			skipped++
			continue
		}
		if u.Target != nil && strings.TrimSpace(xliff.Plain(u.Target)) != "" {
			targets[strings.ToLower(u.ID)] = xliff.Plain(u.Target)
		}
	}
	return targets, skipped, nil
}

func readXLIFF(path string) (*xliff.File, []xliff.Problem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	x, problems, err := xliff.Read(f)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return x, problems, nil
}

type kvToken struct {
	kind       byte
	text       string
	start, end int
}

func kvTokens(s string) ([]kvToken, error) {
	var out []kvToken
	for i := 0; i < len(s); {
		switch {
		case strings.ContainsRune(" \t\r\n", rune(s[i])):
			i++
		case strings.HasPrefix(s[i:], "//"):
			if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
				i += j + 1
			} else {
				i = len(s)
			}
		case s[i] == '"':
			start := i + 1
			i++
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(s) {
				return nil, fmt.Errorf("unterminated KeyValues string")
			}
			out = append(out, kvToken{kind: 's', text: s[start:i], start: start, end: i})
			i++
		case s[i] == '{' || s[i] == '}':
			out = append(out, kvToken{kind: s[i], text: s[i : i+1], start: i, end: i + 1})
			i++
		default:
			i++
		}
	}
	return out, nil
}

func applyTargets(source []byte, targets map[string]string, allowEmptyStock bool) ([]byte, error) {
	s := string(source)
	ts, err := kvTokens(s)
	if err != nil {
		return nil, err
	}
	type edit struct {
		a, b  int
		value string
	}
	var edits []edit
	used := map[string]bool{}
	depth := 0
	var langRoot bool
	for i := 0; i < len(ts); {
		switch {
		case ts[i].kind == 's' && i+1 < len(ts) && ts[i+1].kind == '{':
			if depth == 0 {
				langRoot = strings.EqualFold(ts[i].text, "lang")
			}
			depth++
			i += 2
		case ts[i].kind == '}':
			depth--
			i++
		case ts[i].kind == 's' && i+1 < len(ts) && ts[i+1].kind == 's':
			k := strings.ToLower(ts[i].text)
			header := langRoot && depth == 1 && k == "language"
			if value, ok := targets[k]; ok && !used[k] && !header {
				if !allowEmptyStock && strings.TrimSpace(valvekv.Unescape(ts[i+1].text)) == "" {
					return nil, fmt.Errorf("empty source for %s", k)
				}
				edits = append(edits, edit{ts[i+1].start, ts[i+1].end, escapeKV(value)})
				used[k] = true
			}
			i += 2
		default:
			i++
		}
	}
	if len(used) != len(targets) {
		var missing []string
		for k := range targets {
			if !used[k] {
				missing = append(missing, k)
			}
		}
		sort.Strings(missing)
		if len(missing) > 8 {
			missing = missing[:8]
		}
		return nil, fmt.Errorf("unmatched XLIFF ids: %v", missing)
	}
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		s = s[:e.a] + e.value + s[e.b:]
	}
	return []byte(s), nil
}

func escapeKV(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)
	return r.Replace(s)
}

type resourceBlock struct{ sizeAt, dataAt, size int }

func resourceBlocks(data []byte) (map[string]resourceBlock, error) {
	if len(data) < 16 {
		return nil, fmt.Errorf("resource header is truncated")
	}
	blockOffset := int(binary.LittleEndian.Uint32(data[8:12]))
	count := int(binary.LittleEndian.Uint32(data[12:16]))
	p := 8 + blockOffset
	out := map[string]resourceBlock{}
	for range count {
		if p+12 > len(data) {
			return nil, fmt.Errorf("resource block table is truncated")
		}
		tag := string(data[p : p+4])
		off := int(binary.LittleEndian.Uint32(data[p+4 : p+8]))
		size := int(binary.LittleEndian.Uint32(data[p+8 : p+12]))
		out[tag] = resourceBlock{sizeAt: p + 8, dataAt: p + 4 + off, size: size}
		p += 12
	}
	return out, nil
}

func buildVSVG(template, svg []byte) ([]byte, error) {
	blocks, err := resourceBlocks(template)
	if err != nil {
		return nil, err
	}
	b, ok := blocks["DATA"]
	if !ok || b.dataAt+b.size != len(template) {
		return nil, fmt.Errorf("invalid DATA block")
	}
	payload := make([]byte, 6+len(svg))
	binary.LittleEndian.PutUint32(payload[:4], crc32.ChecksumIEEE(svg))
	copy(payload[6:], svg)
	out := append(append([]byte{}, template[:b.dataAt]...), payload...)
	binary.LittleEndian.PutUint32(out[:4], uint32(len(out)))
	binary.LittleEndian.PutUint32(out[b.sizeAt:b.sizeAt+4], uint32(len(payload)))
	return out, nil
}

func buildVTEX(template, png []byte) ([]byte, error) {
	blocks, err := resourceBlocks(template)
	if err != nil {
		return nil, err
	}
	b, ok := blocks["DATA"]
	if !ok || b.dataAt+28 > len(template) {
		return nil, fmt.Errorf("invalid DATA block")
	}
	header := int(binary.LittleEndian.Uint32(template[:4]))
	w := int(binary.LittleEndian.Uint16(template[b.dataAt+20 : b.dataAt+22]))
	h := int(binary.LittleEndian.Uint16(template[b.dataAt+22 : b.dataAt+24]))
	depth := binary.LittleEndian.Uint16(template[b.dataAt+24 : b.dataAt+26])
	format, mips := template[b.dataAt+26], template[b.dataAt+27]
	if depth != 1 || mips != 1 {
		return nil, fmt.Errorf("unsupported depth/mips %d/%d", depth, mips)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(png))
	if err != nil {
		return nil, err
	}
	if cfg.Width != w || cfg.Height != h {
		return nil, fmt.Errorf("image is %dx%d, template is %dx%d", cfg.Width, cfg.Height, w, h)
	}
	switch format {
	case 16, 18:
		if header+8 > len(template) || !bytes.Equal(template[header:header+8], []byte("\x89PNG\r\n\x1a\n")) {
			return nil, fmt.Errorf("template has no embedded PNG")
		}
		return append(append([]byte{}, template[:header]...), png...), nil
	case 28:
		im, _, err := image.Decode(bytes.NewReader(png))
		if err != nil {
			return nil, err
		}
		if len(template) != header+w*h*4 {
			return nil, fmt.Errorf("unexpected raw texture size")
		}
		out := append([]byte{}, template[:header]...)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, b, a := im.At(x+im.Bounds().Min.X, y+im.Bounds().Min.Y).RGBA()
				out = append(out, byte(b>>8), byte(g>>8), byte(r>>8), byte(a>>8))
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported texture format %d", format)
	}
}

func writeVPK(files map[string][]byte) ([]byte, error) {
	return encodeVPK(files, func() {})
}

func encodeVPK(files map[string][]byte, advance func()) ([]byte, error) {
	type entry struct {
		stem string
		data []byte
	}
	by := map[string]map[string][]entry{}
	for name, data := range files {
		dir, leaf := filepath.ToSlash(filepath.Dir(name)), filepath.Base(name)
		dot := strings.LastIndexByte(leaf, '.')
		if dot <= 0 {
			return nil, fmt.Errorf("VPK path has no extension: %s", name)
		}
		ext, stem := leaf[dot+1:], leaf[:dot]
		if by[ext] == nil {
			by[ext] = map[string][]entry{}
		}
		by[ext][dir] = append(by[ext][dir], entry{stem, data})
	}
	var tree, blob bytes.Buffer
	exts := sortedKeys(by)
	for _, ext := range exts {
		writeCString(&tree, ext)
		dirs := sortedKeys(by[ext])
		for _, dir := range dirs {
			writeCString(&tree, dir)
			es := by[ext][dir]
			sort.Slice(es, func(i, j int) bool { return es[i].stem < es[j].stem })
			for _, e := range es {
				writeCString(&tree, e.stem)
				binary.Write(&tree, binary.LittleEndian, crc32.ChecksumIEEE(e.data))
				binary.Write(&tree, binary.LittleEndian, uint16(0))
				binary.Write(&tree, binary.LittleEndian, uint16(0x7fff))
				binary.Write(&tree, binary.LittleEndian, uint32(blob.Len()))
				binary.Write(&tree, binary.LittleEndian, uint32(len(e.data)))
				binary.Write(&tree, binary.LittleEndian, uint16(0xffff))
				blob.Write(e.data)
				advance()
			}
			tree.WriteByte(0)
		}
		tree.WriteByte(0)
	}
	tree.WriteByte(0)
	header := make([]byte, 28)
	binary.LittleEndian.PutUint32(header[0:4], 0x55aa1234)
	binary.LittleEndian.PutUint32(header[4:8], 2)
	binary.LittleEndian.PutUint32(header[8:12], uint32(tree.Len()))
	binary.LittleEndian.PutUint32(header[12:16], uint32(blob.Len()))
	binary.LittleEndian.PutUint32(header[20:24], 48)
	treeMD5 := md5.Sum(tree.Bytes())
	archiveMD5 := md5.Sum(nil)
	base := bytes.Join([][]byte{header, tree.Bytes(), blob.Bytes(), treeMD5[:], archiveMD5[:]}, nil)
	whole := md5.Sum(base)
	return append(base, whole[:]...), nil
}

func verifyVPK(data []byte, files map[string][]byte) error {
	entries, dataStart, err := readVPKEntries(data)
	if err != nil {
		return err
	}
	if len(entries) != len(files) {
		return fmt.Errorf("VPK has %d entries, expected %d", len(entries), len(files))
	}
	for name, e := range entries {
		want, ok := files[name]
		if !ok || e.archive != 0x7fff || len(e.preload) != 0 || dataStart+e.offset+e.size > len(data) ||
			!bytes.Equal(data[dataStart+e.offset:dataStart+e.offset+e.size], want) {
			return fmt.Errorf("VPK verification failed for %s", name)
		}
	}
	return nil
}

type vpkEntry struct {
	archive, offset, size int
	crc                   uint32
	preload               []byte
}

func readVPKEntries(data []byte) (map[string]vpkEntry, int, error) {
	if len(data) < 28 || binary.LittleEndian.Uint32(data[:4]) != 0x55aa1234 ||
		binary.LittleEndian.Uint32(data[4:8]) != 2 {
		return nil, 0, fmt.Errorf("invalid VPK header")
	}
	treeLen := int(binary.LittleEndian.Uint32(data[8:12]))
	p, end := 28, 28+treeLen
	if treeLen < 0 || end < p || end > len(data) {
		return nil, 0, fmt.Errorf("truncated VPK tree")
	}
	readString := func() (string, error) {
		i := bytes.IndexByte(data[p:end], 0)
		if i < 0 {
			return "", fmt.Errorf("unterminated VPK tree string")
		}
		s := string(data[p : p+i])
		p += i + 1
		return s, nil
	}
	out := map[string]vpkEntry{}
	for {
		ext, err := readString()
		if err != nil || ext == "" {
			return out, end, err
		}
		for {
			dir, err := readString()
			if err != nil {
				return nil, 0, err
			}
			if dir == "" {
				break
			}
			for {
				stem, err := readString()
				if err != nil {
					return nil, 0, err
				}
				if stem == "" {
					break
				}
				if p+18 > end {
					return nil, 0, fmt.Errorf("truncated VPK entry")
				}
				pre := int(binary.LittleEndian.Uint16(data[p+4 : p+6]))
				if binary.LittleEndian.Uint16(data[p+16:p+18]) != 0xffff || pre > end-p-18 {
					return nil, 0, fmt.Errorf("invalid VPK entry for %s/%s.%s", dir, stem, ext)
				}
				crc := binary.LittleEndian.Uint32(data[p : p+4])
				arc := int(binary.LittleEndian.Uint16(data[p+6 : p+8]))
				off := int(binary.LittleEndian.Uint32(data[p+8 : p+12]))
				size := int(binary.LittleEndian.Uint32(data[p+12 : p+16]))
				name := dir + "/" + stem + "." + ext
				if _, exists := out[name]; exists {
					return nil, 0, fmt.Errorf("duplicate VPK entry %s", name)
				}
				out[name] = vpkEntry{archive: arc, offset: off, size: size, crc: crc, preload: data[p+18 : p+18+pre]}
				p += 18 + pre
			}
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func writeCString(b *bytes.Buffer, s string) {
	b.WriteString(s)
	b.WriteByte(0)
}

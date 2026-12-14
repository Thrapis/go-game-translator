// Command unrealloc inspects Unreal Engine IoStore archives for localization work.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
)

const tocMagic = "-==--==--==--==-"

var le = binary.LittleEndian

type tocIndex struct {
	ranges, blocks, methods, directory []byte
	metadata                           []byte
	blockSize                          uint64
}

func readTOC(data []byte) (tocIndex, error) {
	if len(data) < 144 || string(data[:16]) != tocMagic || data[16] != 8 {
		return tocIndex{}, fmt.Errorf("expected an IoStore v8 header")
	}
	field := func(offset int) uint64 { return uint64(le.Uint32(data[offset:])) }
	header, chunks, blockCount := field(20), field(24), field(28)
	methodCount, methodLength := field(36), field(40)
	blockSize, directorySize := field(44), field(48)
	if header < 144 || field(32) != 12 || methodLength != 32 || blockSize == 0 || data[80]&6 != 0 {
		return tocIndex{}, fmt.Errorf("unsupported IoStore layout (encrypted or signed indexes are unsupported)")
	}
	rangeStart := header + chunks*12
	rangeEnd := rangeStart + chunks*10
	blockStart := rangeEnd + (field(84)+field(96))*4
	methodStart := blockStart + blockCount*12
	directoryStart := methodStart + methodCount*methodLength
	end := directoryStart + directorySize
	if end+chunks*24 > uint64(len(data)) {
		return tocIndex{}, io.ErrUnexpectedEOF
	}
	return tocIndex{
		ranges: data[rangeStart:rangeEnd], blocks: data[blockStart:methodStart],
		methods: data[methodStart:directoryStart], directory: data[directoryStart:end],
		metadata:  data[end : end+chunks*24],
		blockSize: blockSize,
	}, nil
}

type compressedBlock struct {
	offset  uint64
	size    uint32
	rawSize uint32
	method  string
}

func (toc tocIndex) block(index uint64) compressedBlock {
	block := toc.blocks[index*12:][:12]
	method := "none"
	if id := int(block[11]); id > 0 {
		method = fmt.Sprintf("unknown(%d)", id)
		if id <= len(toc.methods)/32 {
			method = string(bytes.TrimRight(toc.methods[(id-1)*32:id*32], "\x00"))
		}
	}
	return compressedBlock{
		offset:  uint64(le.Uint32(block)) | uint64(block[4])<<32,
		size:    uint32(block[5]) | uint32(block[6])<<8 | uint32(block[7])<<16,
		rawSize: uint32(block[8]) | uint32(block[9])<<8 | uint32(block[10])<<16,
		method:  method,
	}
}

func bigEndian40(data []byte) uint64 {
	return uint64(data[0])<<32 | uint64(binary.BigEndian.Uint32(data[1:]))
}

func (toc tocIndex) assetSize(index uint32) uint64 {
	return bigEndian40(toc.ranges[uint64(index)*10+5:])
}

func readString(r *bytes.Reader) (string, error) {
	var length int32
	if err := binary.Read(r, le, &length); err != nil {
		return "", err
	}
	if length < 0 {
		count := -int64(length)
		if count*2 > int64(r.Len()) {
			return "", io.ErrUnexpectedEOF
		}
		units := make([]uint16, count)
		if err := binary.Read(r, le, units); err != nil {
			return "", err
		}
		return strings.TrimRight(string(utf16.Decode(units)), "\x00"), nil
	}
	if int64(length) > int64(r.Len()) {
		return "", io.ErrUnexpectedEOF
	}
	data := make([]byte, length)
	_, err := io.ReadFull(r, data)
	return strings.TrimRight(string(data), "\x00"), err
}

func readCount(r *bytes.Reader, entrySize int) (uint32, error) {
	var count uint32
	if err := binary.Read(r, le, &count); err != nil {
		return 0, err
	}
	if uint64(count)*uint64(entrySize) > uint64(r.Len()) {
		return 0, io.ErrUnexpectedEOF
	}
	return count, nil
}

func (toc tocIndex) visitFiles(visit func(name string, chunk uint32) error) error {
	return toc.visitPaths(func(fullPath string, chunk uint32) error {
		return visit(path.Base(fullPath), chunk)
	})
}

func (toc tocIndex) visitPaths(visit func(path string, chunk uint32) error) error {
	r := bytes.NewReader(toc.directory)
	if _, err := readString(r); err != nil {
		return err
	}
	dirCount, err := readCount(r, 16)
	if err != nil {
		return err
	}
	type directoryEntry struct{ Name, Child, Sibling, File uint32 }
	dirs := make([]directoryEntry, dirCount)
	if err := binary.Read(r, le, dirs); err != nil {
		return err
	}
	fileCount, err := readCount(r, 12)
	if err != nil {
		return err
	}
	type fileEntry struct{ Name, Next, Chunk uint32 }
	files := make([]fileEntry, fileCount)
	if err := binary.Read(r, le, files); err != nil {
		return err
	}
	nameCount, err := readCount(r, 4)
	if err != nil {
		return err
	}
	names := make([]string, nameCount)
	for i := range names {
		names[i], err = readString(r)
		if err != nil {
			return err
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	const none = ^uint32(0)
	seenDirs := make([]bool, len(dirs))
	seenFiles := make([]bool, len(files))
	var walk func(uint32, string) error
	walk = func(i uint32, parent string) error {
		for i != none {
			if i >= dirCount || seenDirs[i] {
				return fmt.Errorf("invalid IoStore directory link")
			}
			seenDirs[i] = true
			dir := dirs[i]
			name := parent
			if dir.Name != none {
				if dir.Name >= nameCount {
					return fmt.Errorf("invalid IoStore directory name")
				}
				name = path.Join(parent, names[dir.Name])
			}
			for j := dir.File; j != none; j = files[j].Next {
				if j >= fileCount || seenFiles[j] {
					return fmt.Errorf("invalid IoStore file link")
				}
				seenFiles[j] = true
				file := files[j]
				if file.Name >= nameCount || uint64(file.Chunk) >= uint64(len(toc.ranges)/10) {
					return fmt.Errorf("invalid IoStore file entry")
				}
				if err := visit(path.Join(name, names[file.Name]), file.Chunk); err != nil {
					return err
				}
			}
			if err := walk(dir.Child, name); err != nil {
				return err
			}
			i = dir.Sibling
		}
		return nil
	}
	return walk(0, "")
}

func (toc tocIndex) inspect(w io.Writer, prefix string) error {
	return toc.visitFiles(func(name string, chunk uint32) error {
		if !strings.HasPrefix(name, prefix) {
			return nil
		}
		offset, size, err := toc.chunkRange(chunk)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if size == 0 {
			_, err := fmt.Fprintf(w, "%s\t0\t\n", name)
			return err
		}
		var methods []string
		for i := offset / toc.blockSize; i <= (offset+size-1)/toc.blockSize; i++ {
			method := toc.block(i).method
			if !slices.Contains(methods, method) {
				methods = append(methods, method)
			}
		}
		slices.Sort(methods)
		_, err = fmt.Fprintf(w, "%s\t%d\t%s\n", name, size, strings.Join(methods, ", "))
		return err
	})
}

func main() {
	if len(os.Args) == 7 && (os.Args[1] == "patch-bulk" || os.Args[1] == "patch-inline") && os.Args[4] != "" {
		if err := buildAssetPatch(os.Args[2], os.Args[3], os.Args[5], os.Args[6], mountPak(), os.Args[4], os.Args[1] == "patch-bulk"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 5 && os.Args[1] == "extract-pak-file" {
		if err := extractPak(os.Args[2], os.Args[4], os.Args[3]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if (len(os.Args) == 6 || len(os.Args) == 8) && os.Args[1] == "patch" {
		pak := mountPak()
		if len(os.Args) == 8 {
			data, err := os.ReadFile(os.Args[7])
			if err != nil || !filepath.IsLocal(os.Args[6]) || !strings.Contains(os.Args[6], "/") {
				fmt.Fprintf(os.Stderr, "invalid Pak entry or input file: %q, %v\n", os.Args[6], err)
				os.Exit(1)
			}
			pak = patchPak(os.Args[6], data)
		}
		if err := buildPatch(os.Args[2], os.Args[3], os.Args[4], os.Args[5], pak); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "extract-fonts" {
		if err := extractPakFonts(os.Args[2], os.Args[3]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 6 && os.Args[1] == "replace" {
		if err := replaceContainer(os.Args[2], os.Args[3], os.Args[4], os.Args[5]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 6 && (os.Args[1] == "extract-prefix" || os.Args[1] == "extract-dir") && os.Args[4] != "" {
		if err := extractMatching(os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Args[1] == "extract-dir"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 5 && os.Args[1] == "extract" {
		if err := extractFile(os.Args[2], os.Args[3], os.Args[4], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	flags := flag.NewFlagSet("inspect", flag.ExitOnError)
	prefix := flags.String("prefix", "", "list only files whose names start with this prefix")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: unrealloc inspect [-prefix <filename-prefix>] <archive.utoc>")
		fmt.Fprintln(os.Stderr, "       unrealloc extract <archive.utoc> <archive.ucas> <filename>")
		fmt.Fprintln(os.Stderr, "       unrealloc extract-prefix <archive.utoc> <archive.ucas> <prefix> <new-directory>")
		fmt.Fprintln(os.Stderr, "       unrealloc extract-dir <archive.utoc> <archive.ucas> <archive-dir-suffix> <new-directory>")
		fmt.Fprintln(os.Stderr, "       unrealloc replace <archive.utoc> <archive.ucas> <edited-assets> <new-directory>")
		fmt.Fprintln(os.Stderr, "       unrealloc patch <archive.utoc> <archive.ucas> <edited-assets> <output-stem_P>")
		fmt.Fprintln(os.Stderr, "       unrealloc patch-bulk <archive.utoc> <archive.ucas> <archive-dir-suffix> <edited-pairs> <output-stem_P>")
		fmt.Fprintln(os.Stderr, "       unrealloc patch-inline <archive.utoc> <archive.ucas> <archive-dir-suffix> <edited-assets> <output-stem_P>")
		fmt.Fprintln(os.Stderr, "       unrealloc extract-fonts <archive.pak> <new-directory>")
		flags.PrintDefaults()
	}
	if len(os.Args) < 2 || os.Args[1] != "inspect" {
		flags.Usage()
		os.Exit(2)
	}
	_ = flags.Parse(os.Args[2:])
	if flags.NArg() != 1 {
		flags.Usage()
		os.Exit(2)
	}
	if err := inspectFile(flags.Arg(0), *prefix); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func inspectFile(path, prefix string) error {
	toc, err := openTOC(path)
	if err != nil {
		return err
	}
	return toc.inspect(os.Stdout, prefix)
}

func openTOC(path string) (tocIndex, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return tocIndex{}, err
	}
	return readTOC(data)
}

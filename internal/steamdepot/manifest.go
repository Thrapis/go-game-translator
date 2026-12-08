package steamdepot

import (
	"bytes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	manifestPayload   = 0x71F617D0
	manifestMetadata  = 0x1F4812BE
	manifestSignature = 0x1B81B817
	manifestEnd       = 0x32C415AB

	depotDirectory = 0x40
	depotSymlink   = 0x200
)

// File describes a regular depot file. Paths are relative and slash-separated.
type File struct {
	Path string
	Size uint64
}

type depotFile struct {
	File
	hash   [sha1.Size]byte
	chunks []depotChunk
}

type depotChunk struct {
	hash       [sha1.Size]byte
	offset     uint64
	size       uint64
	packedSize uint64
}

func parseManifest(data []byte, ref ManifestRef, block cipher.Block) (map[string]depotFile, error) {
	sections := make(map[uint32][]byte, 3)
	for {
		if len(data) < 4 {
			return nil, errors.New("missing manifest end marker")
		}
		magic := binary.LittleEndian.Uint32(data)
		data = data[4:]
		if magic == manifestEnd {
			if len(data) != 0 || len(sections) != 3 {
				return nil, errors.New("invalid manifest framing")
			}
			break
		}
		if magic != manifestPayload && magic != manifestMetadata && magic != manifestSignature {
			return nil, fmt.Errorf("unknown manifest section 0x%x", magic)
		}
		if _, exists := sections[magic]; exists || len(data) < 4 {
			return nil, errors.New("invalid manifest section")
		}
		size := uint64(binary.LittleEndian.Uint32(data))
		data = data[4:]
		if size > uint64(len(data)) {
			return nil, errors.New("truncated manifest section")
		}
		sections[magic], data = data[:size], data[size:]
	}

	var depotID, manifestID, encrypted uint64
	err := walkFields(sections[manifestMetadata], func(tag, n uint64, _ []byte) error {
		switch tag {
		case 1 << 3: // depot_id
			depotID = n
		case 2 << 3: // gid_manifest
			manifestID = n
		case 4 << 3: // filenames_encrypted
			encrypted = n
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if depotID != uint64(ref.DepotID) || manifestID != ref.ManifestID {
		return nil, fmt.Errorf("expected depot %d manifest %d, got depot %d manifest %d",
			ref.DepotID, ref.ManifestID, depotID, manifestID)
	}

	files := make(map[string]depotFile)
	err = walkFields(sections[manifestPayload], func(tag, _ uint64, data []byte) error {
		if tag != 1<<3|2 { // mappings
			return nil
		}
		file, err := parseMapping(data, block, encrypted != 0)
		if err != nil || file.Path == "" {
			return err
		}
		if _, exists := files[file.Path]; exists {
			return fmt.Errorf("duplicate file path %q", file.Path)
		}
		files[file.Path] = file
		return nil
	})
	return files, err
}

func parseMapping(data []byte, block cipher.Block, encrypted bool) (depotFile, error) {
	var file depotFile
	var name, hash []byte
	var flags uint64
	var link bool
	err := walkFields(data, func(tag, n uint64, data []byte) error {
		switch tag {
		case 1<<3 | 2: // filename
			name = data
		case 2 << 3: // size
			file.Size = n
		case 3 << 3: // flags
			flags = n
		case 5<<3 | 2: // sha_content
			hash = data
		case 6<<3 | 2: // chunks
			chunk, err := parseChunk(data)
			if err != nil {
				return err
			}
			file.chunks = append(file.chunks, chunk)
		case 7<<3 | 2: // linktarget
			link = len(data) != 0
		}
		return nil
	})
	if err != nil || link || flags&(depotDirectory|depotSymlink) != 0 {
		return depotFile{}, err
	}

	if encrypted {
		decoded, err := base64.StdEncoding.DecodeString(string(name))
		if err != nil {
			return depotFile{}, fmt.Errorf("invalid encrypted filename: %w", err)
		}
		name, err = decrypt(block, decoded)
		if err != nil {
			return depotFile{}, fmt.Errorf("decrypt filename: %w", err)
		}
		name = bytes.TrimSuffix(name, []byte{0})
	}
	file.Path = strings.ReplaceAll(string(name), `\`, "/")
	if file.Path == "" || len(hash) != sha1.Size {
		return depotFile{}, errors.New("file mapping missing filename or content hash")
	}
	copy(file.hash[:], hash)
	return file, nil
}

func parseChunk(data []byte) (depotChunk, error) {
	var chunk depotChunk
	var hash []byte
	err := walkFields(data, func(tag, n uint64, data []byte) error {
		switch tag {
		case 1<<3 | 2: // sha
			hash = data
		case 3 << 3: // offset
			chunk.offset = n
		case 4 << 3: // cb_original
			chunk.size = n
		case 5 << 3: // cb_compressed
			chunk.packedSize = n
		}
		return nil
	})
	if err != nil {
		return depotChunk{}, err
	}
	if len(hash) != sha1.Size {
		return depotChunk{}, errors.New("chunk is missing its SHA-1")
	}
	copy(chunk.hash[:], hash)
	return chunk, nil
}

// walkFields reads the protobuf wire types used by Steam's content protocol.
func walkFields(data []byte, visit func(tag, value uint64, body []byte) error) error {
	for len(data) > 0 {
		tag, read := binary.Uvarint(data)
		if read <= 0 || tag>>3 == 0 || tag>>3 >= 1<<29 {
			return errors.New("invalid manifest protobuf tag")
		}
		data = data[read:]
		var value uint64
		var body []byte
		switch tag & 7 {
		case 0, 2: // varint or length-delimited
			value, read = binary.Uvarint(data)
			if read <= 0 {
				return errors.New("invalid manifest protobuf varint")
			}
			if tag&7 == 2 {
				if value > uint64(len(data)-read) {
					return errors.New("truncated manifest protobuf field")
				}
				read += int(value)
				body = data[read-int(value) : read]
			}
		case 1: // fixed64
			read = 8
			if len(data) >= read {
				value = binary.LittleEndian.Uint64(data)
			}
		case 5: // fixed32
			read = 4
			if len(data) >= read {
				value = uint64(binary.LittleEndian.Uint32(data))
			}
		default:
			return fmt.Errorf("unsupported manifest protobuf wire type %d", tag&7)
		}
		if read > len(data) {
			return errors.New("truncated manifest protobuf field")
		}
		if err := visit(tag, value, body); err != nil {
			return err
		}
		data = data[read:]
	}
	return nil
}

func localPath(path string) (string, error) {
	path = strings.ReplaceAll(path, `\`, "/")
	local := filepath.FromSlash(path)
	if path == "." || !fs.ValidPath(path) || strings.ContainsAny(path, ":\x00") || !filepath.IsLocal(local) {
		return "", fmt.Errorf("invalid depot file path %q", path)
	}
	if runtime.GOOS == "windows" {
		for _, part := range strings.Split(path, "/") {
			// Win32 may strip trailing spaces or dots from path components.
			if strings.TrimRight(part, " .") != part {
				return "", fmt.Errorf("invalid depot file path %q", path)
			}
		}
	}
	return path, nil
}

// Package steamdepot downloads selected files from a Steam content depot using
// manifest access information supplied by the caller.
package steamdepot

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz/lzma"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

const (
	maxManifestSize = 128 << 20
	maxChunkSize    = 16 << 20
)

// ManifestRef identifies a specific version of a depot on the Steam CDN.
type ManifestRef struct {
	DepotID     uint32
	ManifestID  uint64
	RequestCode uint64
}

// Depot holds the manifest metadata and CDN connection for one depot version.
type Depot struct {
	client     *http.Client
	server     string
	id         uint32
	manifestID uint64
	block      cipher.Block
	files      map[string]depotFile
}

// Open fetches a v5 manifest from an HTTPS Steam CDN origin. The caller
// supplies the resolved depot key and, where required, a manifest request code.
func Open(ctx context.Context, client *http.Client, server string, ref ManifestRef, depotKey []byte) (*Depot, error) {
	origin, err := url.Parse(server)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil ||
		(origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.Fragment != "" {
		return nil, errors.New("Steam CDN server must be an HTTPS origin")
	}
	if ref.DepotID == 0 || ref.ManifestID == 0 {
		return nil, errors.New("depot ID and manifest ID are required")
	}
	if len(depotKey) != 32 {
		return nil, errors.New("Steam depot key must be 32 bytes")
	}
	block, err := aes.NewCipher(depotKey)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = http.DefaultClient
	}
	httpClient := *client
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	depot := &Depot{
		client:     &httpClient,
		server:     "https://" + origin.Host,
		id:         ref.DepotID,
		manifestID: ref.ManifestID,
		block:      block,
	}
	path := fmt.Sprintf("/depot/%d/manifest/%d/5", ref.DepotID, ref.ManifestID)
	if ref.RequestCode != 0 {
		path += "/" + strconv.FormatUint(ref.RequestCode, 10)
	}
	raw, err := depot.get(ctx, path, maxManifestSize)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}
	data, err := unzip(raw, maxManifestSize)
	if err != nil {
		return nil, fmt.Errorf("unzip manifest: %w", err)
	}
	depot.files, err = parseManifest(data, ref, block)
	if err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	return depot, nil
}

// ManifestID is the resolved version of this depot.
func (d *Depot) ManifestID() uint64 { return d.manifestID }

// Files lists regular files in path order without downloading any chunks.
func (d *Depot) Files() []File {
	files := make([]File, 0, len(d.files))
	for _, file := range d.files {
		files = append(files, file.File)
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return files
}

// FileFingerprint returns the lowercase hexadecimal SHA-1 recorded for path
// in the loaded manifest. It uses the same path rules as OpenFile and makes
// no network requests.
func (d *Depot) FileFingerprint(path string) (string, error) {
	info, err := d.FileInfo(path)
	return info.Fingerprint, err
}

// FileInfo holds the normalized manifest path, uncompressed size in bytes and
// lowercase SHA-1 fingerprint. Getting it does not fetch file content.
type FileInfo struct {
	File
	Fingerprint string
}

// FileInfo looks up file metadata using the same path rules as OpenFile.
func (d *Depot) FileInfo(path string) (FileInfo, error) {
	path, err := localPath(path)
	if err != nil {
		return FileInfo{}, err
	}
	file, err := d.manifestFile(path)
	if err != nil {
		return FileInfo{}, err
	}
	return FileInfo{File: file.File, Fingerprint: hex.EncodeToString(file.hash[:])}, nil
}

// Download downloads exactly the requested files into a new directory under
// parent. The caller owns the returned directory. On error, any staging
// directory created by this call is removed.
func (d *Depot) Download(ctx context.Context, parent string, paths []string) (string, error) {
	return download(ctx, parent, []Selection{{Depot: d, Paths: paths}}, false)
}

// Selection identifies the files to acquire from an already opened manifest.
type Selection struct {
	Depot *Depot
	Paths []string
}

// DownloadSelected stages files from one or more depots in one new directory.
// Progress counts bytes after whole-file verification, including across depots.
// The caller owns the returned directory; on failure no directory is retained.
func DownloadSelected(ctx context.Context, parent string, selections []Selection) (string, error) {
	return download(ctx, parent, selections, true)
}

func download(ctx context.Context, parent string, selections []Selection, countBytes bool) (dir string, err error) {
	type selectedFile struct {
		depot *Depot
		file  depotFile
	}
	var selected []selectedFile
	seen := make(map[string]selectedFile)
	var total int64
	for _, selection := range selections {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if selection.Depot == nil {
			return "", errors.New("download requires an open depot")
		}
		for _, path := range selection.Paths {
			path, err := localPath(path)
			if err != nil {
				return "", err
			}
			key := path
			if countBytes {
				key = strings.ToLower(path)
			}
			if previous, ok := seen[key]; ok {
				if previous.depot != selection.Depot || previous.file.Path != path {
					return "", fmt.Errorf("conflicting depot file path %q", path)
				}
				continue
			}
			file, err := selection.Depot.fileWithLayout(path)
			if err != nil {
				return "", err
			}
			item := selectedFile{selection.Depot, file}
			seen[key] = item
			selected = append(selected, item)
			if countBytes {
				if file.Size > uint64(math.MaxInt64-total) {
					return "", errors.New("Steam download size exceeds the supported range")
				}
				total += int64(file.Size)
			}
		}
	}
	if len(selected) == 0 {
		return "", errors.New("at least one depot file path is required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(parent, "steamdepot-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			if cleanupErr := os.RemoveAll(stage); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("clean up staging directory: %w", cleanupErr))
			}
		}
	}()
	unit := progress.Bytes
	if !countBytes {
		unit, total = progress.Files, int64(len(selected))
	}
	phase := progress.StartCount(ctx, progress.Download, "Steam", unit, total)
	for _, item := range selected {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := item.depot.writeFile(ctx, stage, item.file); err != nil {
			return "", fmt.Errorf("%s: %w", item.file.Path, err)
		}
		if countBytes {
			phase.Add(int64(item.file.Size))
		} else {
			phase.Advance()
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	phase.Finish()
	return stage, nil
}

func (d *Depot) manifestFile(path string) (depotFile, error) {
	file, exists := d.files[path]
	if !exists {
		return depotFile{}, fmt.Errorf("depot file %q not found", path)
	}
	return file, nil
}

func (d *Depot) fileWithLayout(path string) (depotFile, error) {
	file, err := d.manifestFile(path)
	if err != nil {
		return depotFile{}, err
	}
	file.chunks = slices.Clone(file.chunks)
	slices.SortFunc(file.chunks, func(a, b depotChunk) int {
		return cmp.Compare(a.offset, b.offset)
	})
	if err := validateLayout(file); err != nil {
		return depotFile{}, fmt.Errorf("%s: %w", file.Path, err)
	}
	return file, nil
}

func validateLayout(file depotFile) error {
	var offset uint64
	for _, chunk := range file.chunks {
		if chunk.offset != offset || chunk.size == 0 || chunk.size > file.Size-offset {
			return errors.New("invalid chunk layout")
		}
		if chunk.size > maxChunkSize || chunk.packedSize == 0 || chunk.packedSize > maxChunkSize {
			return errors.New("invalid chunk size")
		}
		offset += chunk.size
	}
	if offset != file.Size {
		return errors.New("chunks do not cover the expected file size")
	}
	return nil
}

func (d *Depot) writeFile(ctx context.Context, stage string, file depotFile) (err error) {
	path := filepath.Join(stage, filepath.FromSlash(file.Path))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	hash := sha1.New()
	writer := io.MultiWriter(out, hash)
	for _, chunk := range file.chunks {
		data, err := d.fetchChunk(ctx, chunk)
		if err != nil {
			return fmt.Errorf("chunk at offset %d: %w", chunk.offset, err)
		}
		if _, err := writer.Write(data); err != nil {
			return err
		}
	}
	if !bytes.Equal(hash.Sum(nil), file.hash[:]) {
		return errors.New("file SHA-1 mismatch")
	}
	return nil
}

func (d *Depot) fetchChunk(ctx context.Context, chunk depotChunk) ([]byte, error) {
	path := fmt.Sprintf("/depot/%d/chunk/%x", d.id, chunk.hash)
	raw, err := d.get(ctx, path, int64(chunk.packedSize))
	if err != nil {
		return nil, err
	}
	if uint64(len(raw)) != chunk.packedSize {
		return nil, errors.New("compressed size mismatch")
	}
	plain, err := decrypt(d.block, raw)
	if err != nil {
		return nil, err
	}
	data, err := decodeChunk(plain, int64(chunk.size))
	if err != nil {
		return nil, err
	}
	if uint64(len(data)) != chunk.size || sha1.Sum(data) != chunk.hash {
		return nil, errors.New("chunk size or SHA-1 mismatch")
	}
	return data, nil
}

func decodeChunk(data []byte, size int64) ([]byte, error) {
	switch {
	case bytes.HasPrefix(data, []byte("VZa")):
		return decodeVZip(data, size)
	case bytes.HasPrefix(data, []byte("VSZa")):
		return decodeVZstd(data, size)
	default:
		plain, err := unzip(data, size)
		if err != nil {
			return nil, fmt.Errorf("unzip chunk: %w", err)
		}
		return plain, nil
	}
}

func decodeVZstd(data []byte, size int64) ([]byte, error) {
	const (
		headerSize = 8
		footerSize = 15
	)
	if len(data) < headerSize+footerSize || !bytes.HasSuffix(data, []byte("zsv")) {
		return nil, errors.New("invalid Steam VZstd frame")
	}
	footer := data[len(data)-footerSize:]
	if int64(binary.LittleEndian.Uint32(footer[4:])) != size {
		return nil, errors.New("Steam VZstd size does not match manifest")
	}
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderMaxMemory(maxChunkSize), zstd.WithDecodeAllCapLimit(true))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	plain, err := decoder.DecodeAll(data[headerSize:len(data)-footerSize], make([]byte, 0, size))
	if err != nil {
		return nil, fmt.Errorf("decode Steam VZstd chunk: %w", err)
	}
	return plain, nil
}

func decodeVZip(data []byte, size int64) ([]byte, error) {
	const (
		headerSize     = 7
		propertiesSize = 5
		footerSize     = 10
	)
	if len(data) < headerSize+propertiesSize+footerSize || !bytes.HasSuffix(data, []byte("zv")) {
		return nil, errors.New("invalid Steam VZip frame")
	}
	footer := data[len(data)-footerSize:]
	if int64(binary.LittleEndian.Uint32(footer[4:])) != size {
		return nil, errors.New("Steam VZip size does not match manifest")
	}
	// A classic LZMA stream carries its size in the header. Steam VZip puts
	// that size in the footer and leaves just the five LZMA property bytes.
	header := make([]byte, 0, lzma.HeaderLen)
	header = append(header, data[headerSize:headerSize+propertiesSize]...)
	header = binary.LittleEndian.AppendUint64(header, uint64(size))
	body := data[headerSize+propertiesSize : len(data)-footerSize]
	stream := io.MultiReader(bytes.NewReader(header), bytes.NewReader(body))
	reader, err := (lzma.ReaderConfig{DictCap: maxChunkSize}).NewReader(stream)
	if err != nil {
		return nil, fmt.Errorf("open Steam VZip chunk: %w", err)
	}
	plain, err := readLimited(reader, size)
	if err != nil {
		return nil, fmt.Errorf("decode Steam VZip chunk: %w", err)
	}
	return plain, nil
}

func (d *Depot) get(ctx context.Context, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.server+path, nil)
	if err != nil {
		return nil, err
	}
	response, err := d.client.Do(req)
	if err != nil {
		// http.Client includes the URL, which may contain a request code.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, urlErr.Err
		}
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return nil, &AccessDeniedError{DepotID: d.id, HTTPStatus: response.StatusCode}
		}
		return nil, fmt.Errorf("Steam CDN returned HTTP %d", response.StatusCode)
	}
	return readLimited(response.Body, limit)
}

func unzip(data []byte, limit int64) ([]byte, error) {
	zipper, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(zipper.File) != 1 || !zipper.File[0].Mode().IsRegular() {
		return nil, errors.New("expected a single regular ZIP entry")
	}
	reader, err := zipper.File[0].Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return readLimited(reader, limit)
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("response exceeds expected size limit")
	}
	return data, nil
}

func decrypt(block cipher.Block, data []byte) ([]byte, error) {
	if len(data) < 2*aes.BlockSize || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("invalid encrypted depot data size")
	}
	// Steam prefixes the CBC payload with an AES-encrypted IV.
	var iv [aes.BlockSize]byte
	block.Decrypt(iv[:], data[:aes.BlockSize])
	plain := make([]byte, len(data)-aes.BlockSize)
	cipher.NewCBCDecrypter(block, iv[:]).CryptBlocks(plain, data[aes.BlockSize:])
	padding := int(plain[len(plain)-1])
	if padding == 0 || padding > aes.BlockSize {
		return nil, errors.New("invalid encrypted depot padding")
	}
	for _, value := range plain[len(plain)-padding:] {
		if int(value) != padding {
			return nil, errors.New("invalid encrypted depot padding")
		}
	}
	return plain[:len(plain)-padding], nil
}

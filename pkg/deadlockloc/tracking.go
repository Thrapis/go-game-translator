package deadlockloc

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/Thrapis/go-game-translator/internal/steamdepot"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

const (
	trackingAPI = "https://api.github.com/repos/SteamTracking/GameTracking-Deadlock"
	trackingRaw = "https://raw.githubusercontent.com/SteamTracking/GameTracking-Deadlock/"
)

type trackingBlob struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Mode string `json:"mode"`
	SHA  string `json:"sha"`
	Size uint64 `json:"size"`
}

type trackingSnapshot struct {
	client *http.Client
	commit string
	files  []steamdepot.File
	blobs  map[string]trackingBlob
}

func openTrackingSnapshot(ctx context.Context, client *http.Client) (*trackingSnapshot, error) {
	var ref struct {
		Object struct{ SHA string } `json:"object"`
	}
	if err := trackingJSON(ctx, client, "/git/ref/heads/master", &ref); err != nil {
		return nil, err
	}
	commit := ref.Object.SHA
	if !gitSHA(commit) {
		return nil, errors.New("SteamTracking returned an invalid commit ID")
	}
	// List only the localization subtree; the full game's tree is much larger.
	var resource []struct {
		Name string
		Type string
		SHA  string
	}
	if err := trackingJSON(ctx, client, "/contents/game/citadel/resource?ref="+commit, &resource); err != nil {
		return nil, err
	}
	var treeID string
	for _, entry := range resource {
		if entry.Name == "localization" && entry.Type == "dir" {
			treeID = entry.SHA
			break
		}
	}
	if !gitSHA(treeID) {
		return nil, errors.New("SteamTracking localization tree is missing")
	}
	var tree struct {
		Tree      []trackingBlob
		Truncated bool
	}
	if err := trackingJSON(ctx, client, "/git/trees/"+treeID+"?recursive=1", &tree); err != nil {
		return nil, err
	}
	if tree.Truncated {
		return nil, errors.New("SteamTracking returned an incomplete localization tree")
	}
	snapshot := &trackingSnapshot{client: client, commit: commit, blobs: make(map[string]trackingBlob)}
	for _, blob := range tree.Tree {
		if blob.Type != "blob" || blob.Mode != "100644" {
			continue
		}
		name := localizationPrefix + blob.Path
		snapshot.files = append(snapshot.files, steamdepot.File{Path: name, Size: blob.Size})
		snapshot.blobs[name] = blob
	}
	return snapshot, nil
}

func (s *trackingSnapshot) download(ctx context.Context, parent string, paths []string) (_ string, err error) {
	stage, err := os.MkdirTemp(parent, "deadlock-tracking-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(stage))
		}
	}()
	rawOrigin, err := url.Parse(trackingRaw)
	if err != nil {
		return "", err
	}
	phase := progress.Start(ctx, progress.Download, "SteamTracking", progress.Files, len(paths))
	for _, name := range paths {
		blob := s.blobs[name]
		if !gitSHA(blob.SHA) || blob.Size > 64<<20 {
			return "", fmt.Errorf("invalid SteamTracking file metadata for %s", name)
		}
		address := rawOrigin.JoinPath(s.commit, name)
		data, err := trackingGET(ctx, s.client, address.String(), int64(blob.Size))
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		hash := sha1.New()
		fmt.Fprintf(hash, "blob %d\x00", len(data))
		hash.Write(data)
		if uint64(len(data)) != blob.Size || hex.EncodeToString(hash.Sum(nil)) != blob.SHA {
			return "", fmt.Errorf("SteamTracking blob verification failed for %s", name)
		}
		dest := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return "", err
		}
		if err := os.WriteFile(dest, data, 0600); err != nil {
			return "", err
		}
		phase.Advance()
	}
	phase.Finish()
	return stage, nil
}

func gitSHA(value string) bool {
	if len(value) != 2*sha1.Size {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func trackingJSON(ctx context.Context, client *http.Client, path string, result any) error {
	data, err := trackingGET(ctx, client, trackingAPI+path, 8<<20)
	if err != nil {
		return fmt.Errorf("read SteamTracking snapshot metadata: %w", err)
	}
	return json.Unmarshal(data, result)
}

func trackingGET(ctx context.Context, client *http.Client, address string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SteamTracking returned HTTP %d for %s", res.StatusCode, req.URL.Path)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("SteamTracking response exceeded the expected size")
	}
	return data, nil
}

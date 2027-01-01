package steamdepot

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestResolveAnonymousManifest(t *testing.T) {
	testResolveManifest(t, steamAccount{}, 1)
}

func TestResolveAccountManifest(t *testing.T) {
	testResolveManifest(t, steamAccount{name: "fixture-account", refresh: []byte("fixture-token")}, 1)
}

func TestResolveManifestReportsDepotAccessDenied(t *testing.T) {
	testResolveManifest(t, steamAccount{}, 15)
}

func testResolveManifest(t *testing.T, account steamAccount, keyResult uint64) {
	t.Helper()
	server := httptest.NewServer(websocket.Handler(func(conn *websocket.Conn) {
		const steamID = 0x01A0000000001234
		const sessionID = 321
		requests := [][2]uint32{{5514, 751}}
		if account.name != "" {
			requests = append(requests, [2]uint32{8905, 8906})
		}
		requests = append(requests, [2]uint32{8903, 8904}, [2]uint32{5438, 5439}, [2]uint32{151, 147})
		for i, messages := range requests {
			var data []byte
			if err := websocket.Message.Receive(conn, &data); err != nil {
				t.Error(err)
				return
			}
			if len(data) < 8 || binary.LittleEndian.Uint32(data) != messages[0]|1<<31 {
				t.Errorf("unexpected request %d", i)
				return
			}
			headerSize := binary.LittleEndian.Uint32(data[4:])
			if headerSize > uint32(len(data)-8) {
				t.Errorf("bad request header size: %d", headerSize)
				return
			}
			reqHeader := data[8 : 8+headerSize]
			reqBody := data[8+headerSize:]
			var job uint64
			err := walkFields(reqHeader, func(tag, n uint64, _ []byte) error {
				if tag == 10<<3|1 {
					job = n
				}
				return nil
			})
			if err != nil {
				t.Error(err)
				return
			}
			header := binary.LittleEndian.AppendUint64([]byte{9}, steamID)
			header = append(header, fixtureNumber(2, sessionID)...)
			header = append(header, fixtureNumber(13, 1)...)
			if i != 0 {
				if job == 0 {
					t.Error("request has no source job ID")
					return
				}
				header = binary.LittleEndian.AppendUint64(append(header, 11<<3|1), job)
			}
			var body []byte
			switch messages[0] {
			case 5514:
				if account.name != "" {
					var name, refresh []byte
					err := walkFields(reqBody, func(tag, _ uint64, b []byte) error {
						switch tag {
						case 50<<3 | 2:
							name = b
						case 108<<3 | 2:
							refresh = b
						}
						return nil
					})
					if err != nil || string(name) != account.name || !bytes.Equal(refresh, account.refresh) {
						t.Error("logon did not use the approved account")
					}
				}
				body = append(fixtureNumber(1, 1), fixtureNumber(7, 42)...)
			case 8905:
				body = fixtureBytes(3, append(fixtureNumber(1, 9), fixtureNumber(2, 55)...))
			case 8903:
				appRequest := fixtureNumber(1, 9)
				if account.name != "" {
					appRequest = append(appRequest, fixtureNumber(2, 55)...)
				}
				want := append(fixtureBytes(2, appRequest), fixtureNumber(7, 1)...)
				if !bytes.Equal(reqBody, want) {
					t.Error("product info request did not use the expected app access")
				}
				appinfo := "\"appinfo\" { \"depots\" { \"10\" { \"manifests\" { \"public\" { \"gid\" \"20\" } } } } }\x00"
				app := append(fixtureNumber(1, 9), fixtureBytes(5, []byte(appinfo))...)
				body = fixtureBytes(1, app)
			case 5438:
				body = append(fixtureNumber(1, keyResult), fixtureNumber(2, 10)...)
				if keyResult == 1 {
					body = append(body, fixtureBytes(3, fixtureKey)...)
				}
			case 151:
				want := append(fixtureNumber(1, 9), fixtureNumber(2, 10)...)
				want = append(want, fixtureNumber(3, 20)...)
				want = append(want, fixtureBytes(4, []byte("public"))...)
				if !bytes.Equal(reqBody, want) {
					t.Error("manifest request did not use resolved public manifest")
				}
				body = fixtureNumber(1, 30)
			}
			packet := binary.LittleEndian.AppendUint32(nil, messages[1]|1<<31)
			packet = binary.LittleEndian.AppendUint32(packet, uint32(len(header)))
			packet = append(append(packet, header...), body...)
			if messages[0] == 8903 {
				message := append(binary.LittleEndian.AppendUint32(nil, uint32(len(packet))), packet...)
				var zipped bytes.Buffer
				writer := gzip.NewWriter(&zipped)
				if _, err := writer.Write(message); err != nil {
					t.Error(err)
					return
				}
				if err := writer.Close(); err != nil {
					t.Error(err)
					return
				}
				packet = binary.LittleEndian.AppendUint32(nil, 1|1<<31)
				packet = binary.LittleEndian.AppendUint32(packet, 0)
				packet = append(packet, fixtureNumber(1, uint64(len(message)))...)
				packet = append(packet, fixtureBytes(2, zipped.Bytes())...)
			}
			if err := websocket.Message.Send(conn, packet); err != nil {
				t.Error(err)
				return
			}
			if messages[0] == 5438 && keyResult != 1 {
				break
			}
		}
	}))
	defer server.Close()
	conn, err := websocket.Dial("ws"+strings.TrimPrefix(server.URL, "http"), "", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ref, key, cell, err := resolveDepot(ctx, server.Client(), conn, 9, ManifestRef{DepotID: 10}, account)
	if keyResult != 1 {
		var denied *AccessDeniedError
		if !errors.As(err, &denied) || denied.AppID != 9 || denied.DepotID != 10 || denied.Result != keyResult {
			t.Fatalf("want typed depot access denial, got %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if ref != (ManifestRef{DepotID: 10, ManifestID: 20, RequestCode: 30}) ||
		cell != 42 || !bytes.Equal(key, fixtureKey) {
		t.Fatal("did not resolve the expected manifest, key and cell")
	}
}

func TestManifestFromCompressedAppInfo(t *testing.T) {
	data := []byte(`"appinfo" { "depots" { "10" { "manifests" { "public" { "gid" "20" } } } } }`)
	hash := sha1.Sum(data)
	var zipped bytes.Buffer
	compressor := gzip.NewWriter(&zipped)
	if _, err := compressor.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := compressor.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != fmt.Sprintf("/appinfo/9/sha/%x.txt.gz", hash) {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(zipped.Bytes())
	}))
	defer server.Close()
	info := fixtureNumber(1, 9)
	info = append(info, fixtureBytes(4, hash[:])...)
	host := strings.TrimPrefix(server.URL, "https://")
	if id, err := publicManifestID(context.Background(), server.Client(), info, host, 9, 10); err != nil || id != 20 {
		t.Fatalf("publicManifestID = %d, %v; want 20", id, err)
	}
}

func TestSteamAnonymousLive(t *testing.T) {
	if os.Getenv("STEAMDEPOT_LIVE_TEST") != "1" {
		t.Skip("set STEAMDEPOT_LIVE_TEST=1 to test against Steam")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Half-Life Dedicated Server's Windows depot contains small text files.
	depot, err := OpenAnonymous(ctx, nil, 90, 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	var selected File
	for _, file := range depot.Files() {
		if file.Size > 0 && file.Size <= 1<<20 && (selected.Size == 0 || file.Size < selected.Size) {
			selected = file
		}
	}
	if selected.Path == "" {
		t.Fatal("Steam's test depot has no file between 1 byte and 1 MiB")
	}
	dir, err := depot.Download(ctx, t.TempDir(), []string{selected.Path})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(selected.Path)))
	if err != nil || uint64(info.Size()) != selected.Size {
		t.Fatalf("downloaded file does not match manifest size: %v", err)
	}
	t.Logf("downloaded %s (%d bytes)", selected.Path, selected.Size)
}

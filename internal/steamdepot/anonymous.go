package steamdepot

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Thrapis/go-game-translator/internal/valvekv"
	"golang.org/x/net/websocket"
)

const (
	connectionDirectory = "https://api.steampowered.com/ISteamDirectory/GetCMListForConnect/v1/?cellid=0&cmtype=websockets&format=json"
	contentDirectory    = "https://api.steampowered.com/IContentServerDirectoryService/GetServersForSteamPipe/v1/?cell_id=%d&max_servers=12"
	manifestCodeMethod  = "ContentServerDirectory.GetManifestRequestCode#1"
)

// OpenAnonymous opens a depot Steam allows anonymous clients to download.
// Supply the app that owns the depot. A zero manifest ID selects the current
// public manifest; a nonzero ID asks Steam for that specific version.
func OpenAnonymous(ctx context.Context, client *http.Client, appID, depotID uint32, manifestID uint64) (*Depot, error) {
	if appID == 0 || depotID == 0 {
		return nil, errors.New("app ID and depot ID are required")
	}
	if client == nil {
		client = http.DefaultClient
	}
	return openDepot(ctx, client, appID, depotID, manifestID, steamAccount{})
}

func openDepot(ctx context.Context, client *http.Client, appID, depotID uint32, manifestID uint64, account steamAccount) (*Depot, error) {
	sessionCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	conn, err := dialCM(sessionCtx, client)
	if err != nil {
		return nil, err
	}
	ref, key, cell, err := resolveDepot(sessionCtx, client, conn, appID, ManifestRef{DepotID: depotID, ManifestID: manifestID}, account)
	_ = conn.Close()
	if err != nil {
		return nil, err
	}
	origins, err := contentOrigins(ctx, client, cell)
	if err != nil {
		return nil, err
	}
	var failures []error
	for _, origin := range origins {
		attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
		depot, err := Open(attempt, client, origin, ref, key)
		cancel()
		if err == nil {
			return depot, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		failures = append(failures, fmt.Errorf("%s: %w", origin, err))
	}
	return nil, errors.Join(failures...)
}

func resolveDepot(ctx context.Context, client *http.Client, conn *websocket.Conn, appID uint32, ref ManifestRef, account steamAccount) (ManifestRef, []byte, uint32, error) {
	defer setCMDeadline(ctx, conn)()
	conn.MaxPayloadBytes = maxCMMessage
	cm := &steamCM{conn: conn, client: client}
	cell, err := cm.logon(ctx, account)
	if err != nil {
		return ManifestRef{}, nil, 0, fmt.Errorf("log on to Steam: %w", err)
	}
	if ref.ManifestID == 0 {
		var token uint64
		if account.name != "" {
			token, err = cm.appToken(ctx, appID)
			if err != nil {
				return ManifestRef{}, nil, 0, fmt.Errorf("request app info access: %w", err)
			}
		}
		ref.ManifestID, err = cm.publicManifest(ctx, appID, ref.DepotID, token)
		if err != nil {
			return ManifestRef{}, nil, 0, fmt.Errorf("resolve public manifest: %w", err)
		}
	}
	key, err := cm.depotKey(ctx, appID, ref.DepotID)
	if err != nil {
		return ManifestRef{}, nil, 0, fmt.Errorf("request depot key: %w", err)
	}
	ref.RequestCode, err = cm.manifestCode(ctx, appID, ref)
	if err != nil {
		return ManifestRef{}, nil, 0, fmt.Errorf("request access to manifest: %w", err)
	}
	return ref, key, cell, nil
}

func (cm *steamCM) depotKey(ctx context.Context, appID, depotID uint32) ([]byte, error) {
	body := appendNumber(nil, 1, uint64(depotID))
	body = appendNumber(body, 2, uint64(appID))
	if err := cm.send(msgDepotKeyRequest, body, ""); err != nil {
		return nil, err
	}
	reply, err := cm.receive(ctx, msgDepotKeyReply)
	if err != nil {
		return nil, err
	}
	var result, id uint64
	var key []byte
	err = walkFields(reply.body, func(tag, n uint64, data []byte) error {
		switch tag {
		case 1 << 3:
			result = n
		case 2 << 3:
			id = n
		case 3<<3 | 2:
			key = data
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result != resultOK || id != uint64(depotID) || len(key) != 32 {
		message := fmt.Sprintf("Steam did not provide a key for depot %d (result %d)", depotID, result)
		if isAccessDenied(result) {
			return nil, &AccessDeniedError{AppID: appID, DepotID: depotID, Result: result, message: message}
		}
		return nil, errors.New(message)
	}
	return key, nil
}

func (cm *steamCM) manifestCode(ctx context.Context, appID uint32, ref ManifestRef) (uint64, error) {
	body := appendNumber(nil, 1, uint64(appID))
	body = appendNumber(body, 2, uint64(ref.DepotID))
	body = appendNumber(body, 3, ref.ManifestID)
	body = appendBytes(body, 4, []byte("public"))
	if err := cm.send(msgServiceRequest, body, manifestCodeMethod); err != nil {
		return 0, err
	}
	reply, err := cm.receive(ctx, msgServiceResponse)
	if err != nil {
		return 0, err
	}
	var code uint64
	err = walkFields(reply.body, func(tag, n uint64, _ []byte) error {
		if tag == 1<<3 {
			code = n
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if reply.result != resultOK || code == 0 {
		message := fmt.Sprintf("Steam denied manifest access (result %d)", reply.result)
		if isAccessDenied(reply.result) {
			return 0, &AccessDeniedError{AppID: appID, DepotID: ref.DepotID, Result: reply.result, message: message}
		}
		return 0, errors.New(message)
	}
	return code, nil
}

func (cm *steamCM) appToken(ctx context.Context, appID uint32) (uint64, error) {
	if err := cm.send(msgAppTokenRequest, appendNumber(nil, 2, uint64(appID)), ""); err != nil {
		return 0, err
	}
	reply, err := cm.receive(ctx, msgAppTokenReply)
	if err != nil {
		return 0, err
	}
	var token uint64
	err = walkFields(reply.body, func(tag, _ uint64, data []byte) error {
		if tag != 3<<3|2 {
			return nil
		}
		var id, access uint64
		err := walkFields(data, func(tag, n uint64, _ []byte) error {
			switch tag {
			case 1 << 3:
				id = n
			case 2 << 3:
				access = n
			}
			return nil
		})
		if id == uint64(appID) {
			token = access
		}
		return err
	})
	// Apps with public metadata need no token. The next request detects
	// explicitly when Steam withholds the app's metadata without one.
	return token, err
}

func (cm *steamCM) publicManifest(ctx context.Context, appID, depotID uint32, token uint64) (uint64, error) {
	app := appendNumber(nil, 1, uint64(appID))
	if token != 0 {
		app = appendNumber(app, 2, token)
	}
	body := appendBytes(nil, 2, app)
	body = appendNumber(body, 7, 1) // single_response
	if err := cm.send(msgProductRequest, body, ""); err != nil {
		return 0, err
	}
	for {
		reply, err := cm.receive(ctx, msgProductResponse)
		if err != nil {
			return 0, err
		}
		var info []byte
		var host string
		var more bool
		err = walkFields(reply.body, func(tag, n uint64, b []byte) error {
			switch tag {
			case 1<<3 | 2: // apps
				info = b
			case 6 << 3: // response_pending
				more = n != 0
			case 8<<3 | 2: // http_host
				host = string(b)
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
		if len(info) != 0 {
			return publicManifestID(ctx, cm.client, info, host, appID, depotID)
		}
		if !more {
			return 0, fmt.Errorf("Steam returned no product info for app %d", appID)
		}
	}
}

func publicManifestID(ctx context.Context, client *http.Client, info []byte, host string, appID, depotID uint32) (uint64, error) {
	var id, missingToken uint64
	var vdf, hash []byte
	err := walkFields(info, func(tag, n uint64, b []byte) error {
		switch tag {
		case 1 << 3:
			id = n
		case 3 << 3:
			missingToken = n
		case 4<<3 | 2:
			hash = b
		case 5<<3 | 2:
			vdf = b
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if missingToken != 0 {
		return 0, &AccessDeniedError{AppID: appID, DepotID: depotID,
			message: fmt.Sprintf("Steam did not grant product info access for app %d", appID)}
	}
	if id != uint64(appID) {
		return 0, fmt.Errorf("Steam did not grant product info access for app %d", appID)
	}
	if len(vdf) == 0 {
		vdf, err = fetchAppInfo(ctx, client, host, appID, hash)
		if err != nil {
			return 0, err
		}
	}
	doc, err := valvekv.Parse(bytes.TrimRight(vdf, "\x00"))
	if err != nil {
		return 0, err
	}
	path := fmt.Sprintf("appinfo/depots/%d/manifests", depotID)
	for _, pair := range doc.Pairs {
		if (pair.Path == path+"/public" && pair.Key == "gid") || (pair.Path == path && pair.Key == "public") {
			manifestID, err := strconv.ParseUint(pair.Value, 10, 64)
			if err != nil || manifestID == 0 {
				return 0, fmt.Errorf("invalid public manifest ID for depot %d", depotID)
			}
			return manifestID, nil
		}
	}
	return 0, fmt.Errorf("app %d has no public manifest for depot %d", appID, depotID)
}

func fetchAppInfo(ctx context.Context, client *http.Client, host string, appID uint32, hash []byte) ([]byte, error) {
	if host == "" || strings.ContainsAny(host, "/?#@") || len(hash) != sha1.Size {
		return nil, fmt.Errorf("Steam returned incomplete product info for app %d", appID)
	}
	address := fmt.Sprintf("https://%s/appinfo/%d/sha/%x.txt.gz", host, appID, hash)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	public := *client
	public.Jar = nil
	public.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := public.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Steam product info download returned HTTP %d", res.StatusCode)
	}
	var data []byte
	if res.Uncompressed {
		data, err = readLimited(res.Body, maxCMMessage)
	} else {
		reader, openErr := gzip.NewReader(res.Body)
		if openErr != nil {
			return nil, openErr
		}
		defer reader.Close()
		data, err = readLimited(reader, maxCMMessage)
	}
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum(data)
	if !bytes.Equal(sum[:], hash) {
		return nil, errors.New("Steam product info SHA-1 mismatch")
	}
	return data, nil
}

func dialCM(ctx context.Context, client *http.Client) (*websocket.Conn, error) {
	var directory struct {
		Response struct {
			Servers []struct {
				Endpoint string `json:"endpoint"`
				Type     string `json:"type"`
				Realm    string `json:"realm"`
			} `json:"serverlist"`
		} `json:"response"`
	}
	if err := fetchDirectory(ctx, client, connectionDirectory, &directory); err != nil {
		return nil, fmt.Errorf("discover Steam connection managers: %w", err)
	}
	var lastErr error
	for _, server := range directory.Response.Servers {
		host, port, err := net.SplitHostPort(server.Endpoint)
		if err != nil || host == "" || port != "443" || server.Type != "websockets" || server.Realm != "steamglobal" {
			continue
		}
		config, err := websocket.NewConfig("wss://"+server.Endpoint+"/cmsocket/", "https://"+server.Endpoint)
		if err != nil {
			lastErr = err
			continue
		}
		attempt, cancel := context.WithTimeout(ctx, 4*time.Second)
		conn, err := config.DialContext(attempt)
		cancel()
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	if lastErr != nil {
		return nil, fmt.Errorf("dial Steam connection manager: %w", lastErr)
	}
	return nil, errors.New("Steam returned no global WebSocket connection managers on port 443")
}

func contentOrigins(ctx context.Context, client *http.Client, cell uint32) ([]string, error) {
	var directory struct {
		Response struct {
			Servers []struct {
				VHost      string `json:"vhost"`
				HTTPS      string `json:"https_support"`
				Proxy      bool   `json:"use_as_proxy"`
				ChinaOnly  bool   `json:"steam_china_only"`
				ServerType string `json:"type"`
			} `json:"servers"`
		} `json:"response"`
	}
	if err := fetchDirectory(ctx, client, fmt.Sprintf(contentDirectory, cell), &directory); err != nil {
		return nil, fmt.Errorf("discover Steam content servers: %w", err)
	}
	var origins []string
	for _, server := range directory.Response.Servers {
		if server.VHost == "" || strings.ContainsAny(server.VHost, "/?#@") || server.Proxy || server.ChinaOnly {
			continue
		}
		if (server.ServerType == "CDN" || server.ServerType == "SteamCache") &&
			(server.HTTPS == "mandatory" || server.HTTPS == "optional") {
			origins = append(origins, "https://"+server.VHost)
		}
	}
	if len(origins) == 0 {
		return nil, errors.New("Steam returned no usable HTTPS content servers")
	}
	return origins, nil
}

func fetchDirectory(ctx context.Context, client *http.Client, address string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Steam directory returned HTTP %d", res.StatusCode)
	}
	body, err := readLimited(res.Body, 1<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, result)
}

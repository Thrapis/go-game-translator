package steamdepot

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

const steamAuthURL = "https://api.steampowered.com/IAuthenticationService"

type steamAccount struct {
	name    string
	refresh []byte
}

type qrAuth struct {
	client  *http.Client
	baseURL string
}

type qrSession struct {
	clientID  uint64
	requestID []byte
	challenge string
	interval  time.Duration
}

// OpenQR waits for approval in the Steam mobile app, then opens the depot using
// the approved account. show displays the QR URL locally whenever Steam issues a
// challenge. Login material is used in memory only.
func OpenQR(ctx context.Context, client *http.Client, appID, depotID uint32, manifestID uint64, show func(string) error) (*Depot, error) {
	if appID == 0 || depotID == 0 || show == nil {
		return nil, errors.New("app ID, depot ID and a QR display are required")
	}
	if client == nil {
		client = http.DefaultClient
	}
	wait, cancel := context.WithTimeout(ctx, 4*time.Minute)
	auth := qrAuth{client: client, baseURL: steamAuthURL}
	account, err := auth.approve(wait, show)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("Steam Guard QR sign-in: %w", err)
	}
	defer clear(account.refresh)
	return openDepot(ctx, client, appID, depotID, manifestID, account)
}

func (a qrAuth) begin(ctx context.Context) (qrSession, error) {
	// Device and website fields select the Steam client token audience.
	device := appendBytes(nil, 1, []byte("Deadlock localization extractor"))
	device = appendNumber(device, 2, 1) // SteamClient
	request := appendBytes(nil, 3, device)
	request = appendBytes(request, 4, []byte("Client"))
	body, err := a.call(ctx, "BeginAuthSessionViaQR", request)
	if err != nil {
		return qrSession{}, err
	}
	session := qrSession{interval: 5 * time.Second}
	err = walkFields(body, func(tag, n uint64, b []byte) error {
		switch tag {
		case 1 << 3:
			session.clientID = n
		case 2<<3 | 2:
			session.challenge = string(b)
		case 3<<3 | 2:
			session.requestID = b
		case 4<<3 | 5:
			seconds := float64(math.Float32frombits(uint32(n)))
			if seconds >= 1 && seconds <= 60 {
				session.interval = time.Duration(seconds * float64(time.Second))
			}
		}
		return nil
	})
	if err != nil {
		return qrSession{}, err
	}
	if session.clientID == 0 || len(session.requestID) == 0 || session.challenge == "" {
		return qrSession{}, errors.New("Steam did not provide a complete QR challenge")
	}
	return session, nil
}

func (a qrAuth) approve(ctx context.Context, show func(string) error) (steamAccount, error) {
	session, err := a.begin(ctx)
	if err != nil {
		return steamAccount{}, err
	}
	if err := displaySteamChallenge(session.challenge, show); err != nil {
		return steamAccount{}, err
	}
	ticker := time.NewTicker(session.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return steamAccount{}, ctx.Err()
		case <-ticker.C:
		}
		request := appendBytes(appendNumber(nil, 1, session.clientID), 2, session.requestID)
		body, err := a.call(ctx, "PollAuthSessionStatus", request)
		if err != nil {
			return steamAccount{}, err
		}
		var account steamAccount
		var newChallenge string
		var agreement bool
		err = walkFields(body, func(tag, n uint64, b []byte) error {
			switch tag {
			case 1 << 3:
				if n != 0 {
					session.clientID = n
				}
			case 2<<3 | 2:
				newChallenge = string(b)
			case 3<<3 | 2:
				account.refresh = b
			case 6<<3 | 2:
				account.name = string(b)
			case 8<<3 | 2:
				agreement = len(b) != 0
			}
			return nil
		})
		if err != nil {
			clear(body)
			return steamAccount{}, err
		}
		if agreement {
			clear(body)
			return steamAccount{}, errors.New("Steam requires an account agreement; complete it in Steam and retry")
		}
		if len(account.refresh) != 0 {
			if account.name == "" {
				clear(body)
				return steamAccount{}, errors.New("Steam approved sign-in without an account name")
			}
			account.refresh = bytes.Clone(account.refresh)
			clear(body)
			return account, nil
		}
		clear(body)
		if newChallenge != "" && newChallenge != session.challenge {
			session.challenge = newChallenge
			if err := displaySteamChallenge(newChallenge, show); err != nil {
				return steamAccount{}, err
			}
		}
	}
}

func displaySteamChallenge(challenge string, show func(string) error) error {
	if !strings.HasPrefix(challenge, "https://s.team/q/") || strings.ContainsAny(challenge, " \t\r\n") {
		return errors.New("Steam returned an invalid QR sign-in URL")
	}
	return show(challenge)
}

func (a qrAuth) call(ctx context.Context, method string, payload []byte) ([]byte, error) {
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	if err := writer.WriteField("input_protobuf_encoded", base64.StdEncoding.EncodeToString(payload)); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/"+method+"/v1/", &form)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	client := *a.client
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned HTTP %d", method, res.StatusCode)
	}
	if result := res.Header.Get("X-EResult"); result != "1" {
		return nil, fmt.Errorf("%s failed (Steam result %q)", method, result)
	}
	return readLimited(res.Body, 64<<10)
}

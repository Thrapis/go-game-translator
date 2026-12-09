package steamdepot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// QRLogin holds one Steam Guard approval for a sequence of depot requests.
// Call Close when finished. Its methods must not be used concurrently.
type QRLogin struct {
	client  *http.Client
	account steamAccount
	cached  bool
	approve func(context.Context) (steamAccount, error)
	save    func(steamAccount) error
}

// NewQRLogin prepares a login. If remember is set, it uses the local credential
// store, falling back to Steam Guard approval when needed by the first depot.
func NewQRLogin(client *http.Client, show func(string) error, remember bool) (*QRLogin, error) {
	if show == nil {
		return nil, errors.New("a QR display is required")
	}
	if client == nil {
		client = http.DefaultClient
	}
	login := &QRLogin{
		client: client,
		approve: func(ctx context.Context) (steamAccount, error) {
			wait, cancel := context.WithTimeout(ctx, 4*time.Minute)
			defer cancel()
			auth := qrAuth{client: client, baseURL: steamAuthURL}
			account, err := auth.approve(wait, show)
			if err != nil {
				return steamAccount{}, fmt.Errorf("Steam Guard QR sign-in: %w", err)
			}
			account.remember = remember
			return account, nil
		},
	}
	if remember {
		account, err := loadSteamLogin()
		if err != nil {
			return nil, fmt.Errorf("read saved Steam login: %w", err)
		}
		login.account = account
		login.cached = account.name != ""
		login.save = saveSteamLogin
	}
	return login, nil
}

// Open resolves a depot under the approved account.
func (login *QRLogin) Open(ctx context.Context, appID, depotID uint32, manifestID uint64) (*Depot, error) {
	if appID == 0 || depotID == 0 {
		return nil, errors.New("app ID and depot ID are required")
	}
	return login.open(ctx, func(account steamAccount) (*Depot, error) {
		return openDepot(ctx, login.client, appID, depotID, manifestID, account)
	})
}

func (login *QRLogin) open(ctx context.Context, openDepot func(steamAccount) (*Depot, error)) (*Depot, error) {
	if login.account.name != "" {
		depot, err := openDepot(login.account)
		var logon steamLogonError
		if !login.cached || !errors.As(err, &logon) || !logon.rejectedCredential() {
			if err == nil {
				login.cached = false
			}
			return depot, err
		}
		clear(login.account.refresh)
		login.account = steamAccount{}
		login.cached = false
	}

	account, err := login.approve(ctx)
	if err != nil {
		return nil, err
	}
	depot, err := openDepot(account)
	if err != nil {
		clear(account.refresh)
		return nil, err
	}
	if login.save != nil {
		if err := login.save(account); err != nil {
			clear(account.refresh)
			return nil, fmt.Errorf("save Steam login: %w", err)
		}
	}
	login.account = account
	return depot, nil
}

// Close clears the in-memory login material.
func (login *QRLogin) Close() {
	clear(login.account.refresh)
	*login = QRLogin{}
}

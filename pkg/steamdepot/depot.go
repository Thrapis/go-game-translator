// Package steamdepot lists and downloads selected files from authorized Steam
// depots. It supports anonymous access and Steam Guard QR sign-in.
package steamdepot

import (
	"context"
	"net/http"

	"github.com/Thrapis/go-game-translator/internal/steamdepot"
)

// Depot is a readable Steam depot. Use Files to list it, FileFingerprint to
// read a file's manifest hash, and Download or OpenFile to read content.
type Depot = steamdepot.Depot

// File describes an entry in a depot.
type File = steamdepot.File

// QRLogin is a Steam Guard session that can open multiple depots.
type QRLogin = steamdepot.QRLogin

// OpenAnonymous opens a depot without an account. A zero manifest ID selects
// the current public manifest.
func OpenAnonymous(ctx context.Context, client *http.Client, appID, depotID uint32, manifestID uint64) (*Depot, error) {
	return steamdepot.OpenAnonymous(ctx, client, appID, depotID, manifestID)
}

// NewQRLogin uses show to deliver Steam Guard challenges to the caller. If
// remember is set, the existing platform credential store is used. Call Close
// once all depots have been opened.
func NewQRLogin(client *http.Client, show func(challenge string) error, remember bool) (*QRLogin, error) {
	return steamdepot.NewQRLogin(client, show, remember)
}

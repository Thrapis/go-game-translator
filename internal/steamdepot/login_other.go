//go:build !windows

package steamdepot

import "errors"

var errNoCredentialStore = errors.New("saved Steam logins require Windows Credential Manager; use -qr to sign in without saving")

func loadSteamLogin() (steamAccount, error) { return steamAccount{}, errNoCredentialStore }
func saveSteamLogin(steamAccount) error     { return errNoCredentialStore }
func ForgetQRLogin() error                  { return errNoCredentialStore }

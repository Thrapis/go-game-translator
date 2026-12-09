package steamdepot

import (
	"bytes"
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	steamCredentialTarget = windowsCredentialTarget("Thrapis/go-game-translator/steamdepot")
	credTypeGeneric       = 1
	credPersistLocal      = 2
	maxCredentialBlob     = 5 * 512
	errorCredNotFound     = syscall.Errno(1168)
)

// advapi32.dll is on the Go syscall package's system DLL list.
var (
	advapi32   = syscall.NewLazyDLL("advapi32.dll")
	credRead   = advapi32.NewProc("CredReadW")
	credWrite  = advapi32.NewProc("CredWriteW")
	credDelete = advapi32.NewProc("CredDeleteW")
	credFree   = advapi32.NewProc("CredFree")
)

// Matches CREDENTIALW in wincred.h.
type windowsCredential struct {
	flags          uint32
	kind           uint32
	target         *uint16
	comment        *uint16
	lastWritten    syscall.Filetime
	blobSize       uint32
	blob           *byte
	persist        uint32
	attributeCount uint32
	attributes     unsafe.Pointer
	alias          *uint16
	username       *uint16
}

type windowsCredentialTarget string

func loadSteamLogin() (steamAccount, error) {
	return steamCredentialTarget.load()
}

func saveSteamLogin(account steamAccount) error {
	return steamCredentialTarget.save(account)
}

// ForgetQRLogin removes the saved local credential for this tool.
func ForgetQRLogin() error {
	return steamCredentialTarget.remove()
}

func (name windowsCredentialTarget) load() (steamAccount, error) {
	target, _ := syscall.UTF16PtrFromString(string(name))
	var credential *windowsCredential
	ok, _, err := credRead.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&credential)))
	if ok == 0 {
		if errors.Is(err, errorCredNotFound) {
			return steamAccount{}, nil
		}
		return steamAccount{}, fmt.Errorf("Windows Credential Manager: %w", err)
	}
	defer func() { credFree.Call(uintptr(unsafe.Pointer(credential))) }()
	if credential.blob == nil || credential.blobSize == 0 || credential.blobSize > maxCredentialBlob || credential.username == nil {
		return steamAccount{}, errors.New("invalid Windows Credential Manager entry; remove it with -forget-login")
	}
	blob := unsafe.Slice(credential.blob, credential.blobSize)
	defer clear(blob)
	var username []uint16
	for i := 0; i <= 513; i++ {
		unit := *(*uint16)(unsafe.Add(unsafe.Pointer(credential.username), i*2))
		if unit == 0 {
			break
		}
		username = append(username, unit)
	}
	if len(username) == 0 || len(username) > 513 {
		return steamAccount{}, errors.New("invalid Steam account name in Windows Credential Manager")
	}
	return steamAccount{name: syscall.UTF16ToString(username), refresh: bytes.Clone(blob), remember: true}, nil
}

func (name windowsCredentialTarget) save(account steamAccount) error {
	if len(account.refresh) == 0 || len(account.refresh) > maxCredentialBlob {
		return errors.New("Steam login token does not fit in Windows Credential Manager")
	}
	username, err := syscall.UTF16PtrFromString(account.name)
	if err != nil {
		return errors.New("invalid Steam account name")
	}
	target, _ := syscall.UTF16PtrFromString(string(name))
	credential := windowsCredential{
		kind:     credTypeGeneric,
		target:   target,
		username: username,
		blobSize: uint32(len(account.refresh)),
		blob:     &account.refresh[0],
		persist:  credPersistLocal,
	}
	if ok, _, err := credWrite.Call(uintptr(unsafe.Pointer(&credential)), 0); ok == 0 {
		return fmt.Errorf("Windows Credential Manager: %w", err)
	}
	return nil
}

func (name windowsCredentialTarget) remove() error {
	target, _ := syscall.UTF16PtrFromString(string(name))
	ok, _, err := credDelete.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	if ok == 0 && !errors.Is(err, errorCredNotFound) {
		return fmt.Errorf("Windows Credential Manager: %w", err)
	}
	return nil
}

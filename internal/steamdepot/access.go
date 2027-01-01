package steamdepot

import "fmt"

// AccessDeniedError identifies an explicit Steam refusal to grant access.
// HTTPStatus and Result are zero when the corresponding code is unavailable.
type AccessDeniedError struct {
	AppID, DepotID uint32
	Result         uint64
	HTTPStatus     int
	message        string
}

func (e *AccessDeniedError) Error() string {
	if e.message != "" {
		return e.message
	}
	if e.HTTPStatus != 0 {
		return fmt.Sprintf("Steam CDN returned HTTP %d", e.HTTPStatus)
	}
	return "Steam denied access"
}

func isAccessDenied(result uint64) bool {
	return result == 15 || result == 24 // AccessDenied, InsufficientPrivilege
}

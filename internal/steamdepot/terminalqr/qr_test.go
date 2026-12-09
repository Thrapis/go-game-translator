package terminalqr

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestSteamQRMatrix(t *testing.T) {
	code, err := steamQR("https://s.team/q/1/1234567890123456789")
	if err != nil {
		t.Fatal(err)
	}
	var modules []byte
	for _, row := range code {
		for _, dark := range row {
			if dark {
				modules = append(modules, 1)
			} else {
				modules = append(modules, 0)
			}
		}
	}
	// Reference matrix: Python qrcode, version 4, correction L, byte mode, mask 0.
	const want = "b2c88fe47b2f81f2786970ddd4abf635b82a8e8b5f4dac8e0d3b032005c8e4ab"
	if got := fmt.Sprintf("%x", sha256.Sum256(modules)); got != want {
		t.Fatalf("QR matrix digest = %s; want %s", got, want)
	}
}

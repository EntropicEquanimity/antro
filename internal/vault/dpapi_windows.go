//go:build windows

package vault

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// entropy is mixed into every DPAPI call so other programs running as the same
// user can't open antro's secrets by calling CryptUnprotectData blindly.
var entropy = []byte("antro/vault/v1")

// DPAPI encrypts with the Windows Data Protection API in current-user scope.
type DPAPI struct{}

// NewDefault returns the platform's preferred vault: DPAPI on Windows.
func NewDefault(dataDir string) (Vault, error) { return DPAPI{}, nil }

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func take(out *windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...)
}

// Seal implements Vault.
func (DPAPI) Seal(plaintext []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(plaintext), nil, blob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return take(&out), nil
}

// Open implements Vault.
func (DPAPI) Open(ciphertext []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(ciphertext), nil, blob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, ErrCorrupt
	}
	return take(&out), nil
}

// Name implements Vault.
func (DPAPI) Name() string { return "dpapi" }

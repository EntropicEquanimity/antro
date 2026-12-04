// Package vault encrypts secrets (OAuth refresh tokens, Page tokens, app secrets)
// before they reach the database. On Windows it uses DPAPI, which ties the
// ciphertext to the current Windows user; elsewhere (development, tests) it uses
// AES-GCM with a key file in the data folder.
package vault

import "errors"

// Vault seals and opens small secrets.
type Vault interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(ciphertext []byte) ([]byte, error)
	Name() string // "dpapi" or "keyfile", shown in /health
}

// ErrCorrupt means the ciphertext could not be opened (wrong user, wrong key, or damaged).
var ErrCorrupt = errors.New("vault: cannot open secret")

// SelfTest seals and opens a probe so a broken vault is caught at start-up,
// not the first time a token is needed.
func SelfTest(v Vault) error {
	probe := []byte("antro-vault-self-test")
	ct, err := v.Seal(probe)
	if err != nil {
		return err
	}
	pt, err := v.Open(ct)
	if err != nil {
		return err
	}
	if string(pt) != string(probe) {
		return ErrCorrupt
	}
	return nil
}

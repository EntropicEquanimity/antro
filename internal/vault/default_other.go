//go:build !windows

package vault

import "path/filepath"

// NewDefault returns the platform's preferred vault: a key file outside Windows.
func NewDefault(dataDir string) (Vault, error) {
	return NewKeyFile(filepath.Join(dataDir, "vault.key"))
}

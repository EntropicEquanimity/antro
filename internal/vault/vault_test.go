package vault

import (
	"path/filepath"
	"testing"
)

func TestKeyFileRoundTripAndReload(t *testing.T) {
	p := filepath.Join(t.TempDir(), "vault.key")
	v, err := NewKeyFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := SelfTest(v); err != nil {
		t.Fatal(err)
	}
	ct, _ := v.Seal([]byte("refresh-token"))
	v2, err := NewKeyFile(p) // same key file, new process
	if err != nil {
		t.Fatal(err)
	}
	pt, err := v2.Open(ct)
	if err != nil || string(pt) != "refresh-token" {
		t.Fatalf("reopen failed: %q %v", pt, err)
	}
	ct[len(ct)-1] ^= 1
	if _, err := v2.Open(ct); err != ErrCorrupt {
		t.Fatalf("tampered ciphertext: err = %v, want ErrCorrupt", err)
	}
}

func TestDefaultVaultWorks(t *testing.T) {
	v, err := NewDefault(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := SelfTest(v); err != nil {
		t.Fatalf("%s: %v", v.Name(), err)
	}
}

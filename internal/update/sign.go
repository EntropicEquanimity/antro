package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
)

// PublicKey is the base64 ed25519 public key that release signatures must
// match. Release builds get it from the RELEASE_PUBKEY Actions variable via
// -ldflags "-X github.com/EntropicEquanimity/antro/internal/update.PublicKey=…".
// Because it is inside the exe, someone who could change the public
// releases repo still can't push an update. Empty (local builds) means
// signatures aren't required.
var PublicKey = ""

// SigAsset is the release file holding the signature of SHA256SUMS.
const SigAsset = "SHA256SUMS.sig"

// GenerateKey makes a signing key pair: the private seed (for the
// SIGNING_KEY secret) and the public key (for RELEASE_PUBKEY), both base64.
func GenerateKey() (seed, pub string, err error) {
	p, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(k.Seed()), base64.StdEncoding.EncodeToString(p), nil
}

// Sign signs msg with a base64 seed and returns the base64 signature.
func Sign(seed string, msg []byte) (string, error) {
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(seed))
	if err != nil || len(s) != ed25519.SeedSize {
		return "", errors.New("SIGNING_KEY is not a base64 ed25519 seed")
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.NewKeyFromSeed(s), msg)), nil
}

// Verify checks a base64 signature of msg against the base64 public key.
func Verify(pub string, msg []byte, sig string) error {
	p, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pub))
	if err != nil || len(p) != ed25519.PublicKeySize {
		return errors.New("the built-in release key is invalid")
	}
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig))
	if err != nil || !ed25519.Verify(ed25519.PublicKey(p), msg, s) {
		return errors.New("the release signature doesn't match; not installing it")
	}
	return nil
}

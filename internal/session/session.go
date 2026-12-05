// Package session is how antro tells the person from other programs on the PC
// (docs/SPEC.md §12.1). A random secret is kept in the data folder. The
// browser gets it as a cookie through a one-time sign-in link that antro
// itself opens; the antro command line reads the file. A request with
// neither is not the person.
//
// Limit: any program running as the same Windows user can read the file. This
// keeps out browsers, other users and programs that only know the address,
// not an agent that goes looking for the file.
package session

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CookieName is the dashboard cookie; Header carries the secret for the CLI.
const (
	CookieName = "antro_session"
	Header     = "X-Antro-Session"
	codeTTL    = 60 * time.Second

	// TokenTTL is how long a browser cookie works. It is renewed while the
	// person keeps using the dashboard (see Renew).
	TokenTTL = 12 * time.Hour
)

// File is where the secret lives.
func File(dataDir string) string { return filepath.Join(dataDir, "session.key") }

// Manager holds the secret and the pending one-time codes.
type Manager struct {
	key   string
	now   func() time.Time
	mu    sync.Mutex
	codes map[string]time.Time
}

// Load reads the secret, making one on first use.
func Load(dataDir string) (*Manager, error) {
	key, err := ReadKey(dataDir)
	if errors.Is(err, os.ErrNotExist) {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		key = hex.EncodeToString(b)
		if err := os.WriteFile(File(dataDir), []byte(key+"\n"), 0o600); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return New(key), nil
}

// New is a Manager for key (tests).
func New(key string) *Manager {
	return &Manager{key: key, now: time.Now, codes: map[string]time.Time{}}
}

// ReadKey reads the secret file; the antro command line uses it.
func ReadKey(dataDir string) (string, error) {
	b, err := os.ReadFile(File(dataDir))
	if err != nil {
		return "", err
	}
	k := strings.TrimSpace(string(b))
	if len(k) < 32 {
		return "", errors.New("session.key is damaged; delete it and restart antro")
	}
	return k, nil
}

// Key is the secret. It goes in the CLI header only, never in a cookie.
func (m *Manager) Key() string { return m.key }

func (m *Manager) sign(payload string) string {
	h := hmac.New(sha256.New, []byte(m.key))
	h.Write([]byte("antro-cookie-v1|" + payload))
	return hex.EncodeToString(h.Sum(nil))
}

// NewToken makes a short-lived browser token: expiry, a random part and an
// HMAC of both under the secret. It reveals nothing about the secret and
// stops working at its expiry.
func (m *Manager) NewToken() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	payload := strconv.FormatInt(m.now().Add(TokenTTL).Unix(), 10) + "." + hex.EncodeToString(b)
	return payload + "." + m.sign(payload)
}

// CheckToken reports whether v is a genuine, unexpired token, and how long
// it has left.
func (m *Manager) CheckToken(v string) (bool, time.Duration) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false, 0
	}
	payload := parts[0] + "." + parts[1]
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(m.sign(payload))) != 1 {
		return false, 0
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false, 0
	}
	left := time.Unix(exp, 0).Sub(m.now())
	return left > 0, left
}

// ShouldRenew reports whether a token with this much left should be replaced.
func ShouldRenew(left time.Duration) bool { return left < TokenTTL/2 }

// Valid reports whether v is the secret.
func (m *Manager) Valid(v string) bool {
	return v != "" && subtle.ConstantTimeCompare([]byte(v), []byte(m.key)) == 1
}

// NewCode makes a sign-in code that works once, for a minute.
func (m *Manager) NewCode() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	c := hex.EncodeToString(b)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for k, t := range m.codes {
		if now.After(t) {
			delete(m.codes, k)
		}
	}
	m.codes[c] = now.Add(codeTTL)
	return c
}

// Redeem uses up a sign-in code.
func (m *Manager) Redeem(code string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.codes[code]
	delete(m.codes, code)
	return ok && !m.now().After(t)
}

package session

import (
	"strings"
	"testing"
	"time"
)

func TestKeyPersistsAndValidates(t *testing.T) {
	dir := t.TempDir()
	a, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Load(dir)
	if err != nil || a.Key() != b.Key() {
		t.Fatalf("key changed between loads: %v", err)
	}
	if !a.Valid(a.Key()) || a.Valid("") || a.Valid("nope") {
		t.Fatal("Valid is wrong")
	}
}

func TestCodeWorksOnceAndExpires(t *testing.T) {
	m := New("k")
	c := m.NewCode()
	if !m.Redeem(c) || m.Redeem(c) {
		t.Fatal("a code must work exactly once")
	}
	c = m.NewCode()
	m.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if m.Redeem(c) {
		t.Fatal("expired code accepted")
	}
}

func TestTokenExpiresAndRejectsForgery(t *testing.T) {
	m := New("0123456789abcdef0123456789abcdef")
	tok := m.NewToken()
	if strings.Contains(tok, m.Key()) {
		t.Fatal("token leaks the secret")
	}
	if ok, left := m.CheckToken(tok); !ok || left <= 0 || ShouldRenew(left) {
		t.Fatalf("fresh token: ok=%v left=%v", ok, left)
	}
	if m.NewToken() == tok {
		t.Fatal("tokens must differ")
	}
	other := New("ffffffffffffffffffffffffffffffff")
	if ok, _ := other.CheckToken(tok); ok {
		t.Fatal("token from another secret accepted")
	}
	if ok, _ := m.CheckToken(m.Key()); ok {
		t.Fatal("the secret must not pass as a token")
	}
	bad := "9999999999" + tok[strings.Index(tok, "."):]
	if ok, _ := m.CheckToken(bad); ok {
		t.Fatal("tampered expiry accepted")
	}
	m.now = func() time.Time { return time.Now().Add(TokenTTL/2 + time.Minute) }
	if ok, left := m.CheckToken(tok); !ok || !ShouldRenew(left) {
		t.Fatalf("half-aged token should still work and be renewed: %v %v", ok, left)
	}
	m.now = func() time.Time { return time.Now().Add(TokenTTL + time.Minute) }
	if ok, _ := m.CheckToken(tok); ok {
		t.Fatal("expired token accepted")
	}
}

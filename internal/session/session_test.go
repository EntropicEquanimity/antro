package session

import (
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

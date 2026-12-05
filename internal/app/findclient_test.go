package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFindDownloadedClient(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, age time.Duration) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-age)
		os.Chtimes(p, mt, mt)
	}
	check := func(b []byte) error {
		if string(b) != "good" {
			return errors.New("bad")
		}
		return nil
	}
	write("client_secret_old.json", "good", 40*24*time.Hour) // too old
	write("client_secret_bad.json", "nope", time.Hour)       // not a client file
	write("other.json", "good", time.Hour)                   // wrong name
	if _, ok := findDownloadedClient([]string{dir}, check, time.Now()); ok {
		t.Fatal("found a file that should not count")
	}
	write("client_secret_1.json", "good", 2*time.Hour)
	write("client_secret_2.json", "good", time.Hour)
	f, ok := findDownloadedClient([]string{dir}, check, time.Now())
	if !ok || f.Name != "client_secret_2.json" {
		t.Fatalf("got %v %v, want the newest good file", f.Name, ok)
	}
}

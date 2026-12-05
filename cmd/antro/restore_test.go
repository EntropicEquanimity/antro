package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreNewestAndKeepsCurrent(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	data := filepath.ToSlash(filepath.Join(dir, "data"))
	if err := os.WriteFile(cfg, []byte("[server]\nport = 1\n[data]\ndir = '"+data+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bk := filepath.Join(dir, "data", "backups")
	os.MkdirAll(bk, 0o700)
	os.WriteFile(filepath.Join(dir, "data", "antro.db"), []byte("current"), 0o600)
	os.WriteFile(filepath.Join(bk, "daily-20261201T000000Z.db"), []byte("old"), 0o600)
	os.WriteFile(filepath.Join(bk, "daily-20261204T000000Z.db"), []byte("new"), 0o600)
	if err := restoreCmd([]string{"--config", cfg}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "data", "antro.db"))
	kept, _ := os.ReadFile(filepath.Join(bk, "before-restore.db"))
	if string(got) != "new" || string(kept) != "current" {
		t.Fatalf("db=%q kept=%q", got, kept)
	}
	if err := restoreCmd([]string{"--config", cfg, "daily-20261201T000000Z.db"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "data", "antro.db")); string(got) != "old" {
		t.Fatalf("named restore gave %q", got)
	}
	if err := restoreCmd([]string{"--config", cfg, "../../etc/passwd"}); err == nil || !strings.Contains(err.Error(), "no copy named") {
		t.Fatalf("a path outside the folder must be refused: %v", err)
	}
}

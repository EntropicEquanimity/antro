package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMissingFileGivesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 7373 || cfg.General.TimeZone != "Asia/Taipei" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestOverrides(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	body := "[server]\nport = 8080\n[data]\ndir = '" + filepath.ToSlash(dir) + "'\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 8080 {
		t.Fatalf("port = %d", cfg.Server.Port)
	}
	if cfg.General.TimeZone != "Asia/Taipei" {
		t.Fatal("unset values must keep defaults")
	}
}

func TestValidate(t *testing.T) {
	c := Default()
	c.Server.Port = 0
	if c.Validate() == nil {
		t.Fatal("expected port error")
	}
	c = Default()
	c.General.TimeZone = "Mars/Olympus"
	if c.Validate() == nil {
		t.Fatal("expected time zone error")
	}
}

func TestDefaultUpdateIsOwnRepo(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Update.Repo != "EntropicEquanimity/antro" || cfg.Update.TagPrefix != "" {
		t.Fatalf("unexpected update defaults: %+v", cfg.Update)
	}
}

func TestLegacyUpdateRepoIsAliased(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	body := "[update]\nrepo = 'entropicequanimity/Antro-Releases'\ntag_prefix = 'antro-'\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Update.Repo != "EntropicEquanimity/antro" || cfg.Update.TagPrefix != "" {
		t.Fatalf("legacy repo not switched: %+v", cfg.Update)
	}
}

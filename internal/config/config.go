// Package config loads antro's settings: defaults in code, overrides in config.toml.
// Each feature owns its own section, so adding a module never touches the others.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the whole configuration file. Secrets never live here (see the vault).
type Config struct {
	General General `toml:"general"`
	Server  Server  `toml:"server"`
	Data    Data    `toml:"data"`
	Update  Update  `toml:"update"`
	Agents  Agents  `toml:"agents"`
}

// Agents holds limits for agent access (docs/SPEC.md §12).
type Agents struct {
	// MediaRoots are the folders agents may attach files from. Default: the
	// Videos folder and D:\ (where the studio writes its renders).
	MediaRoots []string `toml:"media_roots"`
}

// Update holds where self-updates come from (docs/SPEC.md §15.1). By default
// antro reads the releases of its own repo; no token is needed because the repo
// is public. An optional GitHub token lives in the vault, not here.
type Update struct {
	Repo      string `toml:"repo"`       // owner/name of the GitHub repo whose releases antro installs
	APIBase   string `toml:"api_base"`   // GitHub API address; only changed for testing
	TagPrefix string `toml:"tag_prefix"` // tags are v0.3.6 in antro's own repo, so empty by default
}

// General holds person-facing preferences.
type General struct {
	TimeZone string `toml:"time_zone"` // IANA name; everything the person sees uses it
}

// Server holds the local HTTP server settings.
type Server struct {
	Port        int  `toml:"port"`
	OpenBrowser bool `toml:"open_browser"` // open the dashboard on first start
	// TrustLocalPrograms turns off the session secret: any program on this PC
	// without an agent token is treated as the person. Off by default.
	TrustLocalPrograms bool `toml:"trust_local_programs"`
}

// Data holds where antro keeps its files.
type Data struct {
	Dir      string `toml:"dir"`       // database, logs, keys; default %APPDATA%\antro
	MediaDir string `toml:"media_dir"` // media library; default <Dir>\media
}

// DefaultDir is %APPDATA%\antro on Windows (os.UserConfigDir elsewhere).
func DefaultDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "antro")
}

// Default returns the built-in configuration.
func Default() Config {
	dir := DefaultDir()
	roots := []string{}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Videos"))
	}
	if runtime.GOOS == "windows" {
		roots = append(roots, `D:\`)
	}
	return Config{
		Agents:  Agents{MediaRoots: roots},
		General: General{TimeZone: "Asia/Taipei"},
		Server:  Server{Port: 7373, OpenBrowser: true},
		Data:    Data{Dir: dir},                                          // MediaDir follows Dir unless set; see Load
		Update:  Update{Repo: "EntropicEquanimity/antro", TagPrefix: ""}, // releases are published in antro's own (public) repo with plain v tags
	}
}

// DefaultPath is where Load looks when no path is given.
func DefaultPath() string { return filepath.Join(DefaultDir(), "config.toml") }

// Load reads path on top of the defaults. A missing file is not an error.
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		path = DefaultPath()
	}
	if _, err := toml.DecodeFile(path, &cfg); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return cfg, fmt.Errorf("reading %s: %w", path, err)
	}
	// Older installs may still name the shared releases repo (tags antro-v...).
	// Releases now live in antro's own repo with plain v tags.
	if strings.EqualFold(cfg.Update.Repo, "EntropicEquanimity/antro-releases") {
		cfg.Update.Repo, cfg.Update.TagPrefix = "EntropicEquanimity/antro", ""
	}
	if cfg.Data.MediaDir == "" {
		cfg.Data.MediaDir = filepath.Join(cfg.Data.Dir, "media")
	}
	return cfg, cfg.Validate()
}

// Validate checks values that would otherwise fail later and confusingly.
func (c Config) Validate() error {
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port %d is out of range", c.Server.Port)
	}
	if _, err := time.LoadLocation(c.General.TimeZone); err != nil {
		return fmt.Errorf("general.time_zone %q: %w", c.General.TimeZone, err)
	}
	if c.Data.Dir == "" {
		return errors.New("data.dir is empty")
	}
	return nil
}

// Location returns the person's time zone. Validate has already checked it.
func (c Config) Location() *time.Location {
	loc, err := time.LoadLocation(c.General.TimeZone)
	if err != nil {
		return time.UTC
	}
	return loc
}

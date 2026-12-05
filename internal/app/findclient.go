package app

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/httpapi"
)

// findDownloadedClient looks in the given folders (normally the person's
// Downloads) for the newest file Google's console named client_secret_*.json
// that check accepts, so the person does not have to paste it. Only files
// from the last 30 days count.
func findDownloadedClient(dirs []string, check func([]byte) error, now time.Time) (httpapi.FoundFile, bool) {
	type cand struct {
		path string
		mod  time.Time
	}
	var cands []cand
	for _, dir := range dirs {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			n := strings.ToLower(e.Name())
			if e.IsDir() || !strings.HasPrefix(n, "client_secret") || !strings.HasSuffix(n, ".json") {
				continue
			}
			info, err := e.Info()
			if err != nil || info.Size() > 64<<10 || now.Sub(info.ModTime()) > 30*24*time.Hour {
				continue
			}
			cands = append(cands, cand{filepath.Join(dir, e.Name()), info.ModTime()})
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
	for _, c := range cands {
		raw, err := os.ReadFile(c.path)
		if err != nil || check(raw) != nil {
			continue
		}
		return httpapi.FoundFile{Name: filepath.Base(c.path), Raw: raw}, true
	}
	return httpapi.FoundFile{}, false
}

// downloadDirs are the folders a browser saves downloads to.
func downloadDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{filepath.Join(home, "Downloads")}
}

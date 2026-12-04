package uploads

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/platform"
)

// Extensions tried when a pasted path has none (Windows Explorer hides them).
var (
	VideoExts = []string{".mp4", ".mov", ".mkv", ".webm", ".avi", ".m4v", ".wmv", ".mpg", ".mpeg"}
	ImageExts = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp"}
)

// CleanPath tidies a path pasted by a person: surrounding spaces and the
// quotes that Explorer's "Copy as path" adds are dropped. If the file doesn't
// exist, a file in the same folder with the same name plus one of exts is
// used when exactly one matches. Several matches are an error that lists them.
func CleanPath(p string, exts []string) (string, error) {
	p = strings.TrimSpace(p)
	if len(p) >= 2 && (p[0] == '"' && p[len(p)-1] == '"' || p[0] == '\'' && p[len(p)-1] == '\'') {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	if p == "" {
		return p, nil
	}
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	var found []string
	for _, e := range exts {
		for _, c := range []string{p + e, p + strings.ToUpper(e)} {
			if fi, err := os.Stat(c); err == nil && !fi.IsDir() && !contains(found, c) {
				found = append(found, c)
			}
		}
	}
	switch len(found) {
	case 0:
		return p, nil // the platform reports "not found" with the path as given
	case 1:
		return found[0], nil
	default:
		names := make([]string, len(found))
		for i, f := range found {
			names[i] = filepath.Base(f)
		}
		return p, fmt.Errorf("more than one file matches %s: %s. Add the extension to pick one", filepath.Base(p), strings.Join(names, ", "))
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// cleanPaths applies CleanPath to a post's media and thumbnail.
func cleanPaths(p *platform.Post) []platform.Problem {
	var ps []platform.Problem
	var err error
	if p.MediaPath, err = CleanPath(p.MediaPath, VideoExts); err != nil {
		ps = append(ps, platform.Problem{Field: "media", Message: "Video file: " + err.Error(), Blocking: true})
	}
	if p.Thumbnail, err = CleanPath(p.Thumbnail, ImageExts); err != nil {
		ps = append(ps, platform.Problem{Field: "thumbnail", Message: "Thumbnail: " + err.Error(), Blocking: true})
	}
	return ps
}

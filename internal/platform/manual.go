package platform

import (
	"path/filepath"
	"strings"
)

// KitFile is one file the person attaches by hand.
type KitFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Role string `json:"role"` // "video", "image", "thumbnail"
}

// Kit is everything a person needs to make a post by hand on a manual
// platform (X, TikTok): ready-to-paste text, the files to attach, where to
// go, and what to tick on the platform's own form.
type Kit struct {
	Text      string    `json:"text"`       // caption plus hashtags, ready to paste
	Count     int       `json:"count"`      // the platform's own count of Text
	Limit     int       `json:"limit"`      // 0 = no limit
	Files     []KitFile `json:"files"`      // in the order to attach them
	OpenURL   string    `json:"open_url"`   // the platform's compose or upload page
	OpenLabel string    `json:"open_label"` // "Open X"
	Checklist []string  `json:"checklist"`  // settings and last steps, in order
	Warnings  []string  `json:"warnings,omitempty"`
}

// ManualHelper is implemented by manual platforms. antro never posts for
// them; it validates the post, prepares the kit and reminds the person.
type ManualHelper interface {
	ValidateManual(p Post) []Problem
	PrepareManual(p Post) Kit
}

// ComposeText joins a caption and hashtags the way a person would paste them:
// the caption, a blank line, then the hashtags that the caption does not
// already contain.
func ComposeText(caption string, tags []string) string {
	caption = strings.TrimSpace(caption)
	lower := strings.ToLower(caption)
	var add []string
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimLeft(strings.TrimSpace(t), "#")
		t = strings.Join(strings.Fields(t), "")
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		if strings.Contains(lower, "#"+strings.ToLower(t)) {
			continue
		}
		add = append(add, "#"+t)
	}
	switch {
	case len(add) == 0:
		return caption
	case caption == "":
		return strings.Join(add, " ")
	}
	return caption + "\n\n" + strings.Join(add, " ")
}

// KitFiles lists a post's media in attach order: the main file, or the
// slides of a carousel.
func KitFiles(p Post) []KitFile {
	var out []KitFile
	add := func(m MediaFile) {
		role := "image"
		if m.Video {
			role = "video"
		}
		out = append(out, KitFile{Path: m.Path, Name: filepath.Base(m.Path), Role: role})
	}
	if p.Format == Carousel {
		for _, s := range p.Slides {
			add(s)
		}
		return out
	}
	if p.MediaPath != "" {
		add(p.Main)
	}
	return out
}

// FieldBool reads a bool target field; ok is false if it was never set.
func FieldBool(p Post, key string) (v, ok bool) {
	b, ok := p.Fields[key].(bool)
	return b, ok
}

// FieldString reads a text target field, or def when empty.
func FieldString(p Post, key, def string) string {
	if s, ok := p.Fields[key].(string); ok && s != "" {
		return s
	}
	return def
}

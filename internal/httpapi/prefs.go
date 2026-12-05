package httpapi

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/store"
)

// Preference keys in the settings table.
const (
	keyPlatforms       = "prefs.platforms"        // csv of platform ids the person uses; unset = not asked yet
	keyGooglePublished = "prefs.google_published" // "1" = the Google app is published (sign-ins do not expire after 7 days)
)

// DefaultPlatforms is what a person who has not chosen yet is assumed to use.
// Instagram and Facebook are optional extras for now.
var DefaultPlatforms = []string{"youtube", "x", "tiktok"}

// Prefs is what the person told antro about how they use it.
type Prefs struct {
	Platforms       []string `json:"platforms"`        // platform ids in use
	Chosen          bool     `json:"chosen"`           // false until the first-run picker was answered
	GooglePublished bool     `json:"google_published"` // the Google app is published
}

// LoadPrefs reads the preferences, with defaults for anything not set.
func LoadPrefs(ctx context.Context, st store.Store) Prefs {
	p := Prefs{Platforms: append([]string(nil), DefaultPlatforms...)}
	if v, ok, _ := st.Settings().Get(ctx, keyPlatforms); ok {
		p.Chosen = true
		p.Platforms = nil
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" {
				p.Platforms = append(p.Platforms, id)
			}
		}
	}
	if v, ok, _ := st.Settings().Get(ctx, keyGooglePublished); ok && v == "1" {
		p.GooglePublished = true
	}
	return p
}

// Uses reports whether the person uses a platform.
func (p Prefs) Uses(id string) bool {
	for _, x := range p.Platforms {
		if x == id {
			return true
		}
	}
	return false
}

var knownPlatforms = map[string]bool{"youtube": true, "x": true, "tiktok": true, "instagram": true, "facebook": true}

func (d Deps) getPrefs(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, 200, LoadPrefs(r.Context(), d.Store))
}

func (d Deps) putPrefs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Platforms       *[]string `json:"platforms"`
		GooglePublished *bool     `json:"google_published"`
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	ctx := r.Context()
	if in.Platforms != nil {
		seen := map[string]bool{}
		var ids []string
		for _, id := range *in.Platforms {
			if !knownPlatforms[id] {
				WriteError(w, 422, "invalid", "unknown platform "+id)
				return
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		if err := d.Store.Settings().Set(ctx, keyPlatforms, strings.Join(ids, ",")); err != nil {
			d.fail(w, err)
			return
		}
	}
	if in.GooglePublished != nil {
		v := "0"
		if *in.GooglePublished {
			v = "1"
		}
		if err := d.Store.Settings().Set(ctx, keyGooglePublished, v); err != nil {
			d.fail(w, err)
			return
		}
	}
	WriteJSON(w, 200, LoadPrefs(ctx, d.Store))
}

// FoundFile is a platform app file antro found on its own (e.g. in Downloads).
type FoundFile struct {
	Name string `json:"name"`
	Raw  []byte `json:"-"`
}

func (d Deps) appByName(w http.ResponseWriter, name string) *AppDef {
	for i := range d.Apps {
		if d.Apps[i].Name == name {
			return &d.Apps[i]
		}
	}
	WriteError(w, 404, "not_found", "no such platform app")
	return nil
}

// foundApp says whether a usable app file is lying around (never its content).
func (d Deps) foundApp(w http.ResponseWriter, r *http.Request) {
	def := d.appByName(w, r.PathValue("name"))
	if def == nil {
		return
	}
	if def.Find != nil {
		if f, ok := def.Find(); ok {
			WriteJSON(w, 200, map[string]any{"found": true, "name": f.Name})
			return
		}
	}
	WriteJSON(w, 200, map[string]any{"found": false})
}

// useFoundApp saves the file foundApp described.
func (d Deps) useFoundApp(w http.ResponseWriter, r *http.Request) {
	def := d.appByName(w, r.PathValue("name"))
	if def == nil {
		return
	}
	if def.Find == nil {
		WriteError(w, 404, "not_found", "nothing to find for this app")
		return
	}
	f, ok := def.Find()
	if !ok {
		WriteError(w, 404, "not_found", "that file is gone; download the client JSON again")
		return
	}
	if err := d.Accounts.SetAppSecret(r.Context(), def.Name, f.Raw, def.Check); err != nil {
		WriteError(w, 422, "invalid_app", err.Error())
		return
	}
	WriteJSON(w, 200, map[string]any{"name": def.Name, "configured": true, "from": f.Name})
}

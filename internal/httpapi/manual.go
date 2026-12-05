package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Revealer opens the folder of a file with the file selected (Explorer on
// Windows). The app implements it; nil leaves the endpoint out.
type Revealer interface {
	Reveal(path string) error
}

// KitView is one post of a manual platform with everything needed to make it.
type KitView struct {
	Post      PostView           `json:"post"`
	ItemTitle string             `json:"item_title"`
	BrandName string             `json:"brand_name"`
	BrandID   string             `json:"brand_id"`
	Kit       platform.Kit       `json:"kit"`
	Due       bool               `json:"due"`
	Reminded  *time.Time         `json:"reminded_at,omitempty"`
	Stats     map[string]float64 `json:"stats,omitempty"`
}

func (d Deps) mountManual(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/manual", d.manualQueue)
	mux.HandleFunc("GET /api/v1/posts/{id}/kit", d.postKit)
	mux.HandleFunc("GET /api/v1/posts/{id}/kit/files/{n}", d.kitFile)
	mux.HandleFunc("POST /api/v1/posts/{id}/posted", personOnly(d.markPosted))
	mux.HandleFunc("POST /api/v1/posts/{id}/reopen", personOnly(d.reopenPost))
	if _, ok := d.System.(Revealer); ok {
		mux.HandleFunc("POST /api/v1/posts/{id}/reveal", personOnly(d.revealFile))
	}
}

func (d Deps) kitView(r *http.Request, e posts.ManualEntry) KitView {
	t := e.Target
	v := KitView{Post: postView(r.Context(), d.Platforms, d.Posts, t.Account, t.Post, false), ItemTitle: t.Item.Title,
		BrandID: t.Account.BrandID, Kit: e.Kit, Due: e.Due, Reminded: t.Post.RemindedAt}
	if b, err := d.Store.Brands().Get(r.Context(), t.Account.BrandID); err == nil {
		v.BrandName = b.Name
	}
	if s := posts.ManualStats(t.Post); len(s) > 0 {
		v.Stats = s
	}
	return v
}

func (d Deps) manualQueue(w http.ResponseWriter, r *http.Request) {
	waiting, logged, err := d.Posts.ManualQueue(r.Context(), 15)
	if err != nil {
		d.fail(w, err)
		return
	}
	out := map[string]any{"now": d.Clock.Now(), "waiting": []KitView{}, "logged": []KitView{}}
	var wv, lv []KitView
	for _, e := range waiting {
		wv = append(wv, d.kitView(r, e))
	}
	for _, e := range logged {
		lv = append(lv, d.kitView(r, e))
	}
	if wv != nil {
		out["waiting"] = wv
	}
	if lv != nil {
		out["logged"] = lv
	}
	WriteJSON(w, 200, out)
}

func (d Deps) postKit(w http.ResponseWriter, r *http.Request) {
	e, err := d.Posts.Kit(r.Context(), r.PathValue("id"))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, d.kitView(r, e))
}

// kitFile serves one file of a kit so the Manual queue can show a thumbnail.
// Only files that belong to the post can be asked for (KitFilePath checks).
func (d Deps) kitFile(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		WriteError(w, 400, "bad_request", "file number must be a number")
		return
	}
	path, err := d.Posts.KitFilePath(r.Context(), r.PathValue("id"), n)
	if err != nil {
		d.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeFile(w, r, path)
}

func (d Deps) markPosted(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Link  string             `json:"link"`
		Stats map[string]float64 `json:"stats"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			WriteError(w, 400, "bad_request", err.Error())
			return
		}
	}
	if _, err := d.Posts.MarkPosted(r.Context(), r.PathValue("id"), posts.LoggedPost{Link: in.Link, Stats: in.Stats}, actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	d.postKit(w, r)
}

func (d Deps) reopenPost(w http.ResponseWriter, r *http.Request) {
	if _, err := d.Posts.Reopen(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	d.postKit(w, r)
}

func (d Deps) revealFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Index int `json:"index"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			WriteError(w, 400, "bad_request", err.Error())
			return
		}
	}
	path, err := d.Posts.KitFilePath(r.Context(), r.PathValue("id"), in.Index)
	if err != nil {
		d.fail(w, err)
		return
	}
	if err := d.System.(Revealer).Reveal(path); err != nil {
		WriteError(w, 500, "reveal_failed", "couldn't open the folder: "+err.Error())
		return
	}
	WriteJSON(w, 200, map[string]string{"path": path})
}

func (d Deps) addManualAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Platform    string `json:"platform"`
		BrandID     string `json:"brand_id"`
		Handle      string `json:"handle"`
		DisplayName string `json:"display_name"`
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	a, err := d.Accounts.AddManual(r.Context(), in.Platform, in.BrandID, in.Handle, in.DisplayName)
	if err != nil {
		WriteError(w, 422, "invalid_account", err.Error())
		return
	}
	WriteJSON(w, 200, accountJSON(a))
}

func accountJSON(a store.Account) map[string]any {
	return map[string]any{"id": a.ID, "brand_id": a.BrandID, "platform": a.Platform, "handle": a.Handle, "display_name": a.DisplayName, "status": a.Status, "mode": a.Mode}
}

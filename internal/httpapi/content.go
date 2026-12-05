package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/content"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// ContentService is what the content endpoints need (content.Service).
type ContentService interface {
	Create(ctx context.Context, in content.NewItem, actor string) (store.ContentItem, error)
	Update(ctx context.Context, itemID string, p content.ItemPatch, actor string) (store.ContentItem, error)
	Delete(ctx context.Context, itemID, actor string) error
	AddMedia(ctx context.Context, itemID string, in content.MediaIn, actor string) (store.Media, error)
	RemoveSlide(ctx context.Context, mediaID, actor string) (string, error)
	Get(ctx context.Context, itemID string) (content.View, error)
	List(ctx context.Context, f store.ContentFilter) ([]content.View, error)
}

// PostsService is what the post endpoints need (posts.Service).
type PostsService interface {
	Create(ctx context.Context, itemID, accountID string, f posts.DraftFields, actor string) (store.Post, error)
	Update(ctx context.Context, postID string, f posts.DraftFields, actor string) (store.Post, error)
	Delete(ctx context.Context, postID, actor string) error
	Problems(ctx context.Context, p store.Post) ([]platform.Problem, error)
	Target(ctx context.Context, p store.Post) (posts.Target, error)
	Plan(t posts.Target) string
	Confirm(ctx context.Context, itemID string, postIDs []string, actor string) ([]posts.ConfirmResult, error)
	Cancel(ctx context.Context, postID, actor string) (store.Post, error)
	Retry(ctx context.Context, postID, actor string) (store.Post, error)
	Unconfirm(ctx context.Context, postID, actor string) (store.Post, error)
	Push(ctx context.Context, postID, actor string) (store.Post, error)
	Events(ctx context.Context, postID string) ([]store.PostEvent, error)
	Progress(postID string) (sent, total int64, ok bool)
	Paused(ctx context.Context) bool
	Submit(ctx context.Context, postID, rationale, actor string) (posts.SubmitResult, error)
	Withdraw(ctx context.Context, postID, actor string) (store.Post, error)
	Approve(ctx context.Context, postID, actor string) (store.Post, error)
	Veto(ctx context.Context, postID, note, actor string) (store.Post, error)
	Feedback(ctx context.Context, agent string, limit int) ([]posts.Feedback, error)
	Kit(ctx context.Context, postID string) (posts.ManualEntry, error)
	ManualQueue(ctx context.Context, loggedLimit int) (waiting, logged []posts.ManualEntry, err error)
	MarkPosted(ctx context.Context, postID string, in posts.LoggedPost, actor string) (store.Post, error)
	Reopen(ctx context.Context, postID, actor string) (store.Post, error)
	KitFilePath(ctx context.Context, postID string, i int) (string, error)
}

func (d Deps) mountContent(mux *http.ServeMux) {
	if d.Content == nil || d.Posts == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/content", d.listContent)
	mux.HandleFunc("POST /api/v1/content", d.createContent)
	mux.HandleFunc("GET /api/v1/content/{id}", d.getContent)
	mux.HandleFunc("PATCH /api/v1/content/{id}", d.patchContent)
	mux.HandleFunc("DELETE /api/v1/content/{id}", d.deleteContent) // person only
	mux.HandleFunc("POST /api/v1/content/{id}/media", d.addMedia)
	mux.HandleFunc("POST /api/v1/content/{id}/posts", d.addPosts)
	mux.HandleFunc("POST /api/v1/content/{id}/confirm", d.confirm) // person only
	mux.HandleFunc("GET /api/v1/posts", d.listPosts)
	mux.HandleFunc("GET /api/v1/posts/{id}", d.getPost)
	mux.HandleFunc("PATCH /api/v1/posts/{id}", d.patchPost)
	mux.HandleFunc("DELETE /api/v1/posts/{id}", d.deletePost)
	mux.HandleFunc("POST /api/v1/posts/{id}/validate", d.validatePost)
	mux.HandleFunc("GET /api/v1/posts/{id}/events", d.postEvents)
	d.mountManual(mux)
	mux.HandleFunc("POST /api/v1/posts/{id}/{action}", d.postAction) // cancel, retry, unconfirm, push: person only
	mux.HandleFunc("GET /api/v1/media/{id}/file", d.mediaFile)
	mux.HandleFunc("DELETE /api/v1/media/{id}", personOnly(d.dropSlide))
}

// ---- views

// MediaView is a media file as the API shows it.
type MediaView struct {
	ID         string `json:"id"`
	Role       string `json:"role"`
	Filename   string `json:"filename"`
	Bytes      int64  `json:"bytes"`
	Mime       string `json:"mime"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	URL        string `json:"url"`
}

// PostView is a post as the API shows it.
type PostView struct {
	ID             string             `json:"id"`
	ItemID         string             `json:"item_id"`
	AccountID      string             `json:"account_id"`
	AccountName    string             `json:"account_name"`
	AccountHandle  string             `json:"account_handle"`
	AccountStatus  string             `json:"account_status"`
	BrandID        string             `json:"brand_id"`
	Platform       string             `json:"platform"`
	PlatformName   string             `json:"platform_name"`
	State          string             `json:"state"`
	StateLabel     string             `json:"state_label"`
	ScheduleMode   string             `json:"schedule_mode"`
	ReleaseAt      *time.Time         `json:"release_at"`
	Title          string             `json:"title"`
	Caption        string             `json:"caption"`
	Settings       map[string]any     `json:"settings"`
	PlatformPostID string             `json:"platform_post_id,omitempty"`
	Permalink      string             `json:"permalink,omitempty"`
	RemoteState    string             `json:"remote_state,omitempty"`
	Error          string             `json:"error,omitempty"`
	Attempts       int                `json:"attempts,omitempty"`
	NextAttemptAt  *time.Time         `json:"next_attempt_at,omitempty"`
	ConfirmedAt    *time.Time         `json:"confirmed_at,omitempty"`
	PublishedAt    *time.Time         `json:"published_at,omitempty"`
	CreatedBy      string             `json:"created_by"`
	UpdatedAt      time.Time          `json:"updated_at"`
	Progress       *Progress          `json:"progress,omitempty"`
	Problems       []platform.Problem `json:"problems,omitempty"`
	Plan           string             `json:"plan,omitempty"`
	SubmittedBy    string             `json:"submitted_by,omitempty"`
	SubmittedAt    *time.Time         `json:"submitted_at,omitempty"`
	AutoApproveAt  *time.Time         `json:"auto_approve_at,omitempty"`
	Rationale      string             `json:"rationale,omitempty"`
	VetoNote       string             `json:"veto_note,omitempty"`
}

// Progress is how far an upload is.
type Progress struct {
	Sent  int64 `json:"sent"`
	Total int64 `json:"total"`
}

// ItemView is a content item as the API shows it.
type ItemView struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Tags        []string    `json:"tags"`
	BrandID     string      `json:"brand_id"`
	Notes       string      `json:"notes"`
	CreatedBy   string      `json:"created_by"`
	SourceRef   string      `json:"source_ref,omitempty"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
	Media       []MediaView `json:"media"`
	Posts       []PostView  `json:"posts"`
}

// ContentViews builds API views (shared with the dashboard). detail adds
// each post's problems and plan, which checks files and is slower.
func ContentViews(ctx context.Context, st store.Store, reg *platform.Registry, ps PostsService, list []content.View, detail bool) []ItemView {
	accts := map[string]store.Account{}
	if all, err := st.Accounts().List(ctx); err == nil {
		for _, a := range all {
			accts[a.ID] = a
		}
	}
	out := make([]ItemView, 0, len(list))
	for _, v := range list {
		iv := ItemView{ID: v.ID, Kind: v.Kind, Title: v.Title, Description: v.Description, Tags: v.Tags, BrandID: v.BrandID, Notes: v.Notes,
			CreatedBy: v.CreatedBy, SourceRef: v.SourceRef, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, Media: []MediaView{}, Posts: []PostView{}}
		for _, m := range v.Media {
			iv.Media = append(iv.Media, MediaView{ID: m.ID, Role: m.Role, Filename: m.Filename, Bytes: m.Bytes, Mime: m.Mime,
				Width: m.Width, Height: m.Height, DurationMS: m.DurationMS, URL: "/api/v1/media/" + m.ID + "/file"})
		}
		for _, p := range v.Posts {
			iv.Posts = append(iv.Posts, postView(ctx, reg, ps, accts[p.AccountID], p, detail))
		}
		out = append(out, iv)
	}
	return out
}

func postView(ctx context.Context, reg *platform.Registry, ps PostsService, a store.Account, p store.Post, detail bool) PostView {
	pv := PostView{ID: p.ID, ItemID: p.ItemID, AccountID: p.AccountID, AccountName: a.DisplayName, AccountHandle: a.Handle, AccountStatus: a.Status,
		BrandID: a.BrandID, Platform: a.Platform, PlatformName: a.Platform, State: p.State, StateLabel: posts.Labels[p.State],
		ScheduleMode: p.ScheduleMode, ReleaseAt: p.ReleaseAt, Title: p.Title, Caption: p.Caption, Settings: p.Settings,
		PlatformPostID: p.PlatformPostID, Permalink: p.Permalink, RemoteState: p.RemoteState, Error: p.Error, Attempts: p.Attempts,
		NextAttemptAt: p.NextAttemptAt, ConfirmedAt: p.ConfirmedAt, PublishedAt: p.PublishedAt, CreatedBy: p.CreatedBy, UpdatedAt: p.UpdatedAt,
		SubmittedBy: p.SubmittedBy, SubmittedAt: p.SubmittedAt, AutoApproveAt: p.AutoApproveAt, Rationale: p.Rationale, VetoNote: p.VetoNote}
	if pl, ok := reg.Get(a.Platform); ok {
		pv.PlatformName = pl.Capabilities().Name
	}
	if sent, total, ok := ps.Progress(p.ID); ok {
		pv.Progress = &Progress{Sent: sent, Total: total}
	}
	if detail {
		if !posts.Uploaded(p.State) && p.State != posts.Uploading {
			pv.Problems, _ = ps.Problems(ctx, p)
		}
		if t, err := ps.Target(ctx, p); err == nil {
			pv.Plan = ps.Plan(t)
		}
	}
	return pv
}

func (d Deps) itemView(ctx context.Context, id string) (ItemView, error) {
	v, err := d.Content.Get(ctx, id)
	if err != nil {
		return ItemView{}, err
	}
	return ContentViews(ctx, d.Store, d.Platforms, d.Posts, []content.View{v}, true)[0], nil
}

// ---- handlers

func (d Deps) listContent(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.ContentFilter{Kind: q.Get("kind"), BrandID: q.Get("brand"), Query: q.Get("q"), SourceRef: q.Get("source_ref"), Limit: 500}
	list, err := d.Content.List(r.Context(), f)
	if err != nil {
		d.fail(w, err)
		return
	}
	views := ContentViews(r.Context(), d.Store, d.Platforms, d.Posts, list, false)
	if st := q.Get("state"); st != "" {
		kept := views[:0]
		for _, v := range views {
			for _, p := range v.Posts {
				if p.State == st {
					kept = append(kept, v)
					break
				}
			}
		}
		views = kept
	}
	WriteJSON(w, 200, map[string]any{"content": views})
}

// PostFields is the editable part of a post in requests.
type PostFields struct {
	AccountID string          `json:"account_id,omitempty"`
	Title     *string         `json:"title,omitempty"`
	Caption   *string         `json:"caption,omitempty"`
	Settings  map[string]any  `json:"settings,omitempty"`
	ReleaseAt json.RawMessage `json:"release_at,omitempty"` // RFC 3339, "2026-12-24T18:00" in antro's time zone, or "" / null = on Confirm
}

func (d Deps) draftFields(in PostFields) (posts.DraftFields, error) {
	f := posts.DraftFields{Title: in.Title, Caption: in.Caption, Settings: in.Settings}
	if len(in.ReleaseAt) > 0 {
		var s *string
		if err := json.Unmarshal(in.ReleaseAt, &s); err != nil {
			return f, errors.New("release_at must be a string")
		}
		var t *time.Time
		if s != nil {
			var err error
			if t, err = d.parseTime(*s); err != nil {
				return f, err
			}
		}
		f.ReleaseAt = &t
	}
	return f, nil
}

// CreateContentRequest is the body of POST /content: an item with its media
// and target accounts in one call.
type CreateContentRequest struct {
	Kind        string            `json:"kind"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	BrandID     string            `json:"brand_id"`
	Notes       string            `json:"notes"`
	SourceRef   string            `json:"source_ref"`
	Media       []content.MediaIn `json:"media"`
	Posts       []PostFields      `json:"posts"`
}

func (d Deps) createContent(w http.ResponseWriter, r *http.Request) {
	var in CreateContentRequest
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	ni := content.NewItem{Kind: in.Kind, Title: in.Title, Description: in.Description, Tags: in.Tags, BrandID: in.BrandID,
		Notes: in.Notes, SourceRef: in.SourceRef, Media: in.Media}
	for _, p := range in.Posts {
		f, err := d.draftFields(p)
		if err != nil {
			WriteError(w, 400, "bad_request", err.Error())
			return
		}
		ni.Posts = append(ni.Posts, content.PostIn{AccountID: p.AccountID, Fields: f})
	}
	c, err := d.Content.Create(r.Context(), ni, actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	v, err := d.itemView(r.Context(), c.ID)
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 201, v)
}

func (d Deps) getContent(w http.ResponseWriter, r *http.Request) {
	v, err := d.itemView(r.Context(), r.PathValue("id"))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, v)
}

func (d Deps) patchContent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind        *string   `json:"kind"`
		Title       *string   `json:"title"`
		Description *string   `json:"description"`
		Tags        *[]string `json:"tags"`
		BrandID     *string   `json:"brand_id"`
		Notes       *string   `json:"notes"`
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	_, err := d.Content.Update(r.Context(), r.PathValue("id"), content.ItemPatch{Kind: in.Kind, Title: in.Title, Description: in.Description,
		Tags: in.Tags, BrandID: in.BrandID, Notes: in.Notes}, actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	d.getContent(w, r)
}

func (d Deps) deleteContent(w http.ResponseWriter, r *http.Request) {
	if err := d.Content.Delete(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"deleted": true})
}

func (d Deps) dropSlide(w http.ResponseWriter, r *http.Request) {
	if _, err := d.Content.RemoveSlide(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"done": true})
}

func (d Deps) addMedia(w http.ResponseWriter, r *http.Request) {
	var in content.MediaIn
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	if _, err := d.Content.AddMedia(r.Context(), r.PathValue("id"), in, actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	d.getContent(w, r)
}

func (d Deps) addPosts(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Posts []PostFields `json:"posts"`
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	for _, p := range in.Posts {
		f, err := d.draftFields(p)
		if err != nil {
			WriteError(w, 400, "bad_request", err.Error())
			return
		}
		if _, err := d.Posts.Create(r.Context(), r.PathValue("id"), p.AccountID, f, actorOf(r)); err != nil {
			d.fail(w, err)
			return
		}
	}
	d.getContent(w, r)
}

func (d Deps) confirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PostIDs []string `json:"post_ids"`
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	res, err := d.Posts.Confirm(r.Context(), r.PathValue("id"), in.PostIDs, actorOf(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"results": res})
}

func (d Deps) listPosts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.PostFilter{ItemID: q.Get("item"), AccountID: q.Get("account"), Limit: 1000}
	if s := q.Get("state"); s != "" {
		f.States = strings.Split(s, ",")
	}
	var err error
	for key, dst := range map[string]**time.Time{"from": &f.From, "to": &f.To} {
		if s := q.Get(key); s != "" {
			if *dst, err = d.parseTime(s); err != nil {
				WriteError(w, 400, "bad_request", key+": "+err.Error())
				return
			}
		}
	}
	list, err := d.Store.Posts().List(r.Context(), f)
	if err != nil {
		d.fail(w, err)
		return
	}
	accts := map[string]store.Account{}
	if all, err := d.Store.Accounts().List(r.Context()); err == nil {
		for _, a := range all {
			accts[a.ID] = a
		}
	}
	out := make([]PostView, 0, len(list))
	for _, p := range list {
		out = append(out, postView(r.Context(), d.Platforms, d.Posts, accts[p.AccountID], p, false))
	}
	WriteJSON(w, 200, map[string]any{"posts": out})
}

func (d Deps) onePost(ctx context.Context, id string) (PostView, error) {
	p, err := d.Store.Posts().Get(ctx, id)
	if err != nil {
		return PostView{}, err
	}
	a, _ := d.Store.Accounts().Get(ctx, p.AccountID)
	return postView(ctx, d.Platforms, d.Posts, a, p, true), nil
}

func (d Deps) getPost(w http.ResponseWriter, r *http.Request) {
	v, err := d.onePost(r.Context(), r.PathValue("id"))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, v)
}

func (d Deps) patchPost(w http.ResponseWriter, r *http.Request) {
	var in PostFields
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	f, err := d.draftFields(in)
	if err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	if _, err := d.Posts.Update(r.Context(), r.PathValue("id"), f, actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	d.getPost(w, r)
}

func (d Deps) deletePost(w http.ResponseWriter, r *http.Request) {
	if err := d.Posts.Delete(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"deleted": true})
}

func (d Deps) validatePost(w http.ResponseWriter, r *http.Request) {
	v, err := d.onePost(r.Context(), r.PathValue("id"))
	if err != nil {
		d.fail(w, err)
		return
	}
	if v.Problems == nil {
		v.Problems = []platform.Problem{}
	}
	WriteJSON(w, 200, map[string]any{"problems": v.Problems, "plan": v.Plan, "ok": !platform.HasProblems(v.Problems)})
}

// EventView is a timeline line.
type EventView struct {
	At         time.Time `json:"at"`
	From       string    `json:"from"`
	State      string    `json:"state"`
	StateLabel string    `json:"state_label"`
	Actor      string    `json:"actor"`
	Message    string    `json:"message"`
}

func (d Deps) postEvents(w http.ResponseWriter, r *http.Request) {
	list, err := d.Posts.Events(r.Context(), r.PathValue("id"))
	if err != nil {
		d.fail(w, err)
		return
	}
	out := make([]EventView, 0, len(list))
	for _, e := range list {
		out = append(out, EventView{At: e.At, From: e.FromState, State: e.State, StateLabel: posts.Labels[e.State], Actor: e.Actor, Message: e.Message})
	}
	WriteJSON(w, 200, map[string]any{"events": out})
}

func (d Deps) postAction(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	var err error
	switch r.PathValue("action") {
	case "cancel":
		_, err = d.Posts.Cancel(ctx, id, actorOf(r))
	case "retry":
		_, err = d.Posts.Retry(ctx, id, actorOf(r))
	case "unconfirm":
		_, err = d.Posts.Unconfirm(ctx, id, actorOf(r))
	case "push":
		_, err = d.Posts.Push(ctx, id, actorOf(r))
	default:
		WriteError(w, 404, "not_found", "no such action")
		return
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	d.getPost(w, r)
}

func (d Deps) mediaFile(w http.ResponseWriter, r *http.Request) {
	m, err := d.Store.Media().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		d.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", m.Mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, m.Path)
}

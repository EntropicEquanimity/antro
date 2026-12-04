package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/quota"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/uploads"
)

// AccountsService is what the accounts endpoints need (accounts.Service).
type AccountsService interface {
	StartConnect(ctx context.Context, platformID, brandID string) (string, error)
	FinishConnect(ctx context.Context, state, code string) ([]store.Account, error)
	Sync(ctx context.Context, accountID string) error
	Disconnect(ctx context.Context, accountID string) error
	SetAppSecret(ctx context.Context, name string, raw []byte, check func([]byte) error) error
	HasAppSecret(ctx context.Context, name string) bool
}

// UploadsService is what the upload endpoints need (uploads.Runner).
type UploadsService interface {
	Start(ctx context.Context, accountID string, p platform.Post) (uploads.Job, error)
	Get(id string) uploads.Job
	List() []uploads.Job
}

// BrandsService creates and edits brands (brands.Service).
type BrandsService interface {
	Create(ctx context.Context, name, color string) (store.Brand, error)
	Update(ctx context.Context, brandID, name, color string) (store.Brand, error)
}

// QuotaReporter reports API quota (quota.Meter).
type QuotaReporter interface {
	Report(ctx context.Context) ([]quota.Usage, error)
}

// AppDef describes a platform app the person sets up once (e.g. the Google OAuth client).
type AppDef struct {
	Name      string             `json:"name"`  // secret name
	Label     string             `json:"label"` // "Google (YouTube)"
	Platforms []string           `json:"platforms"`
	Check     func([]byte) error `json:"-"`
}

// AccountView is an account as the API shows it.
type AccountView struct {
	store.Account
	PlatformName string             `json:"platform_name"`
	Stats        map[string]float64 `json:"stats"`
}

func (d Deps) mountAccounts(mux *http.ServeMux) {
	if d.Accounts == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/brands", d.listBrands)
	if d.Brands != nil {
		mux.HandleFunc("POST /api/v1/brands", d.createBrand)
		mux.HandleFunc("PATCH /api/v1/brands/{id}", d.updateBrand)
	}
	mux.HandleFunc("GET /api/v1/platforms", d.listPlatforms)
	mux.HandleFunc("GET /api/v1/accounts", d.listAccounts)
	mux.HandleFunc("GET /api/v1/accounts/{id}", d.getAccount)
	mux.HandleFunc("POST /api/v1/accounts/connect", d.connectAccount)
	mux.HandleFunc("POST /api/v1/accounts/{id}/sync", d.syncAccount)
	mux.HandleFunc("DELETE /api/v1/accounts/{id}", d.deleteAccount)
	mux.HandleFunc("GET /api/v1/platform-apps", d.listApps)
	mux.HandleFunc("PUT /api/v1/platform-apps/{name}", d.putApp)
	mux.HandleFunc("GET /api/v1/usage", d.usage)
	mux.HandleFunc("GET /oauth/{provider}/callback", d.oauthCallback)
	if d.Uploads != nil {
		mux.HandleFunc("POST /api/v1/accounts/{id}/uploads", d.startUpload)
		mux.HandleFunc("GET /api/v1/uploads", func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, 200, map[string]any{"uploads": d.Uploads.List()})
		})
		mux.HandleFunc("GET /api/v1/uploads/{id}", d.getUpload)
	}
}

// ListAccountViews returns accounts with their latest stats (shared with the dashboard).
func ListAccountViews(ctx context.Context, st store.Store, reg *platform.Registry) ([]AccountView, error) {
	list, err := st.Accounts().List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AccountView, 0, len(list))
	for _, a := range list {
		v := AccountView{Account: a, PlatformName: a.Platform, Stats: map[string]float64{}}
		if p, ok := reg.Get(a.Platform); ok {
			v.PlatformName = p.Capabilities().Name
		}
		if latest, err := st.Stats().Latest(ctx, a.ID, ""); err == nil {
			for m, pt := range latest {
				v.Stats[m] = pt.Value
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (d Deps) listBrands(w http.ResponseWriter, r *http.Request) {
	b, err := d.Store.Brands().List(r.Context())
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"brands": b})
}

type brandInput struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

func (d Deps) createBrand(w http.ResponseWriter, r *http.Request) {
	var in brandInput
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	b, err := d.Brands.Create(r.Context(), in.Name, in.Color)
	if err != nil {
		d.brandError(w, err)
		return
	}
	WriteJSON(w, 201, b)
}

func (d Deps) updateBrand(w http.ResponseWriter, r *http.Request) {
	var in brandInput
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	b, err := d.Brands.Update(r.Context(), r.PathValue("id"), in.Name, in.Color)
	if err != nil {
		d.brandError(w, err)
		return
	}
	WriteJSON(w, 200, b)
}

// brandError reports validation problems as 422 (their text is safe to show).
func (d Deps) brandError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		d.fail(w, err)
		return
	}
	var v interface{ Unwrap() []error }
	if errors.As(err, &v) {
		msg := err.Error()
		if i := strings.LastIndex(msg, "\n"); i >= 0 {
			msg = msg[i+1:]
		}
		WriteError(w, 422, "invalid_brand", msg)
		return
	}
	d.fail(w, err)
}

func (d Deps) listPlatforms(w http.ResponseWriter, r *http.Request) {
	type pv struct {
		ID           string                `json:"id"`
		Mode         platform.Mode         `json:"mode"`
		Capabilities platform.Capabilities `json:"capabilities"`
		Connect      string                `json:"connect"` // oauth | manual
	}
	var out []pv
	for _, p := range d.Platforms.All() {
		c := "manual"
		if _, ok := p.(platform.OAuthConnector); ok {
			c = "oauth"
		}
		out = append(out, pv{p.ID(), p.Mode(), p.Capabilities(), c})
	}
	WriteJSON(w, 200, map[string]any{"platforms": out})
}

func (d Deps) listAccounts(w http.ResponseWriter, r *http.Request) {
	v, err := ListAccountViews(r.Context(), d.Store, d.Platforms)
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"accounts": v})
}

func (d Deps) getAccount(w http.ResponseWriter, r *http.Request) {
	all, err := ListAccountViews(r.Context(), d.Store, d.Platforms)
	if err != nil {
		d.fail(w, err)
		return
	}
	for _, a := range all {
		if a.ID == r.PathValue("id") {
			WriteJSON(w, 200, a)
			return
		}
	}
	WriteError(w, 404, "not_found", "no such account")
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (d Deps) connectAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Platform string `json:"platform"`
		BrandID  string `json:"brand_id"`
	}
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	u, err := d.Accounts.StartConnect(r.Context(), in.Platform, in.BrandID)
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]string{"auth_url": u})
}

func (d Deps) oauthCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back := func(key, msg string) {
		http.Redirect(w, r, "/accounts?"+url.Values{key: {msg}}.Encode(), http.StatusSeeOther)
	}
	if e := q.Get("error"); e != "" {
		msg := "Sign-in was cancelled."
		if e != "access_denied" {
			msg = "Sign-in failed: " + e
		}
		back("error", msg)
		return
	}
	accts, err := d.Accounts.FinishConnect(r.Context(), q.Get("state"), q.Get("code"))
	if err != nil {
		d.Log.Warn("connect failed", "provider", r.PathValue("provider"), "err", err)
		back("error", err.Error())
		return
	}
	names := make([]string, len(accts))
	for i, a := range accts {
		names[i] = a.DisplayName
	}
	back("connected", strings.Join(names, ", "))
}

func (d Deps) syncAccount(w http.ResponseWriter, r *http.Request) {
	if err := d.Accounts.Sync(r.Context(), r.PathValue("id")); err != nil {
		d.fail(w, err)
		return
	}
	d.getAccount(w, r)
}

func (d Deps) deleteAccount(w http.ResponseWriter, r *http.Request) {
	if err := d.Accounts.Disconnect(r.Context(), r.PathValue("id")); err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (d Deps) listApps(w http.ResponseWriter, r *http.Request) {
	type av struct {
		AppDef
		Configured bool `json:"configured"`
	}
	out := make([]av, 0, len(d.Apps))
	for _, a := range d.Apps {
		out = append(out, av{a, d.Accounts.HasAppSecret(r.Context(), a.Name)})
	}
	WriteJSON(w, 200, map[string]any{"apps": out})
}

func (d Deps) putApp(w http.ResponseWriter, r *http.Request) {
	var def *AppDef
	for i := range d.Apps {
		if d.Apps[i].Name == r.PathValue("name") {
			def = &d.Apps[i]
		}
	}
	if def == nil {
		WriteError(w, 404, "not_found", "no such platform app")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	if err := d.Accounts.SetAppSecret(r.Context(), def.Name, raw, def.Check); err != nil {
		WriteError(w, 422, "invalid_app", err.Error())
		return
	}
	WriteJSON(w, 200, map[string]any{"name": def.Name, "configured": true})
}

func (d Deps) usage(w http.ResponseWriter, r *http.Request) {
	if d.Quota == nil {
		WriteJSON(w, 200, map[string]any{"usage": []quota.Usage{}})
		return
	}
	u, err := d.Quota.Report(r.Context())
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, map[string]any{"usage": u})
}

// UploadRequest is the body of POST /accounts/{id}/uploads.
type UploadRequest struct {
	File        string         `json:"file"` // path on this PC
	Thumbnail   string         `json:"thumbnail"`
	Format      string         `json:"format"` // long | short
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Tags        []string       `json:"tags"`
	ReleaseAt   string         `json:"release_at"` // RFC 3339, or "2006-01-02T15:04" in antro's time zone; "" = now
	Fields      map[string]any `json:"fields"`
}

func (d Deps) parseTime(s string) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t, nil
	}
	loc := d.Location
	if loc == nil {
		loc = time.UTC
	}
	t, err := time.ParseInLocation("2006-01-02T15:04", s, loc)
	if err != nil {
		return nil, errors.New("release_at must look like 2026-12-24T18:00")
	}
	return &t, nil
}

func (d Deps) startUpload(w http.ResponseWriter, r *http.Request) {
	var in UploadRequest
	if err := readJSON(r, &in); err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	rel, err := d.parseTime(in.ReleaseAt)
	if err != nil {
		WriteError(w, 400, "bad_request", err.Error())
		return
	}
	if rel != nil && !rel.After(d.Clock.Now()) {
		WriteError(w, 422, "invalid_post", "The release time is in the past.")
		return
	}
	if in.Format == "" {
		in.Format = string(platform.Long)
	}
	clean := func(s string) string { return strings.Trim(strings.TrimSpace(s), `"`) } // "Copy as path" adds quotes
	p := platform.Post{Format: platform.Format(in.Format), Title: in.Title, Description: in.Description, Tags: in.Tags,
		MediaPath: clean(in.File), Thumbnail: clean(in.Thumbnail), ReleaseAt: rel, Fields: in.Fields}
	if p.Fields == nil {
		p.Fields = map[string]any{}
	}
	j, err := d.Uploads.Start(r.Context(), r.PathValue("id"), p)
	var inv *uploads.ErrInvalid
	if errors.As(err, &inv) {
		WriteJSON(w, 422, map[string]any{"error": map[string]any{"code": "invalid_post", "message": inv.Error(), "details": inv.Problems}})
		return
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 202, j)
}

func (d Deps) getUpload(w http.ResponseWriter, r *http.Request) {
	j := d.Uploads.Get(r.PathValue("id"))
	if j.ID == "" {
		WriteError(w, 404, "not_found", "no such upload")
		return
	}
	WriteJSON(w, 200, j)
}

// fail maps domain errors to HTTP errors.
func (d Deps) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		WriteError(w, 404, "not_found", err.Error())
	case errors.Is(err, platform.ErrNotConfigured):
		WriteError(w, 409, "app_not_configured", "Set up the platform app first (Accounts page, step 1).")
	case errors.Is(err, platform.ErrReauth):
		WriteError(w, 409, "needs_reauth", "This account needs to be connected again.")
	case errors.Is(err, quota.ErrExceeded):
		WriteError(w, 429, "quota_exceeded", err.Error())
	default:
		d.Log.Warn("api error", "err", err)
		WriteError(w, 500, "error", err.Error())
	}
}

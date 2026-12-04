package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/content"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
)

type tubePlatform struct{}

func (tubePlatform) ID() string          { return "tube" }
func (tubePlatform) Mode() platform.Mode { return platform.Auto }
func (tubePlatform) Capabilities() platform.Capabilities {
	return platform.Capabilities{Name: "Tube", Formats: map[platform.Format]string{platform.Long: "Video"}, Hold: platform.HoldPlatform, TitleLimit: 100,
		Fields: []platform.FieldSpec{{Key: "made_for_kids", Kind: "bool", Required: true}, {Key: "privacy", Kind: "choice", Default: "public"}}}
}
func (tubePlatform) Validate(_ context.Context, p platform.Post) []platform.Problem {
	if _, ok := p.Fields["made_for_kids"].(bool); !ok {
		return []platform.Problem{{Field: "made_for_kids", Message: "Choose made for kids.", Blocking: true}}
	}
	return nil
}
func (tubePlatform) Upload(context.Context, platform.Session, platform.Post, platform.Progress) (platform.Result, error) {
	return platform.Result{RemoteID: "v1"}, nil
}
func (tubePlatform) UpdateScheduled(context.Context, platform.Session, platform.Post) error {
	return nil
}
func (tubePlatform) CancelScheduled(context.Context, platform.Session, platform.Post) error {
	return nil
}

type okSessions struct{}

func (okSessions) Session(_ context.Context, id string) (platform.Session, store.Account, error) {
	return platform.Session{AccountID: id}, store.Account{}, nil
}
func (okSessions) Check(_ context.Context, _ string, err error) error { return err }

func TestContentEndpoints(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := sqlite.Open(ctx, filepath.Join(dir, "antro.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Accounts().Create(ctx, store.Account{ID: "acc1", BrandID: "brand-a", Platform: "tube", DisplayName: "Entro", Mode: "auto", Status: store.StatusConnected})
	reg := platform.NewRegistry()
	reg.Register(tubePlatform{})
	taipei, _ := time.LoadLocation("Asia/Taipei")
	clk := clock.NewFake(time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC))
	ps := posts.New(posts.Options{Store: st, Platforms: reg, Sessions: okSessions{}, Clock: clk, Location: taipei})
	media := filepath.Join(dir, "media")
	cs := content.New(content.Options{Store: st, Posts: ps, MediaDir: media, Clock: clk})
	d := Deps{Port: 7373, Store: st, Clock: clk, Platforms: reg, Content: cs, Posts: ps, Location: taipei, MediaDir: media}

	// A dropped file waiting in the incoming folder, and a file elsewhere on the PC.
	os.MkdirAll(filepath.Join(media, "incoming"), 0o700)
	dropped := filepath.Join(media, "incoming", "20261205-100000-devlog.mp4")
	os.WriteFile(dropped, []byte("video bytes"), 0o600)
	thumb := filepath.Join(dir, "thumb.png")
	os.WriteFile(thumb, []byte("png"), 0o600)

	body, _ := json.Marshal(map[string]any{
		"kind": "long", "title": " Devlog 14 ", "description": "Wall jumps", "tags": []string{"#gamedev", "unity", "Unity"}, "brand_id": "brand-a",
		"source_ref": "studio:p1",
		"media":      []map[string]string{{"path": dropped}, {"path": `"` + thumb + `"`, "role": "thumbnail"}},
		"posts":      []map[string]any{{"account_id": "acc1", "release_at": "2026-12-06T20:00"}},
	})
	w := call(d, "POST", "/api/v1/content", string(body))
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var item ItemView
	json.Unmarshal(w.Body.Bytes(), &item)
	if item.Title != "Devlog 14" || strings.Join(item.Tags, ",") != "gamedev,unity" || item.SourceRef != "studio:p1" || len(item.Media) != 2 || len(item.Posts) != 1 {
		t.Fatalf("item: %+v", item)
	}
	if _, err := os.Stat(dropped); !os.IsNotExist(err) {
		t.Fatal("a dropped file should be moved into the library")
	}
	if _, err := os.Stat(thumb); err != nil {
		t.Fatal("a file elsewhere on the PC must be left where it is")
	}
	var mainMedia MediaView
	for _, m := range item.Media {
		if m.Role == "main" {
			mainMedia = m
		}
	}
	if mainMedia.Filename != "devlog.mp4" || mainMedia.Mime != "video/mp4" {
		t.Fatalf("media: %+v", mainMedia)
	}
	p := item.Posts[0]
	if !p.ReleaseAt.Equal(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)) || p.ScheduleMode != "platform" || p.State != "draft" {
		t.Fatalf("post: %+v", p)
	}
	if len(p.Problems) != 1 || p.Problems[0].Field != "made_for_kids" {
		t.Fatalf("problems: %+v", p.Problems)
	}

	// Media is served for the preview.
	if w := call(d, "GET", mainMedia.URL, ""); w.Code != 200 || w.Body.String() != "video bytes" {
		t.Fatalf("media file: %d %q", w.Code, w.Body)
	}

	// Confirm refuses while a required field is missing, then succeeds.
	w = call(d, "POST", "/api/v1/content/"+item.ID+"/confirm", `{}`)
	if !strings.Contains(w.Body.String(), `"state":"draft"`) || !strings.Contains(w.Body.String(), "Choose made for kids") {
		t.Fatalf("confirm with problem: %s", w.Body)
	}
	if w := call(d, "PATCH", "/api/v1/posts/"+p.ID, `{"settings":{"made_for_kids":false},"title":"Devlog 14: wall jumps"}`); w.Code != 200 {
		t.Fatalf("patch post: %d %s", w.Code, w.Body)
	}
	w = call(d, "POST", "/api/v1/posts/"+p.ID+"/validate", "")
	if !strings.Contains(w.Body.String(), `"ok":true`) || !strings.Contains(w.Body.String(), "Sun 6 Dec 20:00 (Asia/Taipei)") {
		t.Fatalf("validate: %s", w.Body)
	}
	w = call(d, "POST", "/api/v1/content/"+item.ID+"/confirm", `{"post_ids":["`+p.ID+`"]}`)
	if !strings.Contains(w.Body.String(), `"state":"confirmed"`) {
		t.Fatalf("confirm: %s", w.Body)
	}
	// Confirmed posts can't be deleted with their item, or edited into another kind.
	if w := call(d, "DELETE", "/api/v1/content/"+item.ID, ""); w.Code != 409 {
		t.Fatalf("delete with confirmed post: %d", w.Code)
	}
	if w := call(d, "PATCH", "/api/v1/content/"+item.ID, `{"kind":"short"}`); w.Code != 409 {
		t.Fatalf("kind change after confirm: %d", w.Code)
	}
	if w := call(d, "POST", "/api/v1/posts/"+p.ID+"/unconfirm", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"draft"`) {
		t.Fatalf("unconfirm: %d %s", w.Code, w.Body)
	}
	if w := call(d, "GET", "/api/v1/posts/"+p.ID+"/events", ""); !strings.Contains(w.Body.String(), "back to draft") {
		t.Fatalf("events: %s", w.Body)
	}

	// Lists and filters.
	if w := call(d, "GET", "/api/v1/content?source_ref=studio:p1", ""); !strings.Contains(w.Body.String(), item.ID) {
		t.Fatalf("list by source: %s", w.Body)
	}
	if w := call(d, "GET", "/api/v1/content?state=published", ""); strings.Contains(w.Body.String(), item.ID) {
		t.Fatalf("state filter: %s", w.Body)
	}
	if w := call(d, "GET", "/api/v1/posts?account=acc1", ""); !strings.Contains(w.Body.String(), p.ID) {
		t.Fatalf("posts list: %s", w.Body)
	}

	// Bad input.
	if w := call(d, "POST", "/api/v1/content", `{"kind":"long","media":[{"path":"C:\\nope.mp4"}]}`); w.Code != 409 || !strings.Contains(w.Body.String(), "File not found") {
		t.Fatalf("missing file: %d %s", w.Code, w.Body)
	}
	if w := call(d, "POST", "/api/v1/content", `{"kind":"carousel","posts":[{"account_id":"acc1"}]}`); w.Code != 409 || !strings.Contains(w.Body.String(), "can't take") {
		t.Fatalf("unsupported format: %d %s", w.Code, w.Body)
	}
	if w := call(d, "GET", "/api/v1/content?kind=carousel", ""); strings.Contains(w.Body.String(), `"kind":"carousel"`) {
		t.Fatalf("a failed create must leave nothing behind: %s", w.Body)
	}

	// Delete the draft item: its library folder goes too.
	if w := call(d, "DELETE", "/api/v1/content/"+item.ID, ""); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(media, item.ID)); !os.IsNotExist(err) {
		t.Fatal("media folder should be removed")
	}
}

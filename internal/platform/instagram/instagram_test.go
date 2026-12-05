package instagram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
)

type memResume struct {
	mu sync.Mutex
	m  map[string]string
}

func (r *memResume) Load(_ context.Context, k string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.m[k]
	return v, ok
}
func (r *memResume) Save(_ context.Context, k, v string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		r.m = map[string]string{}
	}
	r.m[k] = v
}
func (r *memResume) Clear(_ context.Context, k string) { r.mu.Lock(); delete(r.m, k); r.mu.Unlock() }

type fakeIG struct {
	mu        sync.Mutex
	calls     []string
	forms     map[string]map[string]string // path -> last form
	uploaded  int64
	status    []string // successive status_code answers
	limitUsed int
	deleted   []string
}

func (f *fakeIG) log(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }

func (f *fakeIG) handler() http.Handler {
	f.forms = map[string]map[string]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasPrefix(path, "/ig-api-upload/"):
			b, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.uploaded = int64(len(b))
			f.mu.Unlock()
			f.log("upload " + r.Header.Get("offset") + " " + r.Header.Get("file_size") + " " + r.Header.Get("Authorization"))
			io.WriteString(w, `{"success":true}`)
		case r.Method == "POST" && strings.HasSuffix(path, "/media"):
			r.ParseForm()
			form := map[string]string{}
			for k := range r.PostForm {
				form[k] = r.PostForm.Get(k)
			}
			f.mu.Lock()
			f.forms["media"] = form
			n := len(f.calls)
			f.mu.Unlock()
			f.log("create " + form["media_type"] + form["image_url"])
			io.WriteString(w, `{"id":"C`+string(rune('0'+n))+`"}`)
		case r.Method == "POST" && strings.HasSuffix(path, "/media_publish"):
			r.ParseForm()
			f.log("publish " + r.PostForm.Get("creation_id"))
			io.WriteString(w, `{"id":"M1"}`)
		case strings.HasSuffix(path, "/content_publishing_limit"):
			json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"quota_usage": f.limitUsed, "config": map[string]any{"quota_total": 100}}}})
		case path == "/v23.0/me":
			io.WriteString(w, `{"id":"PAGE1"}`)
		case strings.HasSuffix(path, "/photos"):
			f.log("photo")
			io.WriteString(w, `{"id":"PH1"}`)
		case path == "/v23.0/PH1":
			if r.Method == "DELETE" {
				f.mu.Lock()
				f.deleted = append(f.deleted, "PH1")
				f.mu.Unlock()
				io.WriteString(w, `{"success":true}`)
				return
			}
			io.WriteString(w, `{"images":[{"source":"https://cdn.example/ph1.jpg"}]}`)
		case path == "/v23.0/M1":
			io.WriteString(w, `{"permalink":"https://instagram.com/p/abc"}`)
		case strings.HasPrefix(path, "/v23.0/C"):
			f.mu.Lock()
			code := "FINISHED"
			if len(f.status) > 0 {
				code, f.status = f.status[0], f.status[1:]
			}
			f.mu.Unlock()
			io.WriteString(w, `{"status_code":"`+code+`"}`)
		default:
			w.WriteHeader(404)
			io.WriteString(w, `{"error":{"message":"no route `+path+`","code":100}}`)
		}
	})
	return mux
}

func setup(t *testing.T) (*Instagram, *fakeIG, platform.Session, *clock.Fake, string) {
	f := &fakeIG{}
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	clk := clock.NewFake(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	g := meta.Graph{Base: srv.URL, RUploadBase: srv.URL}
	ig := New(Options{Core: &meta.Core{Graph: g}, Resume: &memResume{}, Clock: clk, PollEvery: time.Millisecond})
	dir := t.TempDir()
	return ig, f, platform.Session{AccountID: "a1", PlatformAccountID: "IG1", Client: srv.Client()}, clk, dir
}

func file(t *testing.T, dir, name string, n int) string {
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReelPublishNow(t *testing.T) {
	ig, f, s, _, dir := setup(t)
	vid := file(t, dir, "r.mp4", 1000)
	p := platform.Post{Key: "post:1", Format: platform.Short, Description: "Hello #dev", Main: platform.MediaFile{Path: vid, Video: true}, Fields: map[string]any{"share_to_feed": false}}
	var last int64
	res, err := ig.Upload(context.Background(), s, p, func(sent, total int64) { last = sent })
	if err != nil {
		t.Fatal(err)
	}
	if res.RemoteID != "M1" || res.Permalink != "https://instagram.com/p/abc" || res.Prepared {
		t.Fatalf("%+v", res)
	}
	if f.uploaded != 1000 || last != 1000 {
		t.Fatalf("uploaded %d progress %d", f.uploaded, last)
	}
	m := f.forms["media"]
	if m["media_type"] != "REELS" || m["upload_type"] != "resumable" || m["caption"] != "Hello #dev" || m["share_to_feed"] != "false" {
		t.Fatalf("create form: %v", m)
	}
	if !strings.Contains(strings.Join(f.calls, "|"), "upload 0 1000 OAuth") && !strings.Contains(strings.Join(f.calls, "|"), "upload 0 1000 ") {
		t.Fatalf("calls: %v", f.calls)
	}
}

func TestReelPreparedThenPublished(t *testing.T) {
	ig, f, s, clk, dir := setup(t)
	vid := file(t, dir, "r.mp4", 10)
	rel := clk.Now().Add(30 * time.Minute)
	p := platform.Post{Key: "post:2", Format: platform.Short, ReleaseAt: &rel, Main: platform.MediaFile{Path: vid, Video: true}}
	f.status = []string{"IN_PROGRESS", "FINISHED"}
	res, err := ig.Upload(context.Background(), s, p, nil)
	if err != nil || !res.Prepared || res.RemoteID == "" {
		t.Fatalf("%+v %v", res, err)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "publish") {
			t.Fatal("must not publish before release")
		}
	}
	p.RemoteID = res.RemoteID
	pub, err := ig.Publish(context.Background(), s, p)
	if err != nil || pub.RemoteID != "M1" || pub.Permalink == "" {
		t.Fatalf("%+v %v", pub, err)
	}
}

func TestPublishLimit(t *testing.T) {
	ig, f, s, _, _ := setup(t)
	f.limitUsed = 100
	_, err := ig.Publish(context.Background(), s, platform.Post{RemoteID: "C1"})
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("%v", err)
	}
}

func TestContainerError(t *testing.T) {
	ig, f, s, _, dir := setup(t)
	f.status = []string{"ERROR"}
	p := platform.Post{Key: "k", Format: platform.Short, Main: platform.MediaFile{Path: file(t, dir, "r.mp4", 5), Video: true}}
	if _, err := ig.Upload(context.Background(), s, p, nil); err == nil || !strings.Contains(err.Error(), "could not process") {
		t.Fatalf("%v", err)
	}
}

func TestCarouselHostsImagesOnPage(t *testing.T) {
	ig, f, s, _, dir := setup(t)
	p := platform.Post{Key: "c", Format: platform.Carousel, Description: "cap",
		Slides: []platform.MediaFile{{Path: file(t, dir, "a.jpg", 5)}, {Path: file(t, dir, "b.jpg", 5)}}}
	res, err := ig.Upload(context.Background(), s, p, nil)
	if err != nil || res.RemoteID != "M1" {
		t.Fatalf("%+v %v", res, err)
	}
	joined := strings.Join(f.calls, "|")
	if strings.Count(joined, "photo") != 2 || !strings.Contains(joined, "create https://cdn.example/ph1.jpg") || !strings.Contains(joined, "create CAROUSEL") {
		t.Fatalf("calls: %v", f.calls)
	}
	if len(f.deleted) != 2 {
		t.Fatalf("temporary Page photos should be deleted, got %v", f.deleted)
	}
}

func TestValidate(t *testing.T) {
	ig, _, _, _, dir := setup(t)
	vid := file(t, dir, "r.mp4", 5)
	tags := strings.Repeat("#a ", 31)
	ps := ig.Validate(context.Background(), platform.Post{Format: platform.Short, Description: tags, Main: platform.MediaFile{Path: vid, Video: true, DurationMS: 1000}})
	if !platform.HasProblems(ps) || len(ps) < 2 {
		t.Fatalf("%+v", ps)
	}
	ok := ig.Validate(context.Background(), platform.Post{Format: platform.Short, Description: "fine", Main: platform.MediaFile{Path: vid, Video: true, DurationMS: 20000, Width: 1080, Height: 1920}})
	if platform.HasProblems(ok) {
		t.Fatalf("%+v", ok)
	}
	png := file(t, dir, "x.png", 5)
	ps = ig.Validate(context.Background(), platform.Post{Format: platform.Carousel, Slides: []platform.MediaFile{{Path: png}, {Path: file(t, dir, "y.jpg", 5)}}})
	if !platform.HasProblems(ps) || !strings.Contains(ps[0].Message, "JPEG") {
		t.Fatalf("%+v", ps)
	}
	if !platform.HasProblems(ig.Validate(context.Background(), platform.Post{Format: platform.Carousel})) {
		t.Fatal("empty carousel")
	}
}

func TestAccountStats(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v23.0/IG1", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"username":"branda","name":"Brand A","followers_count":120,"media_count":7}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ig := New(Options{Core: &meta.Core{Graph: meta.Graph{Base: srv.URL}}, Resume: &memResume{}})
	info, snap, err := ig.AccountStats(context.Background(), platform.Session{PlatformAccountID: "IG1", Client: srv.Client()})
	if err != nil || info.Handle != "@branda" || snap.Values[platform.MetricFollowers] != 120 || snap.Values[platform.MetricPosts] != 7 {
		t.Fatalf("%+v %+v %v", info, snap, err)
	}
}

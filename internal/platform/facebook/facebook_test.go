package facebook

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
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

type fake struct {
	mu    sync.Mutex
	calls []string
	forms map[string]string // "phase" or path -> joined form
	chunk int
}

func (f *fake) log(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }

func (f *fake) handler() http.Handler {
	f.forms = map[string]string{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		ct := r.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "multipart/") {
			r.ParseMultipartForm(32 << 20)
		} else {
			r.ParseForm()
		}
		form := r.Form
		switch {
		case strings.HasSuffix(path, "/videos") && form.Get("upload_phase") == "start":
			f.log("v.start " + form.Get("file_size"))
			io.WriteString(w, `{"upload_session_id":"S1","video_id":"V1","start_offset":"0","end_offset":"`+strconv.Itoa(f.chunk)+`"}`)
		case strings.HasSuffix(path, "/videos") && form.Get("upload_phase") == "transfer":
			start, _ := strconv.Atoi(form.Get("start_offset"))
			var n int
			if fh := r.MultipartForm.File["video_file_chunk"]; len(fh) == 1 {
				fo, _ := fh[0].Open()
				b, _ := io.ReadAll(fo)
				n = len(b)
			}
			f.log("v.transfer " + strconv.Itoa(start) + "+" + strconv.Itoa(n))
			next := start + n
			io.WriteString(w, `{"start_offset":"`+strconv.Itoa(next)+`","end_offset":"`+strconv.Itoa(next+f.chunk)+`"}`)
		case strings.HasSuffix(path, "/videos") && form.Get("upload_phase") == "finish":
			f.mu.Lock()
			f.forms["finish"] = form.Encode()
			f.mu.Unlock()
			f.log("v.finish")
			io.WriteString(w, `{"success":true}`)
		case strings.HasSuffix(path, "/video_reels") && form.Get("upload_phase") == "start":
			f.log("r.start")
			io.WriteString(w, `{"video_id":"R1","upload_url":"http://`+r.Host+`/video-upload/R1"}`)
		case strings.HasPrefix(path, "/video-upload/"):
			b, _ := io.ReadAll(r.Body)
			f.log("r.bytes " + strconv.Itoa(len(b)) + " " + r.Header.Get("file_size"))
			io.WriteString(w, `{"success":true}`)
		case strings.HasSuffix(path, "/video_reels") && form.Get("upload_phase") == "finish":
			f.mu.Lock()
			f.forms["reel.finish"] = form.Encode()
			f.mu.Unlock()
			f.log("r.finish")
			io.WriteString(w, `{"success":true}`)
		case strings.HasSuffix(path, "/photos"):
			f.mu.Lock()
			f.forms["photo"] = form.Encode()
			f.mu.Unlock()
			f.log("photo published=" + form.Get("published"))
			io.WriteString(w, `{"id":"PH`+strconv.Itoa(len(f.calls))+`","post_id":"P_1"}`)
		case strings.HasSuffix(path, "/feed"):
			f.mu.Lock()
			f.forms["feed"] = form.Encode()
			f.mu.Unlock()
			io.WriteString(w, `{"id":"FEED1"}`)
		case r.Method == "DELETE":
			f.log("delete " + path)
			io.WriteString(w, `{"success":true}`)
		case strings.HasSuffix(path, "/R1") && r.URL.Query().Get("fields") == "status":
			io.WriteString(w, `{"status":{"video_status":"ready"}}`)
		case r.URL.Query().Get("fields") == "permalink_url":
			io.WriteString(w, `{"permalink_url":"/page/videos/1"}`)
		default:
			f.log("other " + r.Method + " " + path)
			io.WriteString(w, `{"success":true}`)
		}
	})
}

func setup(t *testing.T) (*Facebook, *fake, platform.Session, *clock.Fake, string) {
	f := &fake{chunk: 4}
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	clk := clock.NewFake(time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC))
	g := meta.Graph{Base: srv.URL, VideoBase: srv.URL, RUploadBase: srv.URL}
	fb := New(Options{Core: &meta.Core{Graph: g}, Resume: &memResume{}, Clock: clk, ChunkSize: 4, PollEvery: time.Millisecond})
	return fb, f, platform.Session{AccountID: "a1", PlatformAccountID: "PAGE1", Client: srv.Client()}, clk, t.TempDir()
}

func file(t *testing.T, dir, name string, n int) string {
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVideoChunksAndSchedules(t *testing.T) {
	fb, f, s, clk, dir := setup(t)
	rel := clk.Now().Add(2 * time.Hour)
	p := platform.Post{Key: "v", Format: platform.Long, Title: "T", Description: "D", ReleaseAt: &rel, Main: platform.MediaFile{Path: file(t, dir, "v.mp4", 10), Video: true}}
	var lastSent int64
	res, err := fb.Upload(context.Background(), s, p, func(sent, total int64) { lastSent = sent })
	if err != nil {
		t.Fatal(err)
	}
	if res.RemoteID != "V1" || res.ReleaseAt == nil || !res.ReleaseAt.Equal(rel) || res.Prepared {
		t.Fatalf("%+v", res)
	}
	if lastSent != 10 {
		t.Fatalf("progress %d", lastSent)
	}
	want := []string{"v.start 10", "v.transfer 0+4", "v.transfer 4+4", "v.transfer 8+2", "v.finish"}
	if strings.Join(f.calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls %v", f.calls)
	}
	fin := f.forms["finish"]
	for _, w := range []string{"published=false", "scheduled_publish_time=" + strconv.FormatInt(rel.Unix(), 10), "title=T", "description=D"} {
		if !strings.Contains(fin, w) {
			t.Fatalf("finish form %s missing %s", fin, w)
		}
	}
}

func TestVideoNowGetsPermalink(t *testing.T) {
	fb, _, s, _, dir := setup(t)
	p := platform.Post{Key: "v2", Format: platform.Long, Main: platform.MediaFile{Path: file(t, dir, "v.mp4", 3), Video: true}}
	res, err := fb.Upload(context.Background(), s, p, nil)
	if err != nil || res.Permalink != "https://www.facebook.com/page/videos/1" || res.ReleaseAt != nil {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestReel(t *testing.T) {
	fb, f, s, clk, dir := setup(t)
	rel := clk.Now().Add(time.Hour)
	p := platform.Post{Key: "r", Format: platform.Short, Description: "D", ReleaseAt: &rel, Main: platform.MediaFile{Path: file(t, dir, "r.mp4", 7), Video: true}}
	res, err := fb.Upload(context.Background(), s, p, nil)
	if err != nil || res.RemoteID != "R1" || res.ReleaseAt == nil {
		t.Fatalf("%+v %v", res, err)
	}
	if got := strings.Join(f.calls, ","); got != "r.start,r.bytes 7 7,r.finish" {
		t.Fatalf("calls %s", got)
	}
	if fin := f.forms["reel.finish"]; !strings.Contains(fin, "video_state=SCHEDULED") || !strings.Contains(fin, "video_id=R1") {
		t.Fatalf("finish %s", fin)
	}
}

func TestPhotos(t *testing.T) {
	fb, f, s, _, dir := setup(t)
	one := platform.Post{Key: "p1", Format: platform.Carousel, Description: "cap", Slides: []platform.MediaFile{{Path: file(t, dir, "a.jpg", 3)}}}
	res, err := fb.Upload(context.Background(), s, one, nil)
	if err != nil || res.RemoteID != "P_1" {
		t.Fatalf("%+v %v", res, err)
	}
	f.calls = nil
	many := platform.Post{Key: "p2", Format: platform.Carousel, Description: "cap", Slides: []platform.MediaFile{{Path: file(t, dir, "a.jpg", 3)}, {Path: file(t, dir, "b.jpg", 3)}}}
	res, err = fb.Upload(context.Background(), s, many, nil)
	if err != nil || res.RemoteID != "FEED1" {
		t.Fatalf("%+v %v", res, err)
	}
	if len(f.calls) != 2 || !strings.Contains(f.calls[0], "published=false") {
		t.Fatalf("calls %v", f.calls)
	}
	if feed := f.forms["feed"]; !strings.Contains(feed, "attached_media") || !strings.Contains(feed, "message=cap") {
		t.Fatalf("feed %s", feed)
	}
}

func TestCancelDeletes(t *testing.T) {
	fb, f, s, _, _ := setup(t)
	if err := fb.CancelScheduled(context.Background(), s, platform.Post{RemoteID: "V9"}); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || !strings.HasSuffix(f.calls[0], "/V9") {
		t.Fatalf("%v", f.calls)
	}
	if !fb.Capabilities().CancelDeletes {
		t.Fatal("capability")
	}
}

func TestValidateSchedulingWindow(t *testing.T) {
	fb, _, _, clk, dir := setup(t)
	vid := platform.MediaFile{Path: file(t, dir, "v.mp4", 3), Video: true}
	soon := clk.Now().Add(5 * time.Minute)
	if !platform.HasProblems(fb.Validate(context.Background(), platform.Post{Format: platform.Long, ReleaseAt: &soon, Main: vid})) {
		t.Fatal("5 minutes ahead should be refused")
	}
	far := clk.Now().Add(200 * 24 * time.Hour)
	if !platform.HasProblems(fb.Validate(context.Background(), platform.Post{Format: platform.Long, ReleaseAt: &far, Main: vid})) {
		t.Fatal("7 months ahead should be refused")
	}
	ok := clk.Now().Add(time.Hour)
	if platform.HasProblems(fb.Validate(context.Background(), platform.Post{Format: platform.Long, ReleaseAt: &ok, Main: vid})) {
		t.Fatal("1 hour ahead is fine")
	}
	ps := fb.Validate(context.Background(), platform.Post{Format: platform.Carousel, Slides: []platform.MediaFile{{Path: vid.Path, Video: true}}})
	if !platform.HasProblems(ps) {
		t.Fatal("video in a photo post")
	}
}

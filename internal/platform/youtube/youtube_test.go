package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/EntropicEquanimity/antro/internal/quota"
)

// fakeYT is a small stand-in for the YouTube upload and data APIs.
type fakeYT struct {
	mu          sync.Mutex
	got         []byte // bytes received for the current session
	meta        video
	notify      string
	failNext    int  // fail this many chunk PUTs with 503
	expireOnce  bool // answer the next chunk with 404 (session expired)
	sessions    int
	thumbnailCT string
	updated     []video
	srv         *httptest.Server

	// Set before calling AccountStats to give the channel an uploads playlist.
	totals       string // channel statistics JSON; "" = 1500 views, 7 videos
	uploads      []upload
	failPlaylist bool
}

// upload is one video in the fake channel's uploads playlist.
type upload struct {
	id, privacy string
	views       int
}

func newFake(t *testing.T) *fakeYT {
	f := &fakeYT{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /yt/channels", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("mine") != "true" {
			w.WriteHeader(400)
			return
		}
		totals := f.totals
		if totals == "" {
			totals = `{"viewCount":"1500","subscriberCount":"42","videoCount":"7"}`
		}
		details := ""
		if f.uploads != nil {
			details = `,"contentDetails":{"relatedPlaylists":{"uploads":"UU123"}}`
		}
		io.WriteString(w, `{"items":[{"id":"UC123","snippet":{"title":"Dev Channel","customUrl":"@dev","thumbnails":{"default":{"url":"https://img/a.jpg"}}},"statistics":`+totals+details+`}]}`)
	})
	mux.HandleFunc("GET /yt/playlistItems", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if f.failPlaylist {
			w.WriteHeader(403)
			io.WriteString(w, `{"error":{"message":"quota","errors":[{"reason":"quotaExceeded"}]}}`)
			return
		}
		if q.Get("playlistId") != "UU123" || q.Get("maxResults") != "50" || q.Get("part") != "status,contentDetails" {
			w.WriteHeader(400)
			return
		}
		start, _ := strconv.Atoi(q.Get("pageToken"))
		end := min(start+50, len(f.uploads))
		var items []string
		for _, u := range f.uploads[start:end] {
			items = append(items, fmt.Sprintf(`{"status":{"privacyStatus":%q},"contentDetails":{"videoId":%q}}`, u.privacy, u.id))
		}
		next := ""
		if end < len(f.uploads) {
			next = strconv.Itoa(end)
		}
		fmt.Fprintf(w, `{"nextPageToken":%q,"items":[%s]}`, next, strings.Join(items, ","))
	})
	mux.HandleFunc("GET /yt/videos", func(w http.ResponseWriter, r *http.Request) {
		ids := strings.Split(r.URL.Query().Get("id"), ",")
		var items []string
		for _, id := range ids {
			views := 10
			for _, u := range f.uploads {
				if u.id == id {
					views = u.views
				}
			}
			items = append(items, fmt.Sprintf(`{"id":%q,"statistics":{"viewCount":"%d","likeCount":"2","commentCount":"1"}}`, id, views))
		}
		io.WriteString(w, `{"items":[`+strings.Join(items, ",")+`]}`)
	})
	mux.HandleFunc("GET /an/reports", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("ids") != "channel==MINE" || q.Get("dimensions") != "day" || q.Get("startDate") == "" {
			w.WriteHeader(400)
			return
		}
		io.WriteString(w, `{"rows":[["2026-12-03",12,40.5],["2026-12-04",20,61]]}`)
	})
	mux.HandleFunc("PUT /yt/videos", func(w http.ResponseWriter, r *http.Request) {
		var v video
		json.NewDecoder(r.Body).Decode(&v)
		f.mu.Lock()
		f.updated = append(f.updated, v)
		f.mu.Unlock()
		json.NewEncoder(w).Encode(v)
	})
	mux.HandleFunc("POST /up/videos", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Query().Get("uploadType") != "resumable" || r.Header.Get("X-Upload-Content-Length") == "" {
			w.WriteHeader(400)
			return
		}
		json.NewDecoder(r.Body).Decode(&f.meta)
		f.notify = r.URL.Query().Get("notifySubscribers")
		f.sessions++
		f.got = nil
		w.Header().Set("Location", f.srv.URL+"/session/"+strconv.Itoa(f.sessions))
	})
	mux.HandleFunc("PUT /session/{n}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.PathValue("n") != strconv.Itoa(f.sessions) {
			w.WriteHeader(404)
			return
		}
		cr := r.Header.Get("Content-Range")
		var total int64
		if strings.HasPrefix(cr, "bytes */") {
			total, _ = strconv.ParseInt(strings.TrimPrefix(cr, "bytes */"), 10, 64)
		} else {
			if f.expireOnce {
				f.expireOnce = false
				f.sessions++ // old session gone
				w.WriteHeader(404)
				return
			}
			if f.failNext > 0 {
				f.failNext--
				io.Copy(io.Discard, r.Body)
				w.WriteHeader(503)
				return
			}
			var start, end int64
			fmt.Sscanf(cr, "bytes %d-%d/%d", &start, &end, &total)
			if start != int64(len(f.got)) {
				w.WriteHeader(400)
				fmt.Fprintf(w, `{"error":{"message":"wrong offset %d, have %d"}}`, start, len(f.got))
				return
			}
			b, _ := io.ReadAll(r.Body)
			f.got = append(f.got, b...)
		}
		if int64(len(f.got)) >= total && total > 0 {
			v := f.meta
			v.ID = "vid1"
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(v)
			return
		}
		if len(f.got) > 0 {
			w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(f.got)-1))
		}
		w.WriteHeader(308)
	})
	mux.HandleFunc("POST /up/thumbnails/set", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.thumbnailCT = r.Header.Get("Content-Type")
		f.mu.Unlock()
		io.WriteString(w, `{}`)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

type memResume map[string]string

func (m memResume) Load(_ context.Context, k string) (string, bool) { s, ok := m[k]; return s, ok }
func (m memResume) Save(_ context.Context, k, s string)             { m[k] = s }
func (m memResume) Clear(_ context.Context, k string)               { delete(m, k) }

type memUsage map[string]int

func (m memUsage) Get(_ context.Context, p, b, d string) (int, error) { return m[b], nil }
func (m memUsage) Add(_ context.Context, p, b, d string, n int) error { m[b] += n; return nil }

var now = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func setup(t *testing.T) (*YouTube, *fakeYT, memResume, memUsage) {
	f := newFake(t)
	res, use := memResume{}, memUsage{}
	fc := clock.NewFake(now)
	m := quota.NewMeter(use, fc)
	m.Define(ID, Buckets()...)
	y := New(Options{Quota: m, Resume: res, Clock: fc, ChunkSize: 256 << 10, APIBase: f.srv.URL + "/yt", AnalyticsBase: f.srv.URL + "/an", UploadBase: f.srv.URL + "/up", Retry: time.Millisecond})
	return y, f, res, use
}

func writeFile(t *testing.T, name string, n int) string {
	p := filepath.Join(t.TempDir(), name)
	b := bytes.Repeat([]byte("antro!"), n/6+1)[:n]
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func post(path string) platform.Post {
	return platform.Post{Key: "job1", Format: platform.Long, Title: "Devlog 12", Description: "New boss.", Tags: []string{"gamedev"},
		MediaPath: path, Fields: map[string]any{"made_for_kids": false, "privacy": "public"}}
}

func TestDiscoverAndStats(t *testing.T) {
	y, f, _, use := setup(t)
	accts, err := y.Discover(context.Background(), f.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if len(accts) != 1 || accts[0].PlatformAccountID != "UC123" || accts[0].DisplayName != "Dev Channel" || accts[0].Handle != "@dev" {
		t.Fatalf("%+v", accts)
	}
	_, snap, err := y.AccountStats(context.Background(), platform.Session{Client: f.srv.Client()})
	if err != nil || snap.Values[platform.MetricFollowers] != 42 || snap.Values[platform.MetricViews] != 1500 {
		t.Fatalf("%v %+v", err, snap)
	}
	ids := make([]string, 120)
	for i := range ids {
		ids[i] = "v" + strconv.Itoa(i)
	}
	snaps, err := y.PostStats(context.Background(), platform.Session{Client: f.srv.Client()}, ids)
	if err != nil || len(snaps) != 120 || snaps[5].Values[platform.MetricLikes] != 2 {
		t.Fatalf("%v %d", err, len(snaps))
	}
	if use["default"] != 2+3 { // 2 channels.list + 3 batched videos.list
		t.Fatalf("units %v", use)
	}
}

func TestChannelCountsPublicUploads(t *testing.T) {
	const zero = `{"viewCount":"0","subscriberCount":"0","videoCount":"0"}`
	many := make([]upload, 201)
	for i := range many {
		many[i] = upload{"m" + strconv.Itoa(i), "public", 100}
	}
	cases := []struct {
		name         string
		totals       string
		uploads      []upload
		failPlaylist bool
		videos       float64
		views        float64
		units        int
	}{
		{name: "lagging totals", totals: zero, uploads: []upload{{"pub", "public", 251}, {"hidden", "private", 9}}, videos: 1, views: 251, units: 3},
		{name: "totals larger", uploads: []upload{{"pub", "public", 251}}, videos: 7, views: 1500, units: 3},
		{name: "playlist fails", totals: zero, uploads: []upload{{"pub", "public", 251}}, failPlaylist: true, videos: 0, views: 0, units: 2},
		{name: "200 uploads", totals: zero, uploads: many[:200], videos: 200, views: 20000, units: 1 + 4 + 4},
		{name: "more than 200 uploads", uploads: many, videos: 7, views: 1500, units: 1 + 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			y, f, _, use := setup(t)
			f.totals, f.uploads, f.failPlaylist = tc.totals, tc.uploads, tc.failPlaylist
			_, snap, err := y.AccountStats(context.Background(), platform.Session{Client: f.srv.Client()})
			if err != nil {
				t.Fatal(err)
			}
			if got := snap.Values[platform.MetricPosts]; got != tc.videos {
				t.Errorf("videos = %v, want %v", got, tc.videos)
			}
			if got := snap.Values[platform.MetricViews]; got != tc.views {
				t.Errorf("views = %v, want %v", got, tc.views)
			}
			if use["default"] != tc.units {
				t.Errorf("units = %d, want %d", use["default"], tc.units)
			}
		})
	}
}

func TestDiscoverDoesNotReadUploads(t *testing.T) {
	y, f, _, use := setup(t)
	f.uploads = []upload{{"pub", "public", 251}}
	if _, err := y.Discover(context.Background(), f.srv.Client()); err != nil {
		t.Fatal(err)
	}
	if use["default"] != 1 {
		t.Fatalf("units %v", use)
	}
}

func TestScheduledUploadWithRetries(t *testing.T) {
	y, f, res, use := setup(t)
	path := writeFile(t, "devlog.mp4", 700_000) // 3 chunks of 256 KiB
	thumb := writeFile(t, "thumb.jpg", 1000)
	f.failNext = 2
	p := post(path)
	release := now.Add(48 * time.Hour)
	p.ReleaseAt = &release
	p.Thumbnail = thumb
	var last int64
	r, err := y.Upload(context.Background(), platform.Session{Client: f.srv.Client()}, p, func(sent, total int64) { last = sent })
	if err != nil {
		t.Fatal(err)
	}
	if r.RemoteID != "vid1" || r.ReleaseAt == nil || !r.ReleaseAt.Equal(release) || len(r.Warnings) != 0 {
		t.Fatalf("%+v", r)
	}
	if f.meta.Status.PrivacyStatus != "private" || f.meta.Status.PublishAt != "2026-12-06T10:00:00Z" {
		t.Fatalf("scheduled video must be private with publishAt: %+v", f.meta.Status)
	}
	if f.meta.Snippet.CategoryID != "20" || f.notify != "true" {
		t.Fatalf("defaults: %+v notify=%s", f.meta.Snippet, f.notify)
	}
	want, _ := os.ReadFile(path)
	if !bytes.Equal(f.got, want) {
		t.Fatalf("server got %d bytes, want %d", len(f.got), len(want))
	}
	if last != int64(len(want)) {
		t.Fatalf("progress ended at %d", last)
	}
	if f.thumbnailCT != "image/jpeg" {
		t.Fatalf("thumbnail %q", f.thumbnailCT)
	}
	if len(res) != 0 {
		t.Fatal("resume state should be cleared after success")
	}
	if use["videos.insert"] != 1 || use["default"] != 50 {
		t.Fatalf("quota %v", use)
	}
}

func TestResumeFromSavedSession(t *testing.T) {
	y, f, res, use := setup(t)
	path := writeFile(t, "v.mp4", 600_000)
	p := post(path)
	// First attempt: cancel after the first chunk, as if antro was closed.
	ctx, cancel := context.WithCancel(context.Background())
	_, err := y.Upload(ctx, platform.Session{Client: f.srv.Client()}, p, func(sent, total int64) {
		if sent > 0 {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("expected cancellation")
	}
	if _, ok := res["job1"]; !ok {
		t.Fatal("session should be saved for resuming")
	}
	have := len(f.got)
	if have == 0 {
		t.Fatal("first chunk should have arrived")
	}
	r, err := y.Upload(context.Background(), platform.Session{Client: f.srv.Client()}, p, nil)
	if err != nil || r.RemoteID != "vid1" {
		t.Fatalf("%v %+v", err, r)
	}
	if f.sessions != 1 || use["videos.insert"] != 1 {
		t.Fatalf("resume must reuse the session: sessions=%d inserts=%d", f.sessions, use["videos.insert"])
	}
	if r.ReleaseAt != nil || f.meta.Status.PrivacyStatus != "public" || f.meta.Status.PublishAt != "" {
		t.Fatalf("unscheduled upload should be public now: %+v", f.meta.Status)
	}
}

func TestExpiredSessionRestarts(t *testing.T) {
	y, f, _, use := setup(t)
	f.expireOnce = true
	p := post(writeFile(t, "v.mp4", 300_000))
	r, err := y.Upload(context.Background(), platform.Session{Client: f.srv.Client()}, p, nil)
	if err != nil || r.RemoteID != "vid1" {
		t.Fatalf("%v %+v", err, r)
	}
	if use["videos.insert"] != 2 {
		t.Fatalf("restart should start a second session, inserts=%d", use["videos.insert"])
	}
}

func TestQuotaBlocksUpload(t *testing.T) {
	y, f, _, use := setup(t)
	use["videos.insert"] = 100
	_, err := y.Upload(context.Background(), platform.Session{Client: f.srv.Client()}, post(writeFile(t, "v.mp4", 10)), nil)
	if !errors.Is(err, quota.ErrExceeded) {
		t.Fatalf("want quota error, got %v", err)
	}
	if f.sessions != 0 {
		t.Fatal("no session should start")
	}
}

func TestAPIErrorMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		io.WriteString(w, `{"error":{"code":403,"message":"The request cannot be completed because you have exceeded your quota.","errors":[{"reason":"quotaExceeded"}]}}`)
	}))
	defer srv.Close()
	y := New(Options{APIBase: srv.URL, Clock: clock.NewFake(now)})
	_, err := y.Discover(context.Background(), srv.Client())
	if !errors.Is(err, quota.ErrExceeded) || !strings.Contains(err.Error(), "exceeded your quota") {
		t.Fatalf("%v", err)
	}
}

func TestValidate(t *testing.T) {
	y, _, _, _ := setup(t)
	path := writeFile(t, "v.mp4", 10)
	ok := post(path)
	if ps := y.Validate(context.Background(), ok); len(ps) != 0 {
		t.Fatalf("valid post flagged: %+v", ps)
	}
	cases := map[string]func(p *platform.Post){
		"title":         func(p *platform.Post) { p.Title = "" },
		"description":   func(p *platform.Post) { p.Description = "a <b> tag" },
		"made_for_kids": func(p *platform.Post) { p.Fields = map[string]any{} },
		"media":         func(p *platform.Post) { p.MediaPath = "/nope.mp4" },
		"privacy": func(p *platform.Post) {
			r := now.Add(time.Hour)
			p.ReleaseAt = &r
			p.Fields = map[string]any{"made_for_kids": false, "privacy": "unlisted"}
		},
		"format":    func(p *platform.Post) { p.Format = platform.Carousel },
		"thumbnail": func(p *platform.Post) { p.Thumbnail = writeFile(t, "t.gif", 10) },
	}
	for field, mut := range cases {
		p := post(path)
		mut(&p)
		ps := y.Validate(context.Background(), p)
		found := false
		for _, pr := range ps {
			found = found || pr.Field == field
		}
		if !found {
			t.Errorf("%s: no problem reported (%+v)", field, ps)
		}
	}
}

func TestShortsHashtagAndCancel(t *testing.T) {
	y, f, _, _ := setup(t)
	p := post(writeFile(t, "s.mp4", 10))
	p.Format = platform.Short
	p.Fields["shorts_hashtag"] = true
	if d := description(p); !strings.HasSuffix(d, "#Shorts") {
		t.Fatalf("%q", d)
	}
	p.RemoteID = "vid9"
	if err := y.CancelScheduled(context.Background(), platform.Session{Client: f.srv.Client()}, p); err != nil {
		t.Fatal(err)
	}
	if len(f.updated) != 1 || f.updated[0].Status.PrivacyStatus != "private" || f.updated[0].Status.PublishAt != "" {
		t.Fatalf("%+v", f.updated)
	}
}

func TestParseClientJSON(t *testing.T) {
	c, err := ParseClientJSON([]byte(`{"installed":{"client_id":"abc.apps.googleusercontent.com","client_secret":"s","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`))
	if err != nil || c.ClientID != "abc.apps.googleusercontent.com" || len(c.Scopes) != 4 {
		t.Fatalf("%v %+v", err, c)
	}
	if _, err := ParseClientJSON([]byte(`{"web":{"client_id":"x"}}`)); err == nil || !strings.Contains(err.Error(), "Desktop app") {
		t.Fatalf("web client should be refused: %v", err)
	}
	if _, err := ParseClientJSON([]byte(`nope`)); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestDailyStats(t *testing.T) {
	y, f, _, use := setup(t)
	days, err := y.DailyStats(context.Background(), platform.Session{Client: f.srv.Client()}, now.AddDate(0, 0, -7), now)
	if err != nil || len(days) != 2 {
		t.Fatalf("%v %v", err, days)
	}
	if days[0].Day.Format("2006-01-02") != "2026-12-03" || days[1].Values[platform.MetricViewsDay] != 20 || days[0].Values[platform.MetricWatchMinutesDay] != 40.5 {
		t.Fatalf("%+v", days)
	}
	if len(use) != 0 {
		t.Fatalf("Analytics API calls must not use Data API units: %v", use)
	}
}

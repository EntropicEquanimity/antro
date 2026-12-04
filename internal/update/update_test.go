package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
	"github.com/EntropicEquanimity/antro/internal/vault"
)

func TestVersions(t *testing.T) {
	order := []string{"v0.1.0-alpha", "v0.1.0-alpha.1", "v0.1.0-alpha.beta", "v0.1.0-beta.2", "v0.1.0-beta.11", "v0.1.0-dev+drop", "v0.1.0", "v0.1.1", "v0.2.0", "v1.0.0"}
	for i := 0; i+1 < len(order); i++ {
		a, ok1 := ParseVersion(order[i])
		b, ok2 := ParseVersion(order[i+1])
		if !ok1 || !ok2 || !a.Less(b) || b.Less(a) {
			t.Errorf("%s < %s failed (%v %v)", order[i], order[i+1], ok1, ok2)
		}
	}
	for _, bad := range []string{"dev", "", "v1.2", "v1.2.x", "v1.2.3-"} {
		if _, ok := ParseVersion(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

// fakeGitHub serves releases of owner/antro.
type fakeGitHub struct {
	token    string
	releases []map[string]any
	assets   map[int64][]byte
}

func (f *fakeGitHub) server(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	auth := func(w http.ResponseWriter, r *http.Request) bool {
		if f.token != "" && r.Header.Get("Authorization") != "Bearer "+f.token {
			w.WriteHeader(401)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /repos/owner/antro", func(w http.ResponseWriter, r *http.Request) {
		if auth(w, r) {
			w.Write([]byte(`{}`))
		}
	})
	mux.HandleFunc("GET /repos/owner/antro/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		for _, rel := range f.releases {
			if rel["prerelease"] != true {
				json.NewEncoder(w).Encode(rel)
				return
			}
		}
		w.WriteHeader(404)
	})
	mux.HandleFunc("GET /repos/owner/antro/releases", func(w http.ResponseWriter, r *http.Request) {
		if auth(w, r) {
			json.NewEncoder(w).Encode(f.releases)
		}
	})
	mux.HandleFunc("GET /repos/owner/antro/releases/assets/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		if r.Header.Get("Accept") != "application/octet-stream" {
			t.Errorf("asset Accept %q", r.Header.Get("Accept"))
		}
		var id int64
		fmt.Sscan(r.PathValue("id"), &id)
		w.Write(f.assets[id])
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// publish adds a release whose antro.exe is body; sum overrides the checksum.
func (f *fakeGitHub) publish(tag string, pre bool, body, sum string) {
	if f.assets == nil {
		f.assets = map[int64][]byte{}
	}
	id := int64(len(f.assets) + 1)
	f.assets[id] = []byte(body)
	if sum == "" {
		h := sha256.Sum256([]byte(body))
		sum = hex.EncodeToString(h[:])
	}
	f.assets[id+1] = []byte(sum + "  antro.exe\n")
	rel := map[string]any{"tag_name": "antro-" + tag, "prerelease": pre, "body": "notes for " + tag, "html_url": "https://example/" + tag,
		"assets": []map[string]any{{"id": id, "name": "antro.exe", "size": len(body)}, {"id": id + 1, "name": "SHA256SUMS", "size": len(f.assets[id+1])}}}
	f.releases = append([]map[string]any{rel}, f.releases...)
}

type rig struct {
	svc      *Service
	files    Files
	dataDir  string
	restarts int
	after    func() error
	busy     bool
	db       *sqlite.DB
}

func newRig(t *testing.T, gh *fakeGitHub, ver string) *rig {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o700)
	exe := filepath.Join(bin, "antro.exe")
	os.WriteFile(exe, []byte("running "+ver), 0o700)
	db, err := sqlite.Open(context.Background(), filepath.Join(dir, "antro.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	v, err := vault.NewKeyFile(filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{files: Files{Exe: exe}, dataDir: dir, db: db}
	srv := gh.server(t)
	r.svc = New(Options{
		Version: ver, Source: GitHubReleases{Repo: "owner/antro", APIBase: srv.URL, TagPrefix: "antro-"}, Files: r.files,
		Store: db, Vault: v, DataDir: dir, DBPath: filepath.Join(dir, "antro.db"), Clock: clock.NewFake(time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)),
		Backup: db.BackupTo,
		Busy:   func() bool { return r.busy },
		Smoke: func(ctx context.Context, exe string) (string, error) {
			b, err := os.ReadFile(exe)
			return "antro " + strings.TrimPrefix(string(b), "build "), err
		},
		Restart: func(fn func() error) { r.restarts++; r.after = fn },
	}, "owner/antro")
	return r
}

func TestTokenIsCheckedAndSealed(t *testing.T) {
	gh := &fakeGitHub{token: "good"}
	r := newRig(t, gh, "v0.1.0")
	ctx := context.Background()
	if err := r.svc.SetToken(ctx, "bad"); !errors.Is(err, ErrBadToken) {
		t.Fatalf("bad token: %v", err)
	}
	if err := r.svc.SetToken(ctx, " good \n"); err != nil {
		t.Fatal(err)
	}
	if !r.svc.Status(ctx).HasToken {
		t.Fatal("token not saved")
	}
	ct, _ := r.db.AppSecrets().Get(ctx, TokenSecret)
	if strings.Contains(string(ct), "good") {
		t.Fatal("token stored in the clear")
	}
}

func TestAutoUpdateAndRollback(t *testing.T) {
	gh := &fakeGitHub{token: "tok"}
	gh.publish("v0.1.0", false, "build v0.1.0", "")
	r := newRig(t, gh, "v0.1.0")
	ctx := context.Background()
	if err := r.svc.Check(ctx); !errors.Is(err, ErrNoToken) {
		t.Fatalf("no token: %v", err)
	}
	r.svc.SetToken(ctx, "tok")
	r.svc.SetMode(ctx, Auto, false)
	if err := r.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if st := r.svc.Status(ctx); st.Available || st.Ready != "" || r.restarts != 0 {
		t.Fatalf("up to date but got %+v restarts %d", st, r.restarts)
	}

	gh.publish("v0.2.0-beta.1", true, "build v0.2.0-beta.1", "")
	gh.publish("v0.2.0", false, "build v0.2.0", "")
	r.busy = true // an upload is running: download, but wait
	if err := r.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	st := r.svc.Status(ctx)
	if st.Ready != "v0.2.0" || st.Waiting == "" || r.restarts != 0 {
		t.Fatalf("should wait: %+v", st)
	}
	r.busy = false
	if err := r.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if r.restarts != 1 {
		t.Fatalf("restarts %d", r.restarts)
	}
	if b, _ := os.ReadFile(r.files.Exe); string(b) != "build v0.2.0" {
		t.Fatalf("exe is %q", b)
	}
	if b, _ := os.ReadFile(r.files.Old()); string(b) != "running v0.1.0" {
		t.Fatalf("old is %q", b)
	}
	if _, err := os.Stat(filepath.Join(r.dataDir, "backups", "pre-v0.2.0.db")); err != nil {
		t.Fatal("no database backup:", err)
	}

	// The new copy starts and confirms.
	r2 := newRig(t, gh, "v0.2.0")
	r2.svc.o.DataDir, r2.svc.o.Files, r2.svc.o.DBPath = r.dataDir, r.files, r.svc.o.DBPath
	r2.svc.Started(ctx)
	st = r2.svc.Status(ctx)
	if !st.CanRollback || st.RollbackTo != "v0.1.0" || len(st.History) != 1 || st.History[0].Kind != "updated" {
		t.Fatalf("after start: %+v", st)
	}

	// Roll back: runs after antro stops.
	if err := r2.svc.Rollback(ctx); err != nil || r2.after == nil {
		t.Fatalf("rollback: %v", err)
	}
	r.db.Close()
	if err := r2.after(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(r.files.Exe); string(b) != "running v0.1.0" {
		t.Fatalf("exe after rollback %q", b)
	}
	if b, _ := os.ReadFile(r.files.Bad()); string(b) != "build v0.2.0" {
		t.Fatalf("bad after rollback %q", b)
	}
	// Auto mode doesn't put the rolled-back version straight back.
	r3 := newRig(t, gh, "v0.1.0")
	r3.svc.o.DataDir, r3.svc.o.Files = r.dataDir, r.files
	r3.svc.SetToken(ctx, "tok")
	r3.svc.SetMode(ctx, Auto, false)
	if err := r3.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if st := r3.svc.Status(ctx); r3.restarts != 0 || !strings.Contains(st.Waiting, "rolled it back") {
		t.Fatalf("reinstalled a rolled-back version: %+v", st)
	}
	state, _ := LoadState(r.dataDir)
	if state.Rollback != nil || len(state.History) != 2 || state.History[1].Kind != "rolled back" || state.History[1].Note != "" {
		t.Fatalf("state %+v", state)
	}
}

func TestPrereleasesOnlyWhenAsked(t *testing.T) {
	gh := &fakeGitHub{token: "tok"}
	gh.publish("v0.1.0", false, "build v0.1.0", "")
	gh.publish("v0.2.0-beta.1", true, "build v0.2.0-beta.1", "")
	r := newRig(t, gh, "v0.1.0")
	ctx := context.Background()
	r.svc.SetToken(ctx, "tok")
	r.svc.SetMode(ctx, Ask, false)
	r.svc.Check(ctx)
	if st := r.svc.Status(ctx); st.Available {
		t.Fatalf("offered a pre-release: %+v", st.Latest)
	}
	r.svc.SetMode(ctx, Ask, true)
	if err := r.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	st := r.svc.Status(ctx)
	if st.Ready != "v0.2.0-beta.1" || r.restarts != 0 {
		t.Fatalf("ask mode: %+v restarts %d", st, r.restarts)
	}
	if err := r.svc.Install(ctx); err != nil || r.restarts != 1 {
		t.Fatalf("install now: %v %d", err, r.restarts)
	}
}

func TestBadChecksumIsRejected(t *testing.T) {
	gh := &fakeGitHub{token: "tok"}
	gh.publish("v0.2.0", false, "build v0.2.0", strings.Repeat("ab", 32))
	r := newRig(t, gh, "v0.1.0")
	ctx := context.Background()
	r.svc.SetToken(ctx, "tok")
	err := r.svc.Check(ctx)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(r.files.New()); err == nil || r.restarts != 0 {
		t.Fatal("kept a bad download or restarted")
	}
	if st := r.svc.Status(ctx); !strings.Contains(st.LastError, "checksum") {
		t.Fatalf("last error %q", st.LastError)
	}
}

func TestSmokeTestMustReportTheVersion(t *testing.T) {
	gh := &fakeGitHub{token: "tok"}
	gh.publish("v0.2.0", false, "build v0.1.9", "") // wrong build in the release
	r := newRig(t, gh, "v0.1.0")
	ctx := context.Background()
	r.svc.SetToken(ctx, "tok")
	if err := r.svc.Check(ctx); err == nil || !strings.Contains(err.Error(), "expected v0.2.0") {
		t.Fatalf("got %v", err)
	}
	if r.restarts != 0 {
		t.Fatal("restarted")
	}
}

func TestDevBuildNeverUpdates(t *testing.T) {
	gh := &fakeGitHub{token: "tok"}
	r := newRig(t, gh, "dev")
	if err := r.svc.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "development build") {
		t.Fatalf("got %v", err)
	}
}

func TestOldBuildIsDroppedAfterHealthyRun(t *testing.T) {
	gh := &fakeGitHub{token: "tok"}
	r := newRig(t, gh, "v0.2.0")
	os.WriteFile(r.files.Old(), []byte("old"), 0o700)
	State{Rollback: &Step{From: "v0.1.0", To: "v0.2.0"}}.Save(r.dataDir)
	r.svc.dropOld()
	if _, err := os.Stat(r.files.Old()); err == nil {
		t.Fatal("old build kept")
	}
	if st, _ := LoadState(r.dataDir); st.Rollback != nil {
		t.Fatal("rollback still offered")
	}
}

func TestDefaultTellsAndPublicRepoNeedsNoToken(t *testing.T) {
	gh := &fakeGitHub{} // public: no token required
	gh.publish("v0.2.0", false, "build v0.2.0", "")
	r := newRig(t, gh, "v0.1.0")
	ctx := context.Background()
	if r.svc.Mode(ctx) != Ask {
		t.Fatalf("default mode %s", r.svc.Mode(ctx))
	}
	if err := r.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	st := r.svc.Status(ctx)
	if !st.Available || st.Ready != "v0.2.0" || r.restarts != 0 {
		t.Fatalf("should download and wait: %+v restarts %d", st, r.restarts)
	}
}

func TestSignedReleases(t *testing.T) {
	seed, pub, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	otherSeed, _, _ := GenerateKey()
	old := PublicKey
	PublicKey = pub
	t.Cleanup(func() { PublicKey = old })

	for _, c := range []struct {
		name, seed, want string
	}{
		{"signed", seed, ""},
		{"unsigned", "", "isn't signed"},
		{"wrong key", otherSeed, "signature doesn't match"},
	} {
		t.Run(c.name, func(t *testing.T) {
			gh := &fakeGitHub{}
			gh.publish("v0.2.0", false, "build v0.2.0", "")
			if c.seed != "" {
				rel := gh.releases[0]
				var sumsID int64
				for _, a := range rel["assets"].([]map[string]any) {
					if a["name"] == "SHA256SUMS" {
						sumsID = a["id"].(int64)
					}
				}
				sig, _ := Sign(c.seed, gh.assets[sumsID])
				gh.assets[99] = []byte(sig)
				rel["assets"] = append(rel["assets"].([]map[string]any), map[string]any{"id": int64(99), "name": SigAsset, "size": len(sig)})
			}
			r := newRig(t, gh, "v0.1.0")
			err := r.svc.Check(context.Background())
			if c.want == "" {
				if err != nil || r.svc.Status(context.Background()).Ready != "v0.2.0" {
					t.Fatalf("signed release refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if _, err := os.Stat(r.files.New()); err == nil {
				t.Fatal("kept an unverified download")
			}
		})
	}
}

func TestSharedRepoOnlyPicksThisApp(t *testing.T) {
	gh := &fakeGitHub{}
	gh.publish("v0.2.0", false, "build v0.2.0", "")
	// The studio's newer release in the same repo must be ignored.
	gh.releases = append([]map[string]any{{"tag_name": "studio-v9.0.0", "assets": []map[string]any{}}}, gh.releases...)
	r := newRig(t, gh, "v0.1.0")
	if err := r.svc.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := r.svc.Status(context.Background()); st.Latest == nil || st.Latest.Version != "v0.2.0" || st.Ready != "v0.2.0" {
		t.Fatalf("picked %+v", st.Latest)
	}
}

func TestNoReleaseClearsWhatWasSeenBefore(t *testing.T) {
	gh := &fakeGitHub{}
	gh.publish("v0.2.0", false, "build v0.2.0", "")
	r := newRig(t, gh, "v0.1.0")
	ctx := context.Background()
	if err := r.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	gh.releases = nil // e.g. the source changed to a repo without releases
	if err := r.svc.Check(ctx); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("got %v", err)
	}
	r2 := newRig(t, gh, "v0.1.0")
	r2.svc.o.Store = r.db
	if st := r2.svc.Status(ctx); st.Latest != nil || st.Available || st.Ready != "" {
		t.Fatalf("still offers %+v", st)
	}
	if st := r.svc.Status(ctx); st.Latest != nil || st.Ready != "" {
		t.Fatalf("in memory still offers %+v", st)
	}
}

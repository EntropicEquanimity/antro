// Package update keeps antro up to date from releases of its private GitHub
// repo (docs/SPEC.md §15.1). Where builds come from (Source), how files are
// swapped (Files) and when to install (Mode) are separate so each can change.
package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/vault"
)

// Mode is when an update is installed.
type Mode string

const (
	Auto Mode = "auto" // install by itself when idle
	Ask  Mode = "ask"  // download, then wait for "Install now"
	Off  Mode = "off"  // don't check
)

// TokenSecret is the app_secret name of the GitHub token.
const TokenSecret = "github-update-token"

// Settings keys.
const (
	keyMode       = "update_mode"
	keyPrerelease = "update_prerelease"
	keyLastCheck  = "update_last_check"
	keyLastError  = "update_last_error"
	keyLatest     = "update_latest" // JSON of the last release seen, so a restart still shows it
)

// Timing. Variables so tests can shorten them.
var (
	FirstCheck  = time.Minute
	Every       = 6 * time.Hour
	IdleRetry   = 5 * time.Minute
	HealthyFor  = 10 * time.Minute
	SmokeLimits = 30 * time.Second
)

// Options wire the service to the rest of antro.
type Options struct {
	Version string // running version
	Source  Source
	Files   Files
	Store   store.Store
	Vault   vault.Vault
	DataDir string
	DBPath  string
	Clock   clock.Clock
	Log     *slog.Logger
	// Backup copies the live database to path (which must not exist).
	Backup func(ctx context.Context, path string) error
	// Busy reports work that an install must not interrupt (uploads).
	Busy func() bool
	// Smoke runs the downloaded exe with "version" and returns its output.
	Smoke func(ctx context.Context, exe string) (string, error)
	// Restart stops antro gracefully and starts the exe again. afterStop,
	// if not nil, runs once antro has let go of its files.
	Restart func(afterStop func() error)
}

// Status is what Settings → Updates shows.
type Status struct {
	Current     string        `json:"current"`
	Dev         bool          `json:"dev"` // a local build; never updates itself
	Mode        Mode          `json:"mode"`
	Prerelease  bool          `json:"include_prereleases"`
	HasToken    bool          `json:"has_token"`
	Repo        string        `json:"repo"`
	LastCheck   time.Time     `json:"last_check"`
	LastError   string        `json:"last_error,omitempty"`
	Latest      *Release      `json:"latest,omitempty"`
	Available   bool          `json:"available"` // Latest is newer than Current
	Ready       string        `json:"ready,omitempty"`
	Busy        string        `json:"busy,omitempty"` // checking, downloading, installing
	Waiting     string        `json:"waiting,omitempty"`
	CanRollback bool          `json:"can_rollback"`
	RollbackTo  string        `json:"rollback_to,omitempty"`
	History     []HistoryItem `json:"history"`
}

// Service checks for, downloads and installs updates.
type Service struct {
	o       Options
	mu      sync.Mutex
	latest  *Release
	ready   string // version downloaded and verified as Files.New()
	busy    string
	waiting string
	repo    string
}

// New returns a Service.
func New(o Options, repo string) *Service {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Service{o: o, repo: repo}
}

// Dev reports whether the running build is a local one that never updates.
func (s *Service) Dev() bool {
	_, ok := ParseVersion(s.o.Version)
	return !ok
}

func (s *Service) setting(ctx context.Context, key, def string) string {
	v, ok, err := s.o.Store.Settings().Get(ctx, key)
	if err != nil || !ok {
		return def
	}
	return v
}

// DefaultMode is Ask: like Discord, antro checks on start and every few
// hours, downloads, and shows "update available" in the top bar; the person
// installs it with one click.
const DefaultMode = Ask

// Mode returns the install mode.
func (s *Service) Mode(ctx context.Context) Mode {
	switch m := Mode(s.setting(ctx, keyMode, string(DefaultMode))); m {
	case Auto, Ask, Off:
		return m
	}
	return DefaultMode
}

// SetMode stores the install mode and pre-release choice.
func (s *Service) SetMode(ctx context.Context, m Mode, prerelease bool) error {
	switch m {
	case Auto, Ask, Off:
	default:
		return fmt.Errorf("mode must be auto, ask or off")
	}
	if err := s.o.Store.Settings().Set(ctx, keyMode, string(m)); err != nil {
		return err
	}
	return s.o.Store.Settings().Set(ctx, keyPrerelease, fmt.Sprint(prerelease))
}

func (s *Service) prerelease(ctx context.Context) bool {
	return s.setting(ctx, keyPrerelease, "false") == "true"
}

func (s *Service) token(ctx context.Context) (string, error) {
	ct, err := s.o.Store.AppSecrets().Get(ctx, TokenSecret)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil // fine for a public releases repo
	}
	if err != nil {
		return "", err
	}
	b, err := s.o.Vault.Open(ct)
	return string(b), err
}

// SetToken checks the token against GitHub, then stores it sealed.
func (s *Service) SetToken(ctx context.Context, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("paste the token")
	}
	if err := s.o.Source.CheckAccess(ctx, token); err != nil {
		return err
	}
	ct, err := s.o.Vault.Seal([]byte(token))
	if err != nil {
		return err
	}
	return s.o.Store.AppSecrets().Put(ctx, TokenSecret, ct)
}

// ClearToken removes the stored token.
func (s *Service) ClearToken(ctx context.Context) error {
	return s.o.Store.AppSecrets().Delete(ctx, TokenSecret)
}

// Status reports the current state.
func (s *Service) Status(ctx context.Context) Status {
	st := Status{Current: s.o.Version, Dev: s.Dev(), Mode: s.Mode(ctx), Prerelease: s.prerelease(ctx), Repo: s.repo}
	_, err := s.o.Store.AppSecrets().Get(ctx, TokenSecret)
	st.HasToken = err == nil
	if t, err := time.Parse(time.RFC3339, s.setting(ctx, keyLastCheck, "")); err == nil {
		st.LastCheck = t
	}
	st.LastError = s.setting(ctx, keyLastError, "")
	s.mu.Lock()
	st.Latest, st.Ready, st.Busy, st.Waiting = s.latest, s.ready, s.busy, s.waiting
	s.mu.Unlock()
	if st.Latest == nil {
		var rel Release
		if json.Unmarshal([]byte(s.setting(ctx, keyLatest, "")), &rel) == nil && rel.Version != "" {
			st.Latest = &rel
		}
	}
	if st.Latest != nil {
		st.Available = s.newer(st.Latest.Version)
	}
	if state, err := LoadState(s.o.DataDir); err == nil {
		st.History = state.History
		if state.Rollback != nil {
			if _, err := os.Stat(s.o.Files.Old()); err == nil {
				st.CanRollback, st.RollbackTo = true, state.Rollback.From
			}
		}
	}
	for i, j := 0, len(st.History)-1; i < j; i, j = i+1, j-1 {
		st.History[i], st.History[j] = st.History[j], st.History[i] // newest first
	}
	return st
}

func (s *Service) newer(v string) bool {
	cur, ok := ParseVersion(s.o.Version)
	nv, ok2 := ParseVersion(v)
	return ok && ok2 && cur.Less(nv)
}

func (s *Service) setBusy(b string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b != "" && s.busy != "" {
		return false
	}
	s.busy = b
	return true
}

// ErrBusy means a check or install is already running.
var ErrBusy = errors.New("an update check or install is already running")

// Check looks for a newer release and downloads and verifies it. In Auto
// mode it then installs when antro is idle. It returns the new status.
func (s *Service) Check(ctx context.Context) error {
	if s.Dev() {
		return errors.New("this is a development build (version " + s.o.Version + "); it doesn't update itself")
	}
	if !s.setBusy("checking") {
		return ErrBusy
	}
	err := s.check(ctx)
	s.setBusy("")
	msg := ""
	if err != nil && !errors.Is(err, ErrNoRelease) {
		msg = err.Error()
	}
	_ = s.o.Store.Settings().Set(ctx, keyLastCheck, s.o.Clock.Now().Format(time.RFC3339))
	_ = s.o.Store.Settings().Set(ctx, keyLastError, msg)
	if err != nil {
		if !errors.Is(err, ErrNoRelease) {
			s.o.Log.Warn("update check failed", "err", err)
		}
		return err
	}
	if s.Mode(ctx) == Auto {
		return s.maybeInstall(ctx)
	}
	return nil
}

func (s *Service) check(ctx context.Context) error {
	tok, err := s.token(ctx)
	if err != nil {
		return err
	}
	rel, err := s.o.Source.Latest(ctx, tok, s.prerelease(ctx))
	if errors.Is(err, ErrNoRelease) {
		// Forget what an earlier check (or an earlier source) saw, so the page
		// doesn't keep offering a release that isn't there.
		s.mu.Lock()
		s.latest, s.ready = nil, ""
		s.mu.Unlock()
		_ = s.o.Store.Settings().Set(ctx, keyLatest, "")
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.latest = &rel
	ready := s.ready
	s.mu.Unlock()
	if b, err := json.Marshal(rel); err == nil {
		_ = s.o.Store.Settings().Set(ctx, keyLatest, string(b))
	}
	if !s.newer(rel.Version) {
		return nil
	}
	if ready == rel.Version {
		if _, err := os.Stat(s.o.Files.New()); err == nil {
			return nil
		}
	}
	s.setBusyForce("downloading")
	if err := s.download(ctx, tok, rel); err != nil {
		_ = os.Remove(s.o.Files.New())
		return err
	}
	s.mu.Lock()
	s.ready = rel.Version
	s.mu.Unlock()
	s.o.Log.Info("update downloaded and verified", "version", rel.Version)
	return nil
}

func (s *Service) setBusyForce(b string) { s.mu.Lock(); s.busy = b; s.mu.Unlock() }

// download fetches antro.exe and SHA256SUMS, checks the hash, and smoke
// tests the new exe.
func (s *Service) download(ctx context.Context, tok string, rel Release) error {
	exeAsset, ok := rel.Asset("antro.exe")
	if !ok {
		return fmt.Errorf("release %s has no antro.exe", rel.Version)
	}
	sumAsset, ok := rel.Asset("SHA256SUMS")
	if !ok {
		return fmt.Errorf("release %s has no SHA256SUMS", rel.Version)
	}
	var sums strings.Builder
	if err := s.o.Source.Download(ctx, tok, sumAsset, &sums); err != nil {
		return fmt.Errorf("SHA256SUMS: %w", err)
	}
	if PublicKey != "" {
		sigAsset, ok := rel.Asset(SigAsset)
		if !ok {
			return fmt.Errorf("release %s isn't signed; not installing it", rel.Version)
		}
		var sig strings.Builder
		if err := s.o.Source.Download(ctx, tok, sigAsset, &sig); err != nil {
			return fmt.Errorf("%s: %w", SigAsset, err)
		}
		if err := Verify(PublicKey, []byte(sums.String()), sig.String()); err != nil {
			return err
		}
	}
	want := ""
	sc := bufio.NewScanner(strings.NewReader(sums.String()))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == "antro.exe" {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return errors.New("SHA256SUMS has no line for antro.exe")
	}
	tmp := s.o.Files.New() + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = s.o.Source.Download(ctx, tok, exeAsset, io.MultiWriter(out, h))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("antro.exe: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		os.Remove(tmp)
		return fmt.Errorf("antro.exe failed its checksum (got %s, want %s)", got[:12], want[:12])
	}
	if err := os.Rename(tmp, s.o.Files.New()); err != nil {
		return err
	}
	if s.o.Smoke != nil {
		sctx, cancel := context.WithTimeout(ctx, SmokeLimits)
		defer cancel()
		outText, err := s.o.Smoke(sctx, s.o.Files.New())
		if err != nil {
			return fmt.Errorf("the new build didn't start: %w", err)
		}
		if !strings.Contains(outText, rel.Version) {
			return fmt.Errorf("the new build reports %q, expected %s", strings.TrimSpace(outText), rel.Version)
		}
	}
	return nil
}

// maybeInstall installs the ready build if antro is idle; otherwise it notes
// what it waits for and Run tries again later.
func (s *Service) maybeInstall(ctx context.Context) error {
	s.mu.Lock()
	ready := s.ready
	s.mu.Unlock()
	if ready == "" {
		return nil
	}
	if st, err := LoadState(s.o.DataDir); err == nil && st.Skip == ready {
		s.mu.Lock()
		s.waiting = "not installed automatically because you rolled it back; use Install now to try it again"
		s.mu.Unlock()
		return nil
	}
	if s.o.Busy != nil && s.o.Busy() {
		s.mu.Lock()
		s.waiting = "waiting for uploads in progress to finish"
		s.mu.Unlock()
		return nil
	}
	return s.Install(ctx)
}

// Install backs up the database, swaps in the downloaded build and restarts.
func (s *Service) Install(ctx context.Context) error {
	s.mu.Lock()
	ready := s.ready
	s.mu.Unlock()
	if ready == "" {
		return errors.New("no update has been downloaded yet; use Check now")
	}
	if !s.setBusy("installing") {
		return ErrBusy
	}
	fail := func(err error) error {
		s.setBusyForce("")
		s.o.Log.Error("update install failed", "version", ready, "err", err)
		if st, lerr := LoadState(s.o.DataDir); lerr == nil {
			st.Pending = nil
			st.History = append(st.History, HistoryItem{At: s.o.Clock.Now(), Kind: "failed", From: s.o.Version, To: ready, Note: err.Error()})
			_ = st.Save(s.o.DataDir)
		}
		return err
	}
	backups := filepath.Join(s.o.DataDir, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		return fail(err)
	}
	backup := filepath.Join(backups, "pre-"+ready+".db")
	_ = os.Remove(backup)
	if s.o.Backup != nil {
		if err := s.o.Backup(ctx, backup); err != nil {
			return fail(fmt.Errorf("backing up the database: %w", err))
		}
	}
	st, err := LoadState(s.o.DataDir)
	if err != nil {
		return fail(err)
	}
	st.Pending = &Step{From: s.o.Version, To: ready, Backup: backup, At: s.o.Clock.Now()}
	st.Skip = ""
	if err := st.Save(s.o.DataDir); err != nil {
		return fail(err)
	}
	if err := s.o.Files.Swap(); err != nil {
		return fail(err)
	}
	s.o.Log.Info("installing update; restarting", "from", s.o.Version, "to", ready)
	s.o.Restart(nil)
	return nil
}

// Rollback stops antro, puts the previous build and the pre-update database
// back, and starts the previous build.
func (s *Service) Rollback(ctx context.Context) error {
	st := s.Status(ctx)
	if !st.CanRollback {
		return errors.New("there is no update to roll back")
	}
	s.o.Log.Info("rolling back", "from", s.o.Version, "to", st.RollbackTo)
	s.o.Restart(func() error {
		_, err := RollbackOffline(s.o.DataDir, s.o.DBPath, s.o.Files, s.o.Clock.Now())
		return err
	})
	return nil
}

// Started records the outcome of an install the previous copy began, and
// removes a rolled-back build. Call it once on start.
func (s *Service) Started(ctx context.Context) {
	_ = os.Remove(s.o.Files.Bad())
	_ = os.Remove(s.o.Files.New() + ".part")
	st, err := LoadState(s.o.DataDir)
	if err != nil || st.Pending == nil {
		return
	}
	p := *st.Pending
	st.Pending = nil
	if p.To == s.o.Version {
		st.Rollback = &p
		st.History = append(st.History, HistoryItem{At: s.o.Clock.Now(), Kind: "updated", From: p.From, To: p.To})
		_ = s.o.Store.Activity().Add(ctx, store.Activity{At: s.o.Clock.Now(), Actor: "system", Verb: "updated", ObjectType: "app", Message: "Updated antro " + p.From + " → " + p.To})
		s.o.Log.Info("update installed", "from", p.From, "to", p.To)
	} else {
		st.History = append(st.History, HistoryItem{At: s.o.Clock.Now(), Kind: "failed", From: p.From, To: p.To, Note: "started as " + s.o.Version})
	}
	_ = st.Save(s.o.DataDir)
}

// Run checks one minute after start and then every 6 hours, retries a
// waiting Auto install every 5 minutes, and removes the previous build once
// this one has run healthy for 10 minutes.
func (s *Service) Run(ctx context.Context) {
	healthy := time.NewTimer(HealthyFor)
	defer healthy.Stop()
	next := time.NewTimer(FirstCheck)
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-healthy.C:
			s.dropOld()
		case <-next.C:
			wait := Every
			if s.Mode(ctx) != Off && !s.Dev() {
				_ = s.Check(ctx)
				s.mu.Lock()
				if s.waiting != "" && s.ready != "" && !strings.Contains(s.waiting, "rolled it back") {
					s.waiting = ""
					wait = IdleRetry
				}
				s.mu.Unlock()
			}
			next.Reset(wait)
		}
	}
}

// dropOld deletes the previous build: past this point there's no rollback.
func (s *Service) dropOld() {
	if _, err := os.Stat(s.o.Files.Old()); err != nil {
		return
	}
	if err := os.Remove(s.o.Files.Old()); err != nil {
		s.o.Log.Warn("could not remove the previous build", "err", err)
		return
	}
	if st, err := LoadState(s.o.DataDir); err == nil && st.Rollback != nil {
		st.Rollback = nil
		_ = st.Save(s.o.DataDir)
	}
}

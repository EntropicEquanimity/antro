// Package app is antro's composition root: the one place that chooses concrete
// implementations (SQLite, DPAPI, platform modules, ...) and wires them together.
// Swapping an implementation means changing this file, not the features.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EntropicEquanimity/antro/internal/accounts"
	"github.com/EntropicEquanimity/antro/internal/agents"
	"github.com/EntropicEquanimity/antro/internal/analytics"
	"github.com/EntropicEquanimity/antro/internal/backup"
	"github.com/EntropicEquanimity/antro/internal/brands"
	"github.com/EntropicEquanimity/antro/internal/briefs"
	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/config"
	"github.com/EntropicEquanimity/antro/internal/content"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/httpapi"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/launcher"
	"github.com/EntropicEquanimity/antro/internal/notify"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/platform/facebook"
	"github.com/EntropicEquanimity/antro/internal/platform/instagram"
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
	"github.com/EntropicEquanimity/antro/internal/platform/tiktok"
	"github.com/EntropicEquanimity/antro/internal/platform/x"
	"github.com/EntropicEquanimity/antro/internal/platform/youtube"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/quota"
	"github.com/EntropicEquanimity/antro/internal/rules"
	"github.com/EntropicEquanimity/antro/internal/session"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
	"github.com/EntropicEquanimity/antro/internal/update"
	"github.com/EntropicEquanimity/antro/internal/uploads"
	"github.com/EntropicEquanimity/antro/internal/vault"
	"github.com/EntropicEquanimity/antro/internal/version"
	"github.com/EntropicEquanimity/antro/internal/web"
)

// App holds the running services.
type App struct {
	Cfg       config.Config
	Log       *slog.Logger
	Clock     clock.Clock
	Bus       events.Bus
	Vault     vault.Vault
	Store     *sqlite.DB
	Platforms *platform.Registry
	Quota     *quota.Meter
	Accounts  *accounts.Service
	Analytics *analytics.Service
	Posts     *posts.Service
	Agents    *agents.Service
	Content   *content.Service
	Updates   *update.Service
	Notices   *notify.Service
	Backups   *backup.Service
	Handler   http.Handler
	Session   *session.Manager // nil when server.trust_local_programs is on
	logFile   io.Closer
	work      context.Context // background work (uploads, sync); ends on shutdown
	stopWork  context.CancelFunc
	quit      chan struct{} // closed by Stop or Restart
	quitOnce  sync.Once
	restart   atomic.Bool
	afterStop func() error
	closeOnce sync.Once
}

// GoogleClientFile is where a downloaded Google OAuth client JSON is picked up
// on start, as an alternative to pasting it on the Accounts page.
func GoogleClientFile(cfg config.Config) string {
	return filepath.Join(cfg.Data.Dir, "google-client.json")
}

// MetaAppFile is where the Meta app credentials JSON ({"app_id", "app_secret"})
// is picked up on start, as an alternative to pasting it on the Accounts page.
func MetaAppFile(cfg config.Config) string {
	return filepath.Join(cfg.Data.Dir, "meta-app.json")
}

// New builds every service from cfg. Call Close when done.
func New(ctx context.Context, cfg config.Config, logOut io.Writer) (*App, error) {
	if cfg.Data.MediaDir == "" {
		cfg.Data.MediaDir = filepath.Join(cfg.Data.Dir, "media")
	}
	for _, d := range []string{cfg.Data.Dir, cfg.Data.MediaDir, filepath.Join(cfg.Data.Dir, "logs")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	a := &App{Cfg: cfg, Clock: clock.Real{}, Bus: events.NewMemory(), Platforms: platform.NewRegistry(), quit: make(chan struct{})}

	lf, err := os.OpenFile(filepath.Join(cfg.Data.Dir, "logs", "antro-"+time.Now().Format("2006-01-02")+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	a.logFile = lf
	a.Log = slog.New(slog.NewJSONHandler(io.MultiWriter(lf, logOut), &slog.HandlerOptions{Level: slog.LevelInfo}))

	if a.Vault, err = vault.NewDefault(cfg.Data.Dir); err != nil {
		a.Close()
		return nil, fmt.Errorf("vault: %w", err)
	}
	if err := vault.SelfTest(a.Vault); err != nil {
		a.Close()
		return nil, fmt.Errorf("vault self-test (%s): %w", a.Vault.Name(), err)
	}
	if a.Store, err = sqlite.Open(ctx, filepath.Join(cfg.Data.Dir, "antro.db")); err != nil {
		a.Close()
		return nil, fmt.Errorf("database: %w", err)
	}

	a.work, a.stopWork = context.WithCancel(context.Background())
	a.Quota = quota.NewMeter(a.Store.Usage(), a.Clock)
	a.Accounts = accounts.New(accounts.Options{Store: a.Store, Vault: a.Vault, Platforms: a.Platforms, Clock: a.Clock, Bus: a.Bus, Log: a.Log, BaseURL: a.URL()})

	// Platform modules register here (YouTube, then Meta; X and TikTok below).
	yt := youtube.New(youtube.Options{
		AppConfig: func(ctx context.Context) ([]byte, error) { return a.Accounts.AppSecret(ctx, youtube.AppSecretName) },
		Quota:     a.Quota,
		Resume:    uploads.ResumeStore{Repo: a.Store.UploadSessions(), Platform: youtube.ID, Log: a.Log},
		Clock:     a.Clock,
	})
	a.Quota.Define(youtube.ID, youtube.Buckets()...)
	if err := a.Platforms.Register(yt); err != nil {
		a.Close()
		return nil, err
	}
	checkGoogle := func(b []byte) error { _, err := youtube.ParseClientJSON(b); return err }
	if ok, err := a.Accounts.ImportAppSecretFile(ctx, youtube.AppSecretName, GoogleClientFile(cfg), checkGoogle); err != nil {
		a.Log.Warn("google-client.json not imported", "err", err)
	} else if ok {
		a.Log.Info("imported Google OAuth client from google-client.json")
	}

	core := &meta.Core{AppConfig: func(ctx context.Context) ([]byte, error) { return a.Accounts.AppSecret(ctx, meta.AppSecretName) }}
	ig := instagram.New(instagram.Options{Core: core, Resume: uploads.ResumeStore{Repo: a.Store.UploadSessions(), Platform: instagram.ID, Log: a.Log}, Clock: a.Clock})
	fb := facebook.New(facebook.Options{Core: core, Quota: a.Quota, Resume: uploads.ResumeStore{Repo: a.Store.UploadSessions(), Platform: facebook.ID, Log: a.Log}, Clock: a.Clock})
	a.Quota.Define(facebook.ID, facebook.Buckets()...)
	for _, p := range []platform.Platform{ig, fb} {
		if err := a.Platforms.Register(p); err != nil {
			a.Close()
			return nil, err
		}
	}
	checkMeta := func(b []byte) error { _, err := meta.ParseAppJSON(b); return err }
	if ok, err := a.Accounts.ImportAppSecretFile(ctx, meta.AppSecretName, MetaAppFile(cfg), checkMeta); err != nil {
		a.Log.Warn("meta-app.json not imported", "err", err)
	} else if ok {
		a.Log.Info("imported Meta app credentials from meta-app.json")
	}

	// Manual platforms: antro prepares kits and reminds, the person posts.
	for _, p := range []platform.Platform{x.New(), tiktok.New()} {
		if err := a.Platforms.Register(p); err != nil {
			a.Close()
			return nil, err
		}
	}

	a.Notices = &notify.Service{Store: a.Store, Clock: a.Clock, Bus: a.Bus, Log: a.Log, Location: cfg.Location(), Toast: a.Toast,
		Describe: func(ctx context.Context, p store.Post) (string, string) {
			t, err := a.Posts.Target(ctx, p)
			if err != nil {
				return "", ""
			}
			who := t.Platform.Capabilities().Name
			if b, err := a.Store.Brands().Get(ctx, t.Account.BrandID); err == nil {
				who += " — " + b.Name
			}
			return who, t.Publish.Title
		}}
	a.Backups = &backup.Service{Dir: filepath.Join(cfg.Data.Dir, "backups"), Clock: a.Clock, Copy: a.Store.BackupTo, Log: a.Log,
		OnFail: func(err error) {
			a.Notices.Send(a.work, "backup_failed", "The daily backup failed", err.Error(), "/settings#backups")
		}}
	a.Analytics = analytics.New(analytics.Options{Store: a.Store, Platforms: a.Platforms, Sessions: a.Accounts, Clock: a.Clock, Log: a.Log})
	ruleSvc := &rules.Service{Store: a.Store, Clock: a.Clock, Bus: a.Bus}
	a.Posts = posts.New(posts.Options{Notify: a.Notify, Rules: ruleSvc, Store: a.Store, Platforms: a.Platforms, Sessions: a.Accounts, Clock: a.Clock, Bus: a.Bus, Log: a.Log, Location: cfg.Location()})
	ruleSvc.OnResume = func(ctx context.Context, d time.Duration) error { return a.Posts.ShiftVetoWindows(ctx, d) }
	a.Agents = &agents.Service{Store: a.Store, Clock: a.Clock, Bus: a.Bus}
	a.Content = content.New(content.Options{AgentRoots: cfg.Agents.MediaRoots, Store: a.Store, Posts: a.Posts, MediaDir: cfg.Data.MediaDir, Clock: a.Clock, Bus: a.Bus, Log: a.Log,
		Probe: content.FFProbe(func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return launcher.Command(ctx, name, args...)
		})})

	exe, _ := launcher.Exe()
	a.Updates = update.New(update.Options{
		Version: version.Version,
		Source:  update.GitHubReleases{Repo: cfg.Update.Repo, APIBase: cfg.Update.APIBase, TagPrefix: cfg.Update.TagPrefix},
		Files:   update.Files{Exe: exe},
		Store:   a.Store, Vault: a.Vault, Clock: a.Clock, Log: a.Log,
		DataDir: cfg.Data.Dir,
		DBPath:  filepath.Join(cfg.Data.Dir, "antro.db"),
		Backup:  a.Store.BackupTo,
		Busy:    a.Posts.Busy,
		Smoke: func(ctx context.Context, exe string) (string, error) {
			out, err := launcher.Command(ctx, exe, "version").CombinedOutput()
			return string(out), err
		},
		Restart: a.RestartThen,
	}, cfg.Update.Repo)

	apps := []httpapi.AppDef{
		{Name: youtube.AppSecretName, Label: "Google (YouTube)", Platforms: []string{youtube.ID}, Check: checkGoogle,
			Find: func() (httpapi.FoundFile, bool) {
				return findDownloadedClient(downloadDirs(), checkGoogle, a.Clock.Now())
			}},
		{Name: meta.AppSecretName, Label: "Meta (Instagram and Facebook)", Platforms: []string{instagram.ID, facebook.ID}, Check: checkMeta},
	}
	ui, err := web.New(web.Options{Version: version.Version, Location: cfg.Location(), Clock: a.Clock, Status: a.status, Log: a.Log,
		Notice: a.notice,
		Data: map[string]func(*http.Request) (any, error){"accounts": a.accountsPage(apps), "settings": a.settingsPage, "setup": a.setupPage,
			"content": a.contentPage, "content-detail": a.contentDetailPage,
			"approvals": noData, "manual": noData, "analytics": noData, "activity": noData, "briefs": noData, "agents": noData}})
	if err != nil {
		a.Close()
		return nil, err
	}
	if !cfg.Server.TrustLocalPrograms {
		if a.Session, err = session.Load(cfg.Data.Dir); err != nil {
			a.Close()
			return nil, fmt.Errorf("session secret: %w", err)
		}
	}
	a.Handler = httpapi.New(httpapi.Deps{Session: a.Session, Notices: a.Notices, Backups: a.Backups, Version: version.Version, Instance: id.New(), System: a, MediaDir: cfg.Data.MediaDir, Updates: a.Updates, Port: cfg.Server.Port, Store: a.Store, Vault: a.Vault, Clock: a.Clock, UI: ui, Log: a.Log,
		Platforms: a.Platforms, Accounts: a.Accounts, Analytics: a.Analytics, Brands: brands.Service{Store: a.Store, Clock: a.Clock}, Content: a.Content, Posts: a.Posts, Agents: a.Agents, Rules: ruleSvc, Briefs: &briefs.Service{Store: a.Store, Clock: a.Clock}, Quota: a.Quota, Apps: apps, Location: cfg.Location()})
	return a, nil
}

func (a *App) status(ctx context.Context) []web.StatusItem {
	db := "ok"
	if err := a.Store.Ping(ctx); err != nil {
		db = err.Error()
	}
	schema, _ := a.Store.SchemaVersion(ctx)
	return []web.StatusItem{
		{Label: "Version", Value: version.Version},
		{Label: "Address", Value: "http://127.0.0.1:" + strconv.Itoa(a.Cfg.Server.Port)},
		{Label: "Database", Value: db + " · schema v" + strconv.Itoa(schema)},
		{Label: "Secret vault", Value: a.Vault.Name()},
		{Label: "Data folder", Value: a.Cfg.Data.Dir},
		{Label: "Platforms", Value: strconv.Itoa(len(a.Platforms.All())) + " registered"},
	}
}

// SignedInURL is the dashboard address with a one-time sign-in for the
// browser it opens in (the plain address when the secret is off).
func (a *App) SignedInURL() string {
	if a.Session == nil {
		return a.URL()
	}
	return strings.TrimRight(a.URL(), "/") + "/session/enter?code=" + a.Session.NewCode()
}

// URL is the dashboard address.
func (a *App) URL() string { return "http://127.0.0.1:" + strconv.Itoa(a.Cfg.Server.Port) + "/" }

// Stop asks Serve to shut down gracefully, as if Ctrl+C was pressed.
func (a *App) Stop() { a.quitOnce.Do(func() { close(a.quit) }) }

// Restart is Stop, and RestartRequested reports true afterwards so the caller
// starts a fresh copy once this one has let go of the port and database.
func (a *App) Restart() { a.RestartThen(nil) }

// RestartThen is Restart; fn, if not nil, runs after antro has closed its
// files and before the fresh copy starts (used by rollback).
func (a *App) RestartThen(fn func() error) {
	a.afterStop = fn
	a.restart.Store(true)
	a.Stop()
}

// RunAfterStop runs the function given to RestartThen, if any. Call it after
// Close.
func (a *App) RunAfterStop() error {
	if a.afterStop == nil {
		return nil
	}
	return a.afterStop()
}

// RestartRequested reports whether Restart was called.
func (a *App) RestartRequested() bool { return a.restart.Load() }

// listen binds the port, retrying briefly: right after a restart the previous
// copy may still be letting go of it.
func listen(port int, wait time.Duration) (net.Listener, error) {
	deadline := time.Now().Add(wait)
	for {
		ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err == nil || time.Now().After(deadline) {
			return ln, err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// Serve runs the HTTP server until ctx is cancelled or Stop is called, then
// shuts down gracefully. ready, if not nil, is called once the port is listening.
func (a *App) Serve(ctx context.Context, ready func()) error {
	ln, err := listen(a.Cfg.Server.Port, 30*time.Second)
	if err != nil {
		return fmt.Errorf("port %d: %w (is antro already running?)", a.Cfg.Server.Port, err)
	}
	srv := &http.Server{Handler: a.Handler, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	a.Log.Info("antro started", "url", a.URL(), "version", version.Version, "vault", a.Vault.Name())
	a.Bus.Publish(events.Event{Type: "app.started", At: a.Clock.Now(), Actor: "system"})
	go a.Accounts.RunSync(a.work, 6*time.Hour)
	go a.Analytics.RunSync(a.work, 6*time.Hour)
	go a.Posts.Run(a.work)
	stopWatch := a.Notices.Watch()
	defer stopWatch()
	go a.Notices.Run(a.work)
	go a.watchExpiry(a.work)
	go a.Backups.Run(a.work)
	_ = a.Store.Notices().Prune(a.work, a.Clock.Now().AddDate(0, -3, 0))
	a.Updates.Started(a.work)
	go a.Updates.Run(a.work)
	if ready != nil {
		ready()
	}
	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	case <-a.quit:
	}
	a.Log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = srv.Shutdown(sctx)
	// Uploads stop at their next chunk; their sessions are saved for resuming.
	a.stopWork()
	a.Posts.Wait(30 * time.Second)
	return err
}

// FirstRun reports whether this is the first start, and records that it happened.
func (a *App) FirstRun(ctx context.Context) bool {
	_, done, err := a.Store.Settings().Get(ctx, "first_run_done")
	if err != nil || done {
		return false
	}
	_ = a.Store.Settings().Set(ctx, "first_run_done", a.Clock.Now().Format(time.RFC3339))
	return true
}

// Close releases resources. Calling it more than once is fine.
func (a *App) Close() { a.closeOnce.Do(a.close) }

func (a *App) close() {
	if a.stopWork != nil {
		a.stopWork()
	}
	if a.Store != nil {
		a.Store.Close()
	}
	if a.logFile != nil {
		a.logFile.Close()
	}
}

// notice is the header link shown on every page when an update waits for
// the person.
func (a *App) notice(ctx context.Context) (string, string) {
	for _, e := range a.expiringSignIns(ctx) {
		if e.Left <= warnBefore {
			return expiryText(e), "/accounts?reconnect=" + e.Account.ID
		}
	}
	st := a.Updates.Status(ctx)
	switch {
	case st.Ready != "" && st.Mode != update.Auto:
		return "Update ready: antro " + st.Ready + " · Install", "/settings#updates"
	case st.Available && st.Latest != nil:
		return "Update available: antro " + st.Latest.Version, "/settings#updates"
	}
	return "", ""
}

// settingsData is the Settings page: the update status (its fields are used
// directly by the template) plus where things are on this PC.
type settingsData struct {
	update.Status
	Zone, DataDir, MediaDir, BackupDir, Address string
	SessionOn                                   bool
}

func (a *App) settingsPage(r *http.Request) (any, error) {
	return settingsData{Status: a.Updates.Status(r.Context()), Zone: a.Cfg.Location().String(), DataDir: a.Cfg.Data.Dir,
		MediaDir: a.Cfg.Data.MediaDir, BackupDir: a.Backups.Dir, Address: strings.TrimRight(a.URL(), "/"), SessionOn: a.Session != nil}, nil
}

// noData is for pages the browser fills in from the API.
func noData(*http.Request) (any, error) { return struct{}{}, nil }

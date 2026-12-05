// Package httpapi is antro's local HTTP layer: the JSON API under /api/v1 and the
// dashboard UI mounted at /. It only ever listens on loopback and refuses
// requests whose Host or Origin isn't the local dashboard (DNS rebinding and
// cross-site protection).
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/session"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/vault"
)

// Deps are the services the HTTP layer needs. Everything is an interface so
// tests can pass fakes.
type Deps struct {
	Version  string
	Instance string // changes on every start, so a client can tell a restart finished
	Port     int
	Store    store.Store
	Vault    vault.Vault
	Clock    clock.Clock
	UI       http.Handler // dashboard; nil = API only
	Log      *slog.Logger

	// Feature services; a nil service leaves its endpoints out.
	Platforms *platform.Registry
	Accounts  AccountsService
	Brands    BrandsService
	Content   ContentService
	Posts     PostsService
	Quota     QuotaReporter
	Apps      []AppDef
	Location  *time.Location   // antro's time zone, for local times in requests
	System    SystemControl    // stop and restart; nil leaves them out
	MediaDir  string           // where dropped files are stored; empty leaves POST /media out
	Updates   UpdateService    // self-update; nil leaves /update out
	Agents    AgentsService    // agent tokens; nil = no agent access
	Rules     RulesService     // release rules and guardrails; nil leaves them out
	Briefs    BriefsService    // briefs; nil leaves them out
	Analytics AnalyticsService // analytics; nil leaves them out
	Notices   NoticesService   // bell and notification settings; nil leaves them out
	Backups   BackupService    // database copies; nil leaves them out
	Session   *session.Manager // nil = a request without a token is trusted as the person
}

// New returns the root handler.
func New(d Deps) http.Handler {
	if d.Clock == nil {
		d.Clock = clock.Real{}
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	mux := http.NewServeMux()
	if d.Platforms == nil {
		d.Platforms = platform.NewRegistry()
	}
	mux.HandleFunc("GET /api/v1/health", d.health)
	d.mountAccounts(mux)
	if d.Analytics != nil {
		d.mountAnalytics(mux)
	}
	d.mountContent(mux)
	d.mountSystem(mux)
	d.mountMedia(mux)
	d.mountUpdate(mux)
	d.mountAgents(mux)
	d.mountSession(mux)
	d.mountCare(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
	if d.UI != nil {
		mux.Handle("/", d.UI)
	}
	return d.logRequests(LocalOnly(d.Port, d.authenticate(mux)))
}

func (d Deps) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status, code, db := "ok", http.StatusOK, "ok"
	if err := d.Store.Ping(ctx); err != nil {
		status, code, db = "degraded", http.StatusServiceUnavailable, err.Error()
	}
	vaultName := ""
	if d.Vault != nil {
		vaultName = d.Vault.Name()
	}
	WriteJSON(w, code, map[string]any{
		"app":      "antro",
		"status":   status,
		"version":  d.Version,
		"instance": d.Instance,
		"time":     d.Clock.Now().Format(time.RFC3339),
		"database": db,
		"vault":    vaultName,
	})
}

// LocalOnly rejects requests that don't come to the local dashboard address.
func LocalOnly(port int, next http.Handler) http.Handler {
	hosts := map[string]bool{}
	origins := map[string]bool{}
	for _, h := range []string{"127.0.0.1", "localhost"} {
		hp := h + ":" + itoa(port)
		hosts[hp] = true
		origins["http://"+hp] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hosts[r.Host] {
			WriteError(w, http.StatusForbidden, "forbidden_host", "antro only answers on its local address")
			return
		}
		if o := r.Header.Get("Origin"); o != "" && !origins[o] {
			WriteError(w, http.StatusForbidden, "forbidden_origin", "cross-site requests are refused")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(c int) { s.code = c; s.ResponseWriter.WriteHeader(c) }

func (d Deps) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(sw, r)
		// Path only: query strings can carry OAuth codes and must never be logged.
		d.Log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.code, "ms", time.Since(start).Milliseconds())
	})
}

// WriteJSON writes v as JSON with status code.
func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError writes the API's error shape: {"error":{"code":..,"message":..}}.
func WriteError(w http.ResponseWriter, code int, errCode, msg string) {
	WriteJSON(w, code, map[string]any{"error": map[string]string{"code": errCode, "message": msg}})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

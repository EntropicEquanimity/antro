package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/session"
)

// Who is calling (docs/SPEC.md §11.2). A request with a bearer token is that
// agent. A request without one is the person: the dashboard, the antro
// command line, or anything else on this PC the person runs themselves.
// Agents are given tokens and told to use them; the API never lets a token
// holder do what only the person may (below), whatever the request says.

type actorKey struct{}

// actorOf is who made the request: "person" or "agent:<name>".
func actorOf(r *http.Request) string {
	if a, ok := r.Context().Value(actorKey{}).(string); ok {
		return a
	}
	return posts.ActorPerson
}

// agentWrites lists the only changing requests an agent token may make.
// Anything else that isn't a read is refused with person_required, so a
// new endpoint is person-only until it is added here on purpose.
var agentWrites = []*regexp.Regexp{
	regexp.MustCompile(`^POST /api/v1/content$`),
	regexp.MustCompile(`^PATCH /api/v1/content/[^/]+$`),
	regexp.MustCompile(`^POST /api/v1/content/[^/]+/(media|posts)$`),
	regexp.MustCompile(`^(PATCH|DELETE) /api/v1/posts/[^/]+$`),
	regexp.MustCompile(`^POST /api/v1/posts/[^/]+/(validate|submit|withdraw)$`),
	regexp.MustCompile(`^POST /api/v1/briefs/[^/]+/claim$`),
	regexp.MustCompile(`^PATCH /api/v1/briefs/[^/]+$`),
	regexp.MustCompile(`^POST /api/v1/activity$`),
	regexp.MustCompile(`^POST /api/v1/accounts/[^/]+/sync$`),
}

func agentMayWrite(method, path string) bool {
	key := method + " " + path
	for _, re := range agentWrites {
		if re.MatchString(key) {
			return true
		}
	}
	return false
}

// authenticate sets the request's actor and enforces what agents can do.
func (d Deps) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if h == "" {
			d.requirePerson(next, w, r)
			return
		}
		tok, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || d.Agents == nil {
			WriteError(w, http.StatusUnauthorized, "invalid_token", "send the agent token as 'Authorization: Bearer <token>'")
			return
		}
		a, err := d.Agents.Authenticate(r.Context(), strings.TrimSpace(tok))
		if err != nil {
			WriteError(w, http.StatusUnauthorized, "invalid_token", "this agent token is unknown or was revoked; ask the person for a new one")
			return
		}
		actor := "agent:" + a.ID
		isRead := r.Method == http.MethodGet || r.Method == http.MethodHead
		switch {
		case isRead:
		case !agentMayWrite(r.Method, r.URL.Path):
			WriteError(w, http.StatusForbidden, "person_required", "only the person can do this; agent tokens can read, make drafts, submit and withdraw their own posts, and report activity")
			return
		case d.Posts != nil && d.Posts.Paused(r.Context()):
			WriteError(w, http.StatusForbidden, "agents_paused", "the person paused all agents; tokens are read-only until they resume")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, actor)))
	})
}

// personOnly wraps a handler that agent tokens must never reach, even if
// the allowlist above is changed by mistake.
func personOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if posts.IsAgent(actorOf(r)) {
			WriteError(w, http.StatusForbidden, "person_required", "only the person can do this")
			return
		}
		h(w, r)
	}
}

// requirePerson lets a request without a token through only if it carries
// the session secret (docs/SPEC.md §12.1). With no session manager set the
// old trust applies (tests, and config server.require_session = false).
func (d Deps) requirePerson(next http.Handler, w http.ResponseWriter, r *http.Request) {
	if d.Session == nil {
		next.ServeHTTP(w, r)
		return
	}
	path := r.URL.Path
	switch {
	case path == "/api/v1/health" || strings.HasPrefix(path, "/static/"):
		next.ServeHTTP(w, r)
		return
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/oauth/") && strings.HasSuffix(path, "/callback"):
		// The platform sends the browser back here, sometimes on the host name
		// "localhost" where the dashboard cookie (set for 127.0.0.1) is not
		// sent. The one-time, unguessable state parameter protects it instead.
		next.ServeHTTP(w, r)
		return
	case path == "/session/enter" && r.Method == http.MethodGet:
		if !d.Session.Redeem(r.URL.Query().Get("code")) {
			d.signInNeeded(w, r)
			return
		}
		setSessionCookie(w, d.Session)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	viaCookie := false
	ok := d.Session.Valid(r.Header.Get(session.Header))
	if !ok {
		if c, err := r.Cookie(session.CookieName); err == nil {
			if valid, left := d.Session.CheckToken(c.Value); valid {
				ok, viaCookie = true, true
				if session.ShouldRenew(left) { // rotate while the dashboard is in use
					setSessionCookie(w, d.Session)
				}
			}
		}
	}
	if !ok {
		d.signInNeeded(w, r)
		return
	}
	// A cookie rides along on requests another site makes; those must not change anything.
	if viaCookie && r.Method != http.MethodGet && r.Method != http.MethodHead {
		if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
			WriteError(w, http.StatusForbidden, "forbidden_origin", "cross-site requests are refused")
			return
		}
	}
	next.ServeHTTP(w, r)
}

// setSessionCookie gives the browser a fresh short-lived token. The cookie
// never holds the secret itself.
func setSessionCookie(w http.ResponseWriter, m *session.Manager) {
	http.SetCookie(w, &http.Cookie{Name: session.CookieName, Value: m.NewToken(), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: int(session.TokenTTL / time.Second)})
}

func (d Deps) signInNeeded(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		WriteError(w, http.StatusUnauthorized, "session_required", "antro only answers the person or an agent with a token; agents: send 'Authorization: Bearer <token>'")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusUnauthorized)
	fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><title>antro</title>
<body style="font:16px system-ui;max-width:34rem;margin:15vh auto;padding:0 1rem;color:#222">
<h1>Open antro from its shortcut</h1>
<p>This browser isn't signed in to antro yet. Double-click the <b>antro</b> shortcut on your desktop (or run <code>antro open</code>). It opens the dashboard here, signed in.</p>
<p style="color:#666;font-size:14px">antro does this so other programs on the PC can't act as you. If the link expired, open it again from the shortcut.</p>`)
}

// mountSession adds the call the launcher uses to open the dashboard signed in.
func (d Deps) mountSession(mux *http.ServeMux) {
	if d.Session == nil {
		return
	}
	mux.HandleFunc("POST /api/v1/session/code", personOnly(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]string{"path": "/session/enter?code=" + d.Session.NewCode()})
	}))
}

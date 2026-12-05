package httpapi

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/posts"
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
			next.ServeHTTP(w, r)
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

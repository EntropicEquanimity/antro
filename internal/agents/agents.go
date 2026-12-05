// Package agents manages the AI agents that use antro: their names, tokens
// and live status (docs/SPEC.md §11.2). A token is shown once and stored only
// as a SHA-256 hash.
package agents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// TokenPrefix starts every agent token, so a leaked one is easy to spot.
const TokenPrefix = "antro_"

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

// ErrBadToken means the token is unknown, revoked or malformed.
var ErrBadToken = errors.New("invalid or revoked agent token")

// Error is a refusal the person can act on.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

// Service creates agents and checks their tokens.
type Service struct {
	Store store.Store
	Clock clock.Clock
	Bus   events.Bus

	mu      sync.Mutex
	touched map[string]time.Time // last token touch per token id, to limit writes
}

func hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(b[:])
}

// Info is an agent with its token state, as shown to the person.
type Info struct {
	store.Agent
	ActiveTokens int
	TokenUsedAt  *time.Time
}

// List returns every agent.
func (s *Service) List(ctx context.Context) ([]Info, error) {
	list, err := s.Store.Agents().List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Info, 0, len(list))
	for _, a := range list {
		in := Info{Agent: a}
		toks, err := s.Store.Agents().Tokens(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		for _, t := range toks {
			if t.RevokedAt == nil {
				in.ActiveTokens++
				if t.LastUsedAt != nil && (in.TokenUsedAt == nil || t.LastUsedAt.After(*in.TokenUsedAt)) {
					in.TokenUsedAt = t.LastUsedAt
				}
			}
		}
		out = append(out, in)
	}
	return out, nil
}

// Create adds an agent with its first token. The token is returned once.
func (s *Service) Create(ctx context.Context, name, role string, capabilities []string, actor string) (store.Agent, string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !nameRE.MatchString(name) {
		return store.Agent{}, "", &Error{"bad_name", "An agent's name is 2 to 32 letters, digits, - or _ (for example publisher)."}
	}
	if _, err := s.Store.Agents().Get(ctx, name); err == nil {
		return store.Agent{}, "", &Error{"name_taken", fmt.Sprintf("There is already an agent called %q.", name)}
	}
	a := store.Agent{ID: name, Role: strings.TrimSpace(role), Capabilities: capabilities, Status: "idle", CreatedAt: s.Clock.Now()}
	if err := s.Store.Agents().Create(ctx, a); err != nil {
		return a, "", err
	}
	tok, err := s.addToken(ctx, name)
	if err != nil {
		return a, "", err
	}
	s.log(ctx, actor, "agent_created", name, "created agent "+name)
	return a, tok, nil
}

func (s *Service) addToken(ctx context.Context, agentID string) (string, error) {
	tok := newToken()
	err := s.Store.Agents().AddToken(ctx, store.AgentToken{ID: id.New(), AgentID: agentID, Hash: hash(tok), CreatedAt: s.Clock.Now()})
	return tok, err
}

// Rotate revokes an agent's tokens and issues a new one.
func (s *Service) Rotate(ctx context.Context, agentID, actor string) (string, error) {
	if _, err := s.Store.Agents().Get(ctx, agentID); err != nil {
		return "", err
	}
	if err := s.Store.Agents().RevokeTokens(ctx, agentID, s.Clock.Now()); err != nil {
		return "", err
	}
	tok, err := s.addToken(ctx, agentID)
	if err == nil {
		s.log(ctx, actor, "agent_token_rotated", agentID, "issued a new token for "+agentID+"; the old one stopped working")
	}
	return tok, err
}

// Revoke stops an agent's tokens without deleting the agent or its history.
func (s *Service) Revoke(ctx context.Context, agentID, actor string) error {
	if _, err := s.Store.Agents().Get(ctx, agentID); err != nil {
		return err
	}
	if err := s.Store.Agents().RevokeTokens(ctx, agentID, s.Clock.Now()); err != nil {
		return err
	}
	s.log(ctx, actor, "agent_token_revoked", agentID, "revoked the token of "+agentID)
	return nil
}

// Delete removes an agent and its tokens. Its past posts and log stay.
func (s *Service) Delete(ctx context.Context, agentID, actor string) error {
	if _, err := s.Store.Agents().Get(ctx, agentID); err != nil {
		return err
	}
	if err := s.Store.Agents().Delete(ctx, agentID); err != nil {
		return err
	}
	s.log(ctx, actor, "agent_deleted", agentID, "deleted agent "+agentID)
	return nil
}

// Authenticate maps a bearer token to its agent.
func (s *Service) Authenticate(ctx context.Context, token string) (store.Agent, error) {
	if !strings.HasPrefix(token, TokenPrefix) {
		return store.Agent{}, ErrBadToken
	}
	t, err := s.Store.Agents().TokenByHash(ctx, hash(token))
	if err != nil || t.RevokedAt != nil {
		return store.Agent{}, ErrBadToken
	}
	a, err := s.Store.Agents().Get(ctx, t.AgentID)
	if err != nil {
		return store.Agent{}, ErrBadToken
	}
	now := s.Clock.Now()
	s.mu.Lock()
	if s.touched == nil {
		s.touched = map[string]time.Time{}
	}
	stale := now.Sub(s.touched[t.ID]) > 30*time.Second
	if stale {
		s.touched[t.ID] = now
	}
	s.mu.Unlock()
	if stale {
		_ = s.Store.Agents().TouchToken(ctx, t.ID, now)
		a.LastSeenAt = &now
		_ = s.Store.Agents().Update(ctx, a)
	}
	return a, nil
}

// Report is an agent saying what it is doing ("cutting video for brief X").
// An empty task means it went idle.
func (s *Service) Report(ctx context.Context, agentID, task, message string) error {
	a, err := s.Store.Agents().Get(ctx, agentID)
	if err != nil {
		return err
	}
	now := s.Clock.Now()
	a.CurrentTask, a.LastSeenAt = strings.TrimSpace(task), &now
	a.Status = "idle"
	if a.CurrentTask != "" {
		a.Status = "working"
	}
	if err := s.Store.Agents().Update(ctx, a); err != nil {
		return err
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = a.CurrentTask
	}
	if msg == "" {
		msg = "idle"
	}
	_ = s.Store.Activity().Add(ctx, store.Activity{At: now, Actor: "agent:" + agentID, Verb: "agent_note", ObjectType: "agent", ObjectID: agentID, Message: msg})
	if s.Bus != nil {
		s.Bus.Publish(events.Event{Type: "agent.activity", At: now, Actor: "agent:" + agentID, Data: msg})
	}
	return nil
}

func (s *Service) log(ctx context.Context, actor, verb, agent, msg string) {
	_ = s.Store.Activity().Add(ctx, store.Activity{At: s.Clock.Now(), Actor: actor, Verb: verb, ObjectType: "agent", ObjectID: agent, Message: msg})
}

package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/store"
)

func (d *DB) Agents() store.AgentRepo         { return agents{d.db} }
func (d *DB) Rules() store.RuleRepo           { return rules{d.db} }
func (d *DB) Guardrails() store.GuardrailRepo { return guardrails{d.db} }
func (d *DB) Briefs() store.BriefRepo         { return briefs{d.db} }

// ---- agents

type agents struct{ db *sql.DB }

const agentCols = `id, role, capabilities, status, current_task, last_seen_at, created_at`

func scanAgent(s interface{ Scan(...any) error }) (store.Agent, error) {
	var a store.Agent
	var caps, ca string
	var seen sql.NullString
	err := s.Scan(&a.ID, &a.Role, &caps, &a.Status, &a.CurrentTask, &seen, &ca)
	for _, c := range strings.Split(caps, ",") {
		if c = strings.TrimSpace(c); c != "" {
			a.Capabilities = append(a.Capabilities, c)
		}
	}
	a.LastSeenAt, a.CreatedAt = parseTSP(seen), parseTS(ca)
	return a, err
}

func (r agents) List(ctx context.Context) ([]store.Agent, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+agentCols+` FROM agent ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r agents) Get(ctx context.Context, id string) (store.Agent, error) {
	a, err := scanAgent(r.db.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agent WHERE id = ?`, id))
	return a, notFound(err)
}

func (r agents) Create(ctx context.Context, a store.Agent) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO agent(`+agentCols+`) VALUES(?,?,?,?,?,?,?)`,
		a.ID, a.Role, strings.Join(a.Capabilities, ","), a.Status, a.CurrentTask, tsp(a.LastSeenAt), ts(a.CreatedAt))
	return err
}

func (r agents) Update(ctx context.Context, a store.Agent) error {
	res, err := r.db.ExecContext(ctx, `UPDATE agent SET role=?, capabilities=?, status=?, current_task=?, last_seen_at=? WHERE id=?`,
		a.Role, strings.Join(a.Capabilities, ","), a.Status, a.CurrentTask, tsp(a.LastSeenAt), a.ID)
	return affected(res, err)
}

func (r agents) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM agent WHERE id = ?`, id)
	return err
}

const tokenCols = `id, agent_id, token_hash, created_at, last_used_at, revoked_at`

func scanToken(s interface{ Scan(...any) error }) (store.AgentToken, error) {
	var t store.AgentToken
	var ca string
	var used, rev sql.NullString
	err := s.Scan(&t.ID, &t.AgentID, &t.Hash, &ca, &used, &rev)
	t.CreatedAt, t.LastUsedAt, t.RevokedAt = parseTS(ca), parseTSP(used), parseTSP(rev)
	return t, err
}

func (r agents) AddToken(ctx context.Context, t store.AgentToken) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO agent_token(`+tokenCols+`) VALUES(?,?,?,?,?,?)`,
		t.ID, t.AgentID, t.Hash, ts(t.CreatedAt), tsp(t.LastUsedAt), tsp(t.RevokedAt))
	return err
}

func (r agents) TokenByHash(ctx context.Context, hash string) (store.AgentToken, error) {
	t, err := scanToken(r.db.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM agent_token WHERE token_hash = ?`, hash))
	return t, notFound(err)
}

func (r agents) Tokens(ctx context.Context, agentID string) ([]store.AgentToken, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+tokenCols+` FROM agent_token WHERE agent_id = ? ORDER BY created_at`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.AgentToken
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r agents) TouchToken(ctx context.Context, id string, at time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE agent_token SET last_used_at = ? WHERE id = ?`, ts(at), id)
	return err
}

func (r agents) RevokeTokens(ctx context.Context, agentID string, at time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE agent_token SET revoked_at = ? WHERE agent_id = ? AND revoked_at IS NULL`, ts(at), agentID)
	return err
}

// ---- rules

type rules struct{ db *sql.DB }

func (r rules) List(ctx context.Context) ([]store.Rule, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT scope, mode, veto_hours, daily_cap, updated_at FROM autonomy_rule ORDER BY scope`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Rule
	for rows.Next() {
		var x store.Rule
		var up string
		if err := rows.Scan(&x.Scope, &x.Mode, &x.VetoHours, &x.DailyCap, &up); err != nil {
			return nil, err
		}
		x.UpdatedAt = parseTS(up)
		out = append(out, x)
	}
	return out, rows.Err()
}

func (r rules) Put(ctx context.Context, x store.Rule) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO autonomy_rule(scope, mode, veto_hours, daily_cap, updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(scope) DO UPDATE SET mode=excluded.mode, veto_hours=excluded.veto_hours, daily_cap=excluded.daily_cap, updated_at=excluded.updated_at`,
		x.Scope, x.Mode, x.VetoHours, x.DailyCap, ts(x.UpdatedAt))
	return err
}

func (r rules) Delete(ctx context.Context, scope string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM autonomy_rule WHERE scope = ?`, scope)
	return err
}

// ---- guardrails

type guardrails struct{ db *sql.DB }

func (r guardrails) All(ctx context.Context) (map[string]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT key, value FROM guardrail`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (r guardrails) Set(ctx context.Context, key, value string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO guardrail(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// ---- briefs

type briefs struct{ db *sql.DB }

const briefCols = `id, brand_id, kind, title, notes, due_at, state, claimed_by, item_id, created_at, updated_at`

func scanBrief(s interface{ Scan(...any) error }) (store.Brief, error) {
	var b store.Brief
	var brand, item, due sql.NullString
	var ca, ua string
	err := s.Scan(&b.ID, &brand, &b.Kind, &b.Title, &b.Notes, &due, &b.State, &b.ClaimedBy, &item, &ca, &ua)
	b.BrandID, b.ItemID, b.DueAt = brand.String, item.String, parseTSP(due)
	b.CreatedAt, b.UpdatedAt = parseTS(ca), parseTS(ua)
	return b, err
}

func (r briefs) List(ctx context.Context, states []string) ([]store.Brief, error) {
	q := `SELECT ` + briefCols + ` FROM brief`
	var args []any
	if len(states) > 0 {
		q += ` WHERE state IN (?` + strings.Repeat(",?", len(states)-1) + `)`
		for _, s := range states {
			args = append(args, s)
		}
	}
	q += ` ORDER BY COALESCE(due_at, '9999'), created_at`
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Brief
	for rows.Next() {
		b, err := scanBrief(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r briefs) Get(ctx context.Context, id string) (store.Brief, error) {
	b, err := scanBrief(r.db.QueryRowContext(ctx, `SELECT `+briefCols+` FROM brief WHERE id = ?`, id))
	return b, notFound(err)
}

func (r briefs) Create(ctx context.Context, b store.Brief) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO brief(`+briefCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, nullStr(b.BrandID), b.Kind, b.Title, b.Notes, tsp(b.DueAt), b.State, b.ClaimedBy, nullStr(b.ItemID), ts(b.CreatedAt), ts(b.UpdatedAt))
	return err
}

func (r briefs) Update(ctx context.Context, b store.Brief) error {
	res, err := r.db.ExecContext(ctx, `UPDATE brief SET brand_id=?, kind=?, title=?, notes=?, due_at=?, state=?, claimed_by=?, item_id=?, updated_at=? WHERE id=?`,
		nullStr(b.BrandID), b.Kind, b.Title, b.Notes, tsp(b.DueAt), b.State, b.ClaimedBy, nullStr(b.ItemID), ts(b.UpdatedAt), b.ID)
	return affected(res, err)
}

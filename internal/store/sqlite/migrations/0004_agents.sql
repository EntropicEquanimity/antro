-- 0004 (M6): release rules, guardrails and briefs. The agent and
-- agent_token tables come from 0001.

-- One rule per brand ("brand:<id>") and optionally per account
-- ("account:<id>"); an account rule wins over its brand's.
CREATE TABLE autonomy_rule (
  scope      TEXT PRIMARY KEY,
  mode       TEXT NOT NULL CHECK (mode IN ('ask','auto','off')),
  veto_hours REAL NOT NULL DEFAULT 12,
  daily_cap  INTEGER NOT NULL DEFAULT 3,
  updated_at TEXT NOT NULL
);
-- Starting rules (SPEC Q9): brand A asks, brand B auto-approves after 12 h.
INSERT INTO autonomy_rule(scope, mode, veto_hours, daily_cap, updated_at) VALUES
  ('brand:brand-a', 'ask', 12, 3, strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  ('brand:brand-b', 'auto', 12, 3, strftime('%Y-%m-%dT%H:%M:%SZ','now'));

CREATE TABLE guardrail (
  key   TEXT PRIMARY KEY,   -- all_agents_paused, paused_at, min_veto_hours, quiet_hours
  value TEXT NOT NULL
);

CREATE TABLE brief (
  id         TEXT PRIMARY KEY,
  brand_id   TEXT REFERENCES brand(id) ON DELETE SET NULL,
  kind       TEXT NOT NULL DEFAULT '',            -- long | short | carousel | '' (any)
  title      TEXT NOT NULL,
  notes      TEXT NOT NULL DEFAULT '',
  due_at     TEXT,
  state      TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open','claimed','drafted','done','dropped')),
  claimed_by TEXT NOT NULL DEFAULT '',
  item_id    TEXT REFERENCES content_item(id) ON DELETE SET NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX brief_state ON brief(state, due_at);

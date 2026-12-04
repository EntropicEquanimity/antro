-- 0001: core tables for brands, accounts, credentials, agents and the activity log.
-- Later milestones add content, posts, rules and briefs in new numbered files.

CREATE TABLE setting (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE brand (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  color      TEXT NOT NULL DEFAULT '#7c5cff',
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE TABLE account (
  id                  TEXT PRIMARY KEY,
  brand_id            TEXT NOT NULL REFERENCES brand(id),
  platform            TEXT NOT NULL,            -- registry id: youtube, instagram, ...
  handle              TEXT NOT NULL DEFAULT '',
  display_name        TEXT NOT NULL DEFAULT '',
  avatar_url          TEXT NOT NULL DEFAULT '',
  platform_account_id TEXT NOT NULL DEFAULT '',
  mode                TEXT NOT NULL CHECK (mode IN ('auto','manual')),
  status              TEXT NOT NULL DEFAULT 'not_connected'
                      CHECK (status IN ('connected','needs_reauth','not_connected','disabled')),
  connected_at        TEXT,
  last_sync_at        TEXT
);
CREATE INDEX account_brand ON account(brand_id);

CREATE TABLE credential (
  account_id TEXT NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL,                     -- oauth_refresh, page_token, user_token
  ciphertext BLOB NOT NULL,                     -- sealed by the vault, never plaintext
  expires_at TEXT,
  scopes     TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  PRIMARY KEY (account_id, kind)
);

CREATE TABLE agent (
  id            TEXT PRIMARY KEY,               -- name, e.g. publisher
  role          TEXT NOT NULL DEFAULT '',       -- free text label; permissions are capabilities
  capabilities  TEXT NOT NULL DEFAULT 'read,draft,submit,withdraw,claim_brief,log_activity',
  status        TEXT NOT NULL DEFAULT 'idle',
  current_task  TEXT NOT NULL DEFAULT '',
  last_seen_at  TEXT,
  created_at    TEXT NOT NULL
);

CREATE TABLE agent_token (
  id           TEXT PRIMARY KEY,
  agent_id     TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  token_hash   TEXT NOT NULL UNIQUE,            -- SHA-256 of the token
  created_at   TEXT NOT NULL,
  last_used_at TEXT,
  revoked_at   TEXT
);

CREATE TABLE activity (
  id          TEXT PRIMARY KEY,
  at          TEXT NOT NULL,
  actor       TEXT NOT NULL,                    -- person | agent:<name> | rule | system
  verb        TEXT NOT NULL,
  object_type TEXT NOT NULL DEFAULT '',
  object_id   TEXT NOT NULL DEFAULT '',
  message     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX activity_at ON activity(at DESC);

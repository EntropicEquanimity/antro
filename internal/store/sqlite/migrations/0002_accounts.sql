-- 0002 (M1): starting brands, platform app secrets, API quota usage, resumable
-- upload sessions and stat snapshots.

INSERT INTO brand(id, name, color, sort_order, created_at) VALUES
  ('brand-a', 'Brand A', '#3ea6ff', 0, strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  ('brand-b', 'Brand B', '#f2b33d', 1, strftime('%Y-%m-%dT%H:%M:%SZ','now'));

-- App-level secrets such as the Google OAuth client. Sealed by the vault.
CREATE TABLE app_secret (
  name       TEXT PRIMARY KEY,               -- e.g. google-oauth-client
  ciphertext BLOB NOT NULL,
  updated_at TEXT NOT NULL
);

-- Units spent per platform quota bucket per platform day.
CREATE TABLE api_usage (
  platform   TEXT NOT NULL,
  bucket     TEXT NOT NULL,                  -- youtube: default, videos.insert, search.list
  day        TEXT NOT NULL,                  -- YYYY-MM-DD in the platform's reset time zone
  units_used INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (platform, bucket, day)
);

-- Where an interrupted upload can pick up. key = post id (M2) or job id.
CREATE TABLE upload_session (
  key        TEXT PRIMARY KEY,
  platform   TEXT NOT NULL,
  state      TEXT NOT NULL,                  -- platform-specific JSON (session URL, bytes sent)
  updated_at TEXT NOT NULL
);

CREATE TABLE stat_snapshot (
  id          TEXT PRIMARY KEY,
  account_id  TEXT NOT NULL REFERENCES account(id) ON DELETE CASCADE,
  remote_id   TEXT NOT NULL DEFAULT '',      -- platform post id; '' = account-level
  at          TEXT NOT NULL,
  metric      TEXT NOT NULL,                 -- followers, views, likes, comments, videos
  value       REAL NOT NULL
);
CREATE INDEX stat_lookup ON stat_snapshot(account_id, remote_id, metric, at);
CREATE UNIQUE INDEX account_platform_id ON account(platform, platform_account_id) WHERE platform_account_id <> '';

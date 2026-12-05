-- 0003 (M2): content items, their media, posts (one per target account) and
-- each post's timeline. Agent columns (submitted_by, auto_approve_at, ...) are
-- created now so M6 needs no table rebuild.

CREATE TABLE content_item (
  id          TEXT PRIMARY KEY,
  kind        TEXT NOT NULL CHECK (kind IN ('long','short','carousel')),
  title       TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  tags        TEXT NOT NULL DEFAULT '[]',         -- JSON array
  brand_id    TEXT REFERENCES brand(id) ON DELETE SET NULL,
  notes       TEXT NOT NULL DEFAULT '',
  created_by  TEXT NOT NULL DEFAULT 'person',     -- person | agent:<name>
  source_ref  TEXT NOT NULL DEFAULT '',           -- where an agent made it, e.g. studio:<project id>
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);
CREATE INDEX content_created ON content_item(created_at DESC);

CREATE TABLE media (
  id          TEXT PRIMARY KEY,
  item_id     TEXT NOT NULL REFERENCES content_item(id) ON DELETE CASCADE,
  position    INTEGER NOT NULL DEFAULT 0,
  path        TEXT NOT NULL,                      -- copy inside the media library
  filename    TEXT NOT NULL,                      -- original file name
  bytes       INTEGER NOT NULL DEFAULT 0,
  sha256      TEXT NOT NULL DEFAULT '',
  mime        TEXT NOT NULL DEFAULT '',
  width       INTEGER NOT NULL DEFAULT 0,
  height      INTEGER NOT NULL DEFAULT 0,
  duration_ms INTEGER NOT NULL DEFAULT 0,
  role        TEXT NOT NULL CHECK (role IN ('main','thumbnail','carousel_slide')),
  created_at  TEXT NOT NULL
);
CREATE INDEX media_item ON media(item_id, role, position);

CREATE TABLE post (
  id               TEXT PRIMARY KEY,
  item_id          TEXT NOT NULL REFERENCES content_item(id) ON DELETE CASCADE,
  account_id       TEXT NOT NULL REFERENCES account(id),
  state            TEXT NOT NULL DEFAULT 'draft',
  schedule_mode    TEXT NOT NULL DEFAULT 'now',   -- now | platform | app | manual
  release_at       TEXT,
  title            TEXT NOT NULL DEFAULT '',      -- '' = the item's title
  caption          TEXT NOT NULL DEFAULT '',      -- '' = the item's description
  settings_json    TEXT NOT NULL DEFAULT '{}',    -- platform target fields
  platform_post_id TEXT NOT NULL DEFAULT '',
  permalink        TEXT NOT NULL DEFAULT '',
  remote_state     TEXT NOT NULL DEFAULT '',      -- what the platform said, e.g. "private, goes public at release time"
  error            TEXT NOT NULL DEFAULT '',
  attempts         INTEGER NOT NULL DEFAULT 0,
  next_attempt_at  TEXT,                          -- automatic retry not before this
  confirmed_at     TEXT,
  confirmed_by     TEXT NOT NULL DEFAULT '',      -- person | rule
  published_at     TEXT,
  created_by       TEXT NOT NULL DEFAULT 'person',
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL,
  submitted_by     TEXT NOT NULL DEFAULT '',
  submitted_at     TEXT,
  auto_approve_at  TEXT,
  veto_note        TEXT NOT NULL DEFAULT '',
  rationale        TEXT NOT NULL DEFAULT '',
  UNIQUE (item_id, account_id)
);
CREATE INDEX post_state ON post(state, release_at);
CREATE INDEX post_account ON post(account_id, release_at);

CREATE TABLE post_event (
  id         TEXT PRIMARY KEY,
  post_id    TEXT NOT NULL REFERENCES post(id) ON DELETE CASCADE,
  at         TEXT NOT NULL,
  from_state TEXT NOT NULL DEFAULT '',
  to_state   TEXT NOT NULL DEFAULT '',
  actor      TEXT NOT NULL,
  message    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX post_event_post ON post_event(post_id, at);

-- 0006 (M7): the notification bell. Every notice is kept until the person
-- dismisses it; read_at only clears the unread count.
CREATE TABLE notice (
  id           TEXT PRIMARY KEY,
  at           TEXT NOT NULL,
  kind         TEXT NOT NULL,
  title        TEXT NOT NULL,
  body         TEXT NOT NULL DEFAULT '',
  path         TEXT NOT NULL DEFAULT '',
  read_at      TEXT,
  dismissed_at TEXT
);
CREATE INDEX notice_open ON notice (dismissed_at, at);

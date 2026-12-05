-- 0005 (M4): manual platforms. A post waiting for the person (awaiting_manual)
-- remembers when they were reminded, so a restart never reminds twice.
ALTER TABLE post ADD COLUMN reminded_at TEXT;

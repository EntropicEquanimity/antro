package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/EntropicEquanimity/antro/internal/store"
)

func (d *DB) Notices() store.NoticeRepo { return notices{d.db} }

type notices struct{ db *sql.DB }

func (r notices) Add(ctx context.Context, n store.Notice) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO notice (id, at, kind, title, body, path) VALUES (?,?,?,?,?,?)`,
		n.ID, ts(n.At), n.Kind, n.Title, n.Body, n.Path)
	return err
}

// List returns the notices not dismissed, newest first.
func (r notices) List(ctx context.Context, limit int) ([]store.Notice, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id, at, kind, title, body, path, read_at FROM notice WHERE dismissed_at IS NULL ORDER BY at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Notice
	for rows.Next() {
		var n store.Notice
		var at string
		var read sql.NullString
		if err := rows.Scan(&n.ID, &at, &n.Kind, &n.Title, &n.Body, &n.Path, &read); err != nil {
			return nil, err
		}
		n.At, n.ReadAt = parseTS(at), parseTSP(read)
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r notices) Unread(ctx context.Context) (n int, err error) {
	err = r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notice WHERE dismissed_at IS NULL AND read_at IS NULL`).Scan(&n)
	return
}

// MarkRead marks one notice (id) or, with id "", every open notice read.
func (r notices) MarkRead(ctx context.Context, id string, at time.Time) error {
	q, args := `UPDATE notice SET read_at = ? WHERE read_at IS NULL`, []any{ts(at)}
	if id != "" {
		q, args = q+` AND id = ?`, append(args, id)
	}
	_, err := r.db.ExecContext(ctx, q, args...)
	return err
}

// Dismiss removes one notice (id) or, with id "", every notice from the bell.
func (r notices) Dismiss(ctx context.Context, id string, at time.Time) error {
	q, args := `UPDATE notice SET dismissed_at = ?, read_at = COALESCE(read_at, ?) WHERE dismissed_at IS NULL`, []any{ts(at), ts(at)}
	if id != "" {
		q, args = q+` AND id = ?`, append(args, id)
	}
	_, err := r.db.ExecContext(ctx, q, args...)
	return err
}

// Prune deletes notices older than before.
func (r notices) Prune(ctx context.Context, before time.Time) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM notice WHERE at < ?`, ts(before))
	return err
}

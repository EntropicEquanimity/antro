package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/store"
)

func (d *DB) Content() store.ContentRepo      { return content{d.db} }
func (d *DB) Media() store.MediaRepo          { return media{d.db} }
func (d *DB) Posts() store.PostRepo           { return posts{d.db} }
func (d *DB) PostEvents() store.PostEventRepo { return postEvents{d.db} }

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---- content items

type content struct{ db *sql.DB }

const contentCols = `id, kind, title, description, tags, brand_id, notes, created_by, source_ref, created_at, updated_at`

func scanContent(s interface{ Scan(...any) error }) (store.ContentItem, error) {
	var c store.ContentItem
	var tags, ca, ua string
	var brand sql.NullString
	err := s.Scan(&c.ID, &c.Kind, &c.Title, &c.Description, &tags, &brand, &c.Notes, &c.CreatedBy, &c.SourceRef, &ca, &ua)
	_ = json.Unmarshal([]byte(tags), &c.Tags)
	c.BrandID, c.CreatedAt, c.UpdatedAt = brand.String, parseTS(ca), parseTS(ua)
	return c, err
}

func tagsJSON(t []string) string {
	if t == nil {
		t = []string{}
	}
	b, _ := json.Marshal(t)
	return string(b)
}

func (r content) List(ctx context.Context, f store.ContentFilter) ([]store.ContentItem, error) {
	q := `SELECT ` + contentCols + ` FROM content_item WHERE 1=1`
	var args []any
	if f.Kind != "" {
		q += ` AND kind = ?`
		args = append(args, f.Kind)
	}
	if f.BrandID != "" {
		q += ` AND brand_id = ?`
		args = append(args, f.BrandID)
	}
	if f.SourceRef != "" {
		q += ` AND source_ref = ?`
		args = append(args, f.SourceRef)
	}
	if f.Query != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query) + "%"
		q += ` AND (title LIKE ? ESCAPE '\' OR description LIKE ? ESCAPE '\')`
		args = append(args, like, like)
	}
	q += ` ORDER BY created_at DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.ContentItem
	for rows.Next() {
		c, err := scanContent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r content) Get(ctx context.Context, id string) (store.ContentItem, error) {
	c, err := scanContent(r.db.QueryRowContext(ctx, `SELECT `+contentCols+` FROM content_item WHERE id = ?`, id))
	return c, notFound(err)
}

func (r content) Create(ctx context.Context, c store.ContentItem) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO content_item(`+contentCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		c.ID, c.Kind, c.Title, c.Description, tagsJSON(c.Tags), nullStr(c.BrandID), c.Notes, c.CreatedBy, c.SourceRef, ts(c.CreatedAt), ts(c.UpdatedAt))
	return err
}

func (r content) Update(ctx context.Context, c store.ContentItem) error {
	res, err := r.db.ExecContext(ctx, `UPDATE content_item SET kind=?, title=?, description=?, tags=?, brand_id=?, notes=?, updated_at=? WHERE id=?`,
		c.Kind, c.Title, c.Description, tagsJSON(c.Tags), nullStr(c.BrandID), c.Notes, ts(c.UpdatedAt), c.ID)
	return affected(res, err)
}

func (r content) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM content_item WHERE id = ?`, id)
	return err
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// ---- media

type media struct{ db *sql.DB }

const mediaCols = `id, item_id, position, path, filename, bytes, sha256, mime, width, height, duration_ms, role, created_at`

func scanMedia(s interface{ Scan(...any) error }) (store.Media, error) {
	var m store.Media
	var ca string
	err := s.Scan(&m.ID, &m.ItemID, &m.Position, &m.Path, &m.Filename, &m.Bytes, &m.SHA256, &m.Mime, &m.Width, &m.Height, &m.DurationMS, &m.Role, &ca)
	m.CreatedAt = parseTS(ca)
	return m, err
}

func (r media) ListByItem(ctx context.Context, itemID string) ([]store.Media, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+mediaCols+` FROM media WHERE item_id = ? ORDER BY role, position, created_at`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Media
	for rows.Next() {
		m, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r media) Get(ctx context.Context, id string) (store.Media, error) {
	m, err := scanMedia(r.db.QueryRowContext(ctx, `SELECT `+mediaCols+` FROM media WHERE id = ?`, id))
	return m, notFound(err)
}

func (r media) Add(ctx context.Context, m store.Media) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO media(`+mediaCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.ItemID, m.Position, m.Path, m.Filename, m.Bytes, m.SHA256, m.Mime, m.Width, m.Height, m.DurationMS, m.Role, ts(m.CreatedAt))
	return err
}

func (r media) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM media WHERE id = ?`, id)
	return err
}

// ---- posts

type posts struct{ db *sql.DB }

const postCols = `id, item_id, account_id, state, schedule_mode, release_at, title, caption, settings_json,
	platform_post_id, permalink, remote_state, error, attempts, next_attempt_at, confirmed_at, confirmed_by, published_at,
	created_by, created_at, updated_at, submitted_by, submitted_at, auto_approve_at, veto_note, rationale, reminded_at`

func scanPost(s interface{ Scan(...any) error }) (store.Post, error) {
	var p store.Post
	var rel, next, conf, pub, sub, auto, rem sql.NullString
	var settings, ca, ua string
	err := s.Scan(&p.ID, &p.ItemID, &p.AccountID, &p.State, &p.ScheduleMode, &rel, &p.Title, &p.Caption, &settings,
		&p.PlatformPostID, &p.Permalink, &p.RemoteState, &p.Error, &p.Attempts, &next, &conf, &p.ConfirmedBy, &pub,
		&p.CreatedBy, &ca, &ua, &p.SubmittedBy, &sub, &auto, &p.VetoNote, &p.Rationale, &rem)
	p.ReleaseAt, p.NextAttemptAt, p.ConfirmedAt, p.PublishedAt = parseTSP(rel), parseTSP(next), parseTSP(conf), parseTSP(pub)
	p.SubmittedAt, p.AutoApproveAt, p.RemindedAt = parseTSP(sub), parseTSP(auto), parseTSP(rem)
	p.CreatedAt, p.UpdatedAt = parseTS(ca), parseTS(ua)
	p.Settings = map[string]any{}
	_ = json.Unmarshal([]byte(settings), &p.Settings)
	return p, err
}

func settingsJSON(m map[string]any) string {
	if m == nil {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func (r posts) List(ctx context.Context, f store.PostFilter) ([]store.Post, error) {
	q := `SELECT ` + postCols + ` FROM post WHERE 1=1`
	var args []any
	if f.ItemID != "" {
		q += ` AND item_id = ?`
		args = append(args, f.ItemID)
	}
	if f.AccountID != "" {
		q += ` AND account_id = ?`
		args = append(args, f.AccountID)
	}
	if len(f.States) > 0 {
		q += ` AND state IN (?` + strings.Repeat(",?", len(f.States)-1) + `)`
		for _, s := range f.States {
			args = append(args, s)
		}
	}
	if f.From != nil {
		q += ` AND release_at >= ?`
		args = append(args, ts(*f.From))
	}
	if f.To != nil {
		q += ` AND release_at < ?`
		args = append(args, ts(*f.To))
	}
	q += ` ORDER BY COALESCE(release_at, created_at), created_at`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Post
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r posts) Get(ctx context.Context, id string) (store.Post, error) {
	p, err := scanPost(r.db.QueryRowContext(ctx, `SELECT `+postCols+` FROM post WHERE id = ?`, id))
	return p, notFound(err)
}

func (r posts) args(p store.Post) []any {
	return []any{p.ItemID, p.AccountID, p.State, p.ScheduleMode, tsp(p.ReleaseAt), p.Title, p.Caption, settingsJSON(p.Settings),
		p.PlatformPostID, p.Permalink, p.RemoteState, p.Error, p.Attempts, tsp(p.NextAttemptAt), tsp(p.ConfirmedAt), p.ConfirmedBy, tsp(p.PublishedAt),
		p.CreatedBy, ts(p.CreatedAt), ts(p.UpdatedAt), p.SubmittedBy, tsp(p.SubmittedAt), tsp(p.AutoApproveAt), p.VetoNote, p.Rationale, tsp(p.RemindedAt)}
}

func (r posts) Create(ctx context.Context, p store.Post) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO post(`+postCols+`) VALUES(?`+strings.Repeat(",?", 26)+`)`,
		append([]any{p.ID}, r.args(p)...)...)
	return err
}

func (r posts) Update(ctx context.Context, p store.Post) error {
	res, err := r.db.ExecContext(ctx, `UPDATE post SET item_id=?, account_id=?, state=?, schedule_mode=?, release_at=?, title=?, caption=?, settings_json=?,
		platform_post_id=?, permalink=?, remote_state=?, error=?, attempts=?, next_attempt_at=?, confirmed_at=?, confirmed_by=?, published_at=?,
		created_by=?, created_at=?, updated_at=?, submitted_by=?, submitted_at=?, auto_approve_at=?, veto_note=?, rationale=?, reminded_at=? WHERE id=?`,
		append(r.args(p), p.ID)...)
	return affected(res, err)
}

func (r posts) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM post WHERE id = ?`, id)
	return err
}

func (r posts) CountByAccount(ctx context.Context, accountID string) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM post WHERE account_id = ?`, accountID).Scan(&n)
	return n, err
}

// ---- post events

type postEvents struct{ db *sql.DB }

func (r postEvents) Add(ctx context.Context, e store.PostEvent) error {
	if e.ID == "" {
		e.ID = id.At(e.At)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO post_event(id, post_id, at, from_state, to_state, actor, message) VALUES(?,?,?,?,?,?,?)`,
		e.ID, e.PostID, ts(e.At), e.FromState, e.State, e.Actor, e.Message)
	return err
}

func (r postEvents) List(ctx context.Context, postID string) ([]store.PostEvent, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, post_id, at, from_state, to_state, actor, message FROM post_event WHERE post_id = ? ORDER BY at, rowid`, postID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.PostEvent
	for rows.Next() {
		var e store.PostEvent
		var at string
		if err := rows.Scan(&e.ID, &e.PostID, &at, &e.FromState, &e.State, &e.Actor, &e.Message); err != nil {
			return nil, err
		}
		e.At = parseTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/store"
)

func (d *DB) Brands() store.BrandRepo                 { return brands{d.db} }
func (d *DB) Accounts() store.AccountRepo             { return accounts{d.db} }
func (d *DB) Credentials() store.CredentialRepo       { return credentials{d.db} }
func (d *DB) AppSecrets() store.AppSecretRepo         { return appSecrets{d.db} }
func (d *DB) Usage() store.UsageRepo                  { return usage{d.db} }
func (d *DB) UploadSessions() store.UploadSessionRepo { return uploadSessions{d.db} }
func (d *DB) Stats() store.StatsRepo                  { return stats{d.db} }
func (d *DB) Activity() store.ActivityRepo            { return activity{d.db} }

// Times are stored as RFC 3339 UTC text.
// ts is fixed-width (RFC3339Nano trims zeros), so stored text sorts like time.
func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z") }

func tsp(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func parseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func parseTSP(s sql.NullString) *time.Time {
	if !s.Valid || s.String == "" {
		return nil
	}
	t := parseTS(s.String)
	return &t
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

// ---- brands

type brands struct{ db *sql.DB }

func (r brands) List(ctx context.Context) ([]store.Brand, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, color, sort_order, created_at, profile_json FROM brand ORDER BY sort_order, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Brand
	for rows.Next() {
		var b store.Brand
		var c, pj string
		if err := rows.Scan(&b.ID, &b.Name, &b.Color, &b.SortOrder, &c, &pj); err != nil {
			return nil, err
		}
		b.CreatedAt = parseTS(c)
		_ = json.Unmarshal([]byte(pj), &b.Profile)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r brands) Get(ctx context.Context, id string) (store.Brand, error) {
	var b store.Brand
	var c, pj string
	err := r.db.QueryRowContext(ctx, `SELECT id, name, color, sort_order, created_at, profile_json FROM brand WHERE id = ?`, id).
		Scan(&b.ID, &b.Name, &b.Color, &b.SortOrder, &c, &pj)
	b.CreatedAt = parseTS(c)
	_ = json.Unmarshal([]byte(pj), &b.Profile)
	return b, notFound(err)
}

func (r brands) Create(ctx context.Context, b store.Brand) error {
	pj, _ := json.Marshal(b.Profile)
	_, err := r.db.ExecContext(ctx, `INSERT INTO brand(id, name, color, sort_order, created_at, profile_json) VALUES(?,?,?,?,?,?)`,
		b.ID, b.Name, b.Color, b.SortOrder, ts(b.CreatedAt), string(pj))
	return err
}

func (r brands) Update(ctx context.Context, b store.Brand) error {
	pj, _ := json.Marshal(b.Profile)
	res, err := r.db.ExecContext(ctx, `UPDATE brand SET name=?, color=?, sort_order=?, profile_json=? WHERE id=?`, b.Name, b.Color, b.SortOrder, string(pj), b.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// ---- accounts

type accounts struct{ db *sql.DB }

const accountCols = `id, brand_id, platform, handle, display_name, avatar_url, platform_account_id, mode, status, connected_at, last_sync_at`

func scanAccount(s interface{ Scan(...any) error }) (store.Account, error) {
	var a store.Account
	var ca, ls sql.NullString
	err := s.Scan(&a.ID, &a.BrandID, &a.Platform, &a.Handle, &a.DisplayName, &a.AvatarURL, &a.PlatformAccountID, &a.Mode, &a.Status, &ca, &ls)
	a.ConnectedAt, a.LastSyncAt = parseTSP(ca), parseTSP(ls)
	return a, err
}

func (r accounts) List(ctx context.Context) ([]store.Account, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+accountCols+` FROM account ORDER BY brand_id, platform, display_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r accounts) Get(ctx context.Context, id string) (store.Account, error) {
	a, err := scanAccount(r.db.QueryRowContext(ctx, `SELECT `+accountCols+` FROM account WHERE id = ?`, id))
	return a, notFound(err)
}

func (r accounts) FindByPlatformID(ctx context.Context, platform, pid string) (store.Account, error) {
	a, err := scanAccount(r.db.QueryRowContext(ctx, `SELECT `+accountCols+` FROM account WHERE platform = ? AND platform_account_id = ?`, platform, pid))
	return a, notFound(err)
}

func (r accounts) Create(ctx context.Context, a store.Account) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO account(`+accountCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.BrandID, a.Platform, a.Handle, a.DisplayName, a.AvatarURL, a.PlatformAccountID, a.Mode, a.Status, tsp(a.ConnectedAt), tsp(a.LastSyncAt))
	return err
}

func (r accounts) Update(ctx context.Context, a store.Account) error {
	res, err := r.db.ExecContext(ctx, `UPDATE account SET brand_id=?, platform=?, handle=?, display_name=?, avatar_url=?, platform_account_id=?, mode=?, status=?, connected_at=?, last_sync_at=? WHERE id=?`,
		a.BrandID, a.Platform, a.Handle, a.DisplayName, a.AvatarURL, a.PlatformAccountID, a.Mode, a.Status, tsp(a.ConnectedAt), tsp(a.LastSyncAt), a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (r accounts) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM account WHERE id = ?`, id)
	return err
}

// ---- credentials

type credentials struct{ db *sql.DB }

func (r credentials) Get(ctx context.Context, accountID, kind string) (store.Credential, error) {
	c := store.Credential{AccountID: accountID, Kind: kind}
	var exp sql.NullString
	var up string
	err := r.db.QueryRowContext(ctx, `SELECT ciphertext, expires_at, scopes, updated_at FROM credential WHERE account_id = ? AND kind = ?`, accountID, kind).
		Scan(&c.Ciphertext, &exp, &c.Scopes, &up)
	c.ExpiresAt, c.UpdatedAt = parseTSP(exp), parseTS(up)
	return c, notFound(err)
}

func (r credentials) Put(ctx context.Context, c store.Credential) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO credential(account_id, kind, ciphertext, expires_at, scopes, updated_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(account_id, kind) DO UPDATE SET ciphertext=excluded.ciphertext, expires_at=excluded.expires_at, scopes=excluded.scopes, updated_at=excluded.updated_at`,
		c.AccountID, c.Kind, c.Ciphertext, tsp(c.ExpiresAt), c.Scopes, ts(c.UpdatedAt))
	return err
}

func (r credentials) DeleteAll(ctx context.Context, accountID string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM credential WHERE account_id = ?`, accountID)
	return err
}

// ---- app secrets

type appSecrets struct{ db *sql.DB }

func (r appSecrets) Get(ctx context.Context, name string) ([]byte, error) {
	var b []byte
	err := r.db.QueryRowContext(ctx, `SELECT ciphertext FROM app_secret WHERE name = ?`, name).Scan(&b)
	return b, notFound(err)
}

func (r appSecrets) Put(ctx context.Context, name string, ct []byte) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO app_secret(name, ciphertext, updated_at) VALUES(?,?,?)
		ON CONFLICT(name) DO UPDATE SET ciphertext=excluded.ciphertext, updated_at=excluded.updated_at`, name, ct, ts(time.Now()))
	return err
}

func (r appSecrets) Delete(ctx context.Context, name string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM app_secret WHERE name = ?`, name)
	return err
}

// ---- usage

type usage struct{ db *sql.DB }

func (r usage) Get(ctx context.Context, platform, bucket, day string) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT units_used FROM api_usage WHERE platform=? AND bucket=? AND day=?`, platform, bucket, day).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

func (r usage) Add(ctx context.Context, platform, bucket, day string, units int) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO api_usage(platform, bucket, day, units_used) VALUES(?,?,?,?)
		ON CONFLICT(platform, bucket, day) DO UPDATE SET units_used = units_used + excluded.units_used`, platform, bucket, day, units)
	return err
}

// ---- upload sessions

type uploadSessions struct{ db *sql.DB }

func (r uploadSessions) Get(ctx context.Context, key string) (string, error) {
	var s string
	err := r.db.QueryRowContext(ctx, `SELECT state FROM upload_session WHERE key = ?`, key).Scan(&s)
	return s, notFound(err)
}

func (r uploadSessions) Put(ctx context.Context, key, platform, state string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO upload_session(key, platform, state, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET state=excluded.state, updated_at=excluded.updated_at`, key, platform, state, ts(time.Now()))
	return err
}

func (r uploadSessions) Delete(ctx context.Context, key string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM upload_session WHERE key = ?`, key)
	return err
}

// ---- stats

type stats struct{ db *sql.DB }

func (r stats) Add(ctx context.Context, pts []store.StatPoint) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for _, p := range pts {
		if _, err := tx.ExecContext(ctx, `INSERT INTO stat_snapshot(id, account_id, remote_id, at, metric, value) VALUES(?,?,?,?,?,?)`,
			id.At(p.At), p.AccountID, p.RemoteID, ts(p.At), p.Metric, p.Value); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (r stats) Latest(ctx context.Context, accountID, remoteID string) (map[string]store.StatPoint, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT s.metric, s.at, s.value FROM stat_snapshot s
		JOIN (SELECT metric, MAX(at) AS at FROM stat_snapshot WHERE account_id=? AND remote_id=? GROUP BY metric) m
		  ON s.metric = m.metric AND s.at = m.at
		WHERE s.account_id=? AND s.remote_id=?`, accountID, remoteID, accountID, remoteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]store.StatPoint{}
	for rows.Next() {
		p := store.StatPoint{AccountID: accountID, RemoteID: remoteID}
		var at string
		if err := rows.Scan(&p.Metric, &at, &p.Value); err != nil {
			return nil, err
		}
		p.At = parseTS(at)
		out[p.Metric] = p
	}
	return out, rows.Err()
}

func (r stats) Series(ctx context.Context, accountID, remoteID, metric string, from, to time.Time) ([]store.StatPoint, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT at, value FROM stat_snapshot WHERE account_id=? AND remote_id=? AND metric=? AND at>=? AND at<=? ORDER BY at, id`,
		accountID, remoteID, metric, ts(from), ts(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.StatPoint
	for rows.Next() {
		p := store.StatPoint{AccountID: accountID, RemoteID: remoteID, Metric: metric}
		var at string
		if err := rows.Scan(&at, &p.Value); err != nil {
			return nil, err
		}
		p.At = parseTS(at)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r stats) LatestByRemote(ctx context.Context, accountID string) (map[string]map[string]store.StatPoint, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT s.remote_id, s.metric, s.at, s.value FROM stat_snapshot s
		JOIN (SELECT remote_id, metric, MAX(at) AS at FROM stat_snapshot WHERE account_id=? AND remote_id<>'' GROUP BY remote_id, metric) m
		  ON s.remote_id = m.remote_id AND s.metric = m.metric AND s.at = m.at
		WHERE s.account_id=?`, accountID, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]store.StatPoint{}
	for rows.Next() {
		p := store.StatPoint{AccountID: accountID}
		var at string
		if err := rows.Scan(&p.RemoteID, &p.Metric, &at, &p.Value); err != nil {
			return nil, err
		}
		p.At = parseTS(at)
		if out[p.RemoteID] == nil {
			out[p.RemoteID] = map[string]store.StatPoint{}
		}
		out[p.RemoteID][p.Metric] = p
	}
	return out, rows.Err()
}

func (r stats) Replace(ctx context.Context, accountID, metric string, from, to time.Time, pts []store.StatPoint) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM stat_snapshot WHERE account_id=? AND remote_id='' AND metric=? AND at>=? AND at<=?`, accountID, metric, ts(from), ts(to)); err != nil {
		tx.Rollback()
		return err
	}
	for _, p := range pts {
		if _, err := tx.ExecContext(ctx, `INSERT INTO stat_snapshot(id, account_id, remote_id, at, metric, value) VALUES(?,?,?,?,?,?)`,
			id.At(p.At), accountID, "", ts(p.At), metric, p.Value); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// ---- activity

type activity struct{ db *sql.DB }

func (r activity) Add(ctx context.Context, a store.Activity) error {
	if a.ID == "" {
		a.ID = id.At(a.At)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO activity(id, at, actor, verb, object_type, object_id, message) VALUES(?,?,?,?,?,?,?)`,
		a.ID, ts(a.At), a.Actor, a.Verb, a.ObjectType, a.ObjectID, a.Message)
	return err
}

func (r activity) List(ctx context.Context, limit int) ([]store.Activity, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, at, actor, verb, object_type, object_id, message FROM activity ORDER BY at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Activity
	for rows.Next() {
		var a store.Activity
		var at string
		if err := rows.Scan(&a.ID, &at, &a.Actor, &a.Verb, &a.ObjectType, &a.ObjectID, &a.Message); err != nil {
			return nil, err
		}
		a.At = parseTS(at)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r activity) Find(ctx context.Context, f store.ActivityFilter) ([]store.Activity, error) {
	q := `SELECT id, at, actor, verb, object_type, object_id, message FROM activity WHERE 1=1`
	var args []any
	switch {
	case f.Actor == "agent:":
		q += ` AND actor LIKE 'agent:%'`
	case f.Actor != "":
		q += ` AND actor = ?`
		args = append(args, f.Actor)
	}
	if f.ObjectType != "" {
		q += ` AND object_type = ?`
		args = append(args, f.ObjectType)
	}
	if f.ObjectID != "" {
		q += ` AND object_id = ?`
		args = append(args, f.ObjectID)
	}
	if f.Before != nil {
		q += ` AND at < ?`
		args = append(args, ts(*f.Before))
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	q += ` ORDER BY at DESC, rowid DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Activity
	for rows.Next() {
		var a store.Activity
		var at string
		if err := rows.Scan(&a.ID, &at, &a.Actor, &a.Verb, &a.ObjectType, &a.ObjectID, &a.Message); err != nil {
			return nil, err
		}
		a.At = parseTS(at)
		out = append(out, a)
	}
	return out, rows.Err()
}

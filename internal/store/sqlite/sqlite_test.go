package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenMigrateSettingsAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "antro.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := db.SchemaVersion(ctx); err != nil || v < 1 {
		t.Fatalf("schema version = %d, %v", v, err)
	}
	if _, ok, _ := db.Settings().Get(ctx, "first_run_done"); ok {
		t.Fatal("unexpected setting")
	}
	if err := db.Settings().Set(ctx, "first_run_done", "1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Settings().Set(ctx, "first_run_done", "2"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = Open(ctx, path) // migrations must be idempotent
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	v, ok, err := db.Settings().Get(ctx, "first_run_done")
	if err != nil || !ok || v != "2" {
		t.Fatalf("got %q %v %v", v, ok, err)
	}
}

func TestForeignKeysAreOn(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "antro.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.db.ExecContext(ctx, `INSERT INTO account(id, brand_id, platform, mode) VALUES('a','missing','youtube','auto')`)
	if err == nil {
		t.Fatal("expected foreign key error for unknown brand")
	}
}

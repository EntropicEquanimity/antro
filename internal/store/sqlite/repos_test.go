package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/store"
)

func TestRepos(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b, err := db.Brands().List(ctx)
	if err != nil || len(b) != 2 || b[0].ID != "brand-a" {
		t.Fatalf("seed brands: %v %+v", err, b)
	}
	now := time.Date(2026, 12, 4, 1, 2, 3, 0, time.UTC)
	a := store.Account{ID: "a1", BrandID: "brand-a", Platform: "youtube", PlatformAccountID: "UC1", DisplayName: "Dev", Mode: "auto", Status: store.StatusConnected, ConnectedAt: &now}
	if err := db.Accounts().Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	dup := a
	dup.ID = "a2"
	if err := db.Accounts().Create(ctx, dup); err == nil {
		t.Fatal("same channel connected twice")
	}
	got, err := db.Accounts().FindByPlatformID(ctx, "youtube", "UC1")
	if err != nil || got.ID != "a1" || !got.ConnectedAt.Equal(now) {
		t.Fatalf("%v %+v", err, got)
	}
	got.Status = store.StatusNeedsReauth
	if err := db.Accounts().Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Accounts().Get(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if err := db.Credentials().Put(ctx, store.Credential{AccountID: "a1", Kind: "oauth_token", Ciphertext: []byte{1, 2}, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.Credentials().Put(ctx, store.Credential{AccountID: "a1", Kind: "oauth_token", Ciphertext: []byte{3}, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	c, _ := db.Credentials().Get(ctx, "a1", "oauth_token")
	if len(c.Ciphertext) != 1 {
		t.Fatal("upsert failed")
	}
	db.Usage().Add(ctx, "youtube", "default", "2026-12-04", 50)
	db.Usage().Add(ctx, "youtube", "default", "2026-12-04", 1)
	if n, _ := db.Usage().Get(ctx, "youtube", "default", "2026-12-04"); n != 51 {
		t.Fatalf("usage %d", n)
	}
	db.Stats().Add(ctx, []store.StatPoint{{AccountID: "a1", Metric: "followers", At: now, Value: 10}, {AccountID: "a1", Metric: "followers", At: now.Add(time.Hour), Value: 12}})
	l, _ := db.Stats().Latest(ctx, "a1", "")
	if l["followers"].Value != 12 {
		t.Fatalf("latest %+v", l)
	}
	db.UploadSessions().Put(ctx, "k", "youtube", `{"url":"u"}`)
	if s, err := db.UploadSessions().Get(ctx, "k"); err != nil || s != `{"url":"u"}` {
		t.Fatal(s, err)
	}
	if err := db.Accounts().Delete(ctx, "a1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Credentials().Get(ctx, "a1", "oauth_token"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("credentials should cascade")
	}
}

func TestTsIsFixedWidthAndSorts(t *testing.T) {
	a := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	b := a.Add(500 * time.Millisecond)
	if len(ts(a)) != len(ts(b)) || !(ts(a) < ts(b)) {
		t.Fatalf("%q vs %q", ts(a), ts(b))
	}
	if got := parseTS(ts(b)); !got.Equal(b) {
		t.Fatalf("round trip: %v", got)
	}
}

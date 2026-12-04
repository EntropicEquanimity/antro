package posts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/quota"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/store/sqlite"
)

// fakePlatform is a platform-held publisher whose uploads the test controls.
type fakePlatform struct {
	mu        sync.Mutex
	uploads   []platform.Post
	errs      []error // returned by successive uploads, then success
	block     chan struct{}
	cancelled []string
	updated   []platform.Post
}

func (*fakePlatform) ID() string          { return "tube" }
func (*fakePlatform) Mode() platform.Mode { return platform.Auto }
func (*fakePlatform) Capabilities() platform.Capabilities {
	return platform.Capabilities{Name: "Tube", Formats: map[platform.Format]string{platform.Long: "Video", platform.Short: "Short"},
		Hold: platform.HoldPlatform, CaptionLimit: 5000, TitleLimit: 100,
		Fields: []platform.FieldSpec{
			{Key: "privacy", Kind: "choice", Choices: []string{"public", "private"}, Default: "public"},
			{Key: "made_for_kids", Kind: "bool", Required: true, Default: false},
		}}
}
func (*fakePlatform) Validate(_ context.Context, p platform.Post) []platform.Problem {
	if _, ok := p.Fields["made_for_kids"].(bool); !ok {
		return []platform.Problem{{Field: "made_for_kids", Message: "Choose made for kids.", Blocking: true}}
	}
	if p.Title == "" {
		return []platform.Problem{{Field: "title", Message: "A title is required.", Blocking: true}}
	}
	return nil
}
func (f *fakePlatform) Upload(ctx context.Context, _ platform.Session, p platform.Post, progress platform.Progress) (platform.Result, error) {
	f.mu.Lock()
	f.uploads = append(f.uploads, p)
	var err error
	if len(f.errs) > 0 {
		err, f.errs = f.errs[0], f.errs[1:]
	}
	block := f.block
	f.mu.Unlock()
	progress(5, 10)
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return platform.Result{}, ctx.Err()
		}
	}
	if err != nil {
		return platform.Result{}, err
	}
	r := platform.Result{RemoteID: "vid1", Permalink: "https://tube/vid1", State: "public"}
	if p.ReleaseAt != nil {
		r.ReleaseAt, r.State = p.ReleaseAt, "private, goes public at release time"
	}
	return r, nil
}
func (f *fakePlatform) UpdateScheduled(_ context.Context, _ platform.Session, p platform.Post) error {
	f.mu.Lock()
	f.updated = append(f.updated, p)
	f.mu.Unlock()
	return nil
}
func (f *fakePlatform) CancelScheduled(_ context.Context, _ platform.Session, p platform.Post) error {
	f.mu.Lock()
	f.cancelled = append(f.cancelled, p.RemoteID)
	f.mu.Unlock()
	return nil
}
func (f *fakePlatform) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.uploads) }

type fakeSessions struct{}

func (fakeSessions) Session(_ context.Context, id string) (platform.Session, store.Account, error) {
	return platform.Session{AccountID: id}, store.Account{ID: id}, nil
}
func (fakeSessions) Check(_ context.Context, _ string, err error) error { return err }

type tempErr struct{}

func (tempErr) Error() string   { return "503 backend error" }
func (tempErr) Temporary() bool { return true }

type env struct {
	st   *sqlite.DB
	svc  *Service
	fp   *fakePlatform
	clk  *clock.Fake
	item store.ContentItem
	ctx  context.Context
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := sqlite.Open(ctx, filepath.Join(dir, "antro.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	clk := clock.NewFake(time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC))
	fp := &fakePlatform{}
	reg := platform.NewRegistry()
	reg.Register(fp)
	if err := st.Accounts().Create(ctx, store.Account{ID: "acc1", BrandID: "brand-a", Platform: "tube", DisplayName: "Entro", Mode: "auto", Status: store.StatusConnected}); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(dir, "v.mp4")
	os.WriteFile(video, []byte("video"), 0o600)
	item := store.ContentItem{ID: "item1", Kind: "long", Title: "Devlog 14", Description: "Wall jumps", CreatedBy: "person", CreatedAt: clk.Now(), UpdatedAt: clk.Now()}
	if err := st.Content().Create(ctx, item); err != nil {
		t.Fatal(err)
	}
	st.Media().Add(ctx, store.Media{ID: "m1", ItemID: "item1", Path: video, Filename: "v.mp4", Role: store.RoleMain, CreatedAt: clk.Now()})
	svc := New(Options{Store: st, Platforms: reg, Sessions: fakeSessions{}, Clock: clk, Retries: []time.Duration{time.Minute, 5 * time.Minute}})
	return &env{st: st, svc: svc, fp: fp, clk: clk, item: item, ctx: ctx}
}

func (e *env) state(t *testing.T, id string) store.Post {
	t.Helper()
	p, err := e.st.Posts().Get(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// waitIdle runs the worker once and waits for its uploads to finish.
func (e *env) run() {
	e.svc.work.step(e.ctx)
	e.svc.work.wg.Wait()
}

func ptr[T any](v T) *T { return &v }

func TestConfirmUploadsAndSchedules(t *testing.T) {
	e := setup(t)
	p, err := e.svc.Create(e.ctx, "item1", "acc1", DraftFields{}, ActorPerson)
	if err != nil {
		t.Fatal(err)
	}
	if p.Settings["privacy"] != "public" || p.Settings["made_for_kids"] != nil {
		t.Fatalf("defaults: optional filled, required left to the person: %v", p.Settings)
	}
	// Required field missing: Confirm keeps it a draft with the problem.
	res, err := e.svc.Confirm(e.ctx, "item1", nil, ActorPerson)
	if err != nil || len(res) != 1 || res[0].State != Draft || !platform.HasProblems(res[0].Problems) {
		t.Fatalf("confirm with problem: %+v %v", res, err)
	}
	rel := e.clk.Now().Add(18 * time.Hour)
	relp := &rel
	if _, err := e.svc.Update(e.ctx, p.ID, DraftFields{Settings: map[string]any{"made_for_kids": false}, ReleaseAt: &relp, Title: ptr("Devlog 14: wall jumps")}, ActorPerson); err != nil {
		t.Fatal(err)
	}
	res, _ = e.svc.Confirm(e.ctx, "item1", nil, ActorPerson)
	if res[0].State != Confirmed || !strings.Contains(res[0].Plan, "makes it public at") {
		t.Fatalf("confirm: %+v", res)
	}
	e.run()
	got := e.state(t, p.ID)
	if got.State != ScheduledPlatform || got.PlatformPostID != "vid1" || got.ScheduleMode != ModePlatform {
		t.Fatalf("after upload: %+v", got)
	}
	up := e.fp.uploads[0]
	if up.Title != "Devlog 14: wall jumps" || up.Description != "Wall jumps" || up.Key != "post:"+p.ID || up.ReleaseAt == nil {
		t.Fatalf("platform post: %+v", up)
	}
	// Release time passes: the worker marks it published.
	e.clk.Advance(19 * time.Hour)
	e.run()
	if got := e.state(t, p.ID); got.State != Published || got.PublishedAt == nil || !got.PublishedAt.Equal(rel) {
		t.Fatalf("published: %+v", got)
	}
	evs, _ := e.svc.Events(e.ctx, p.ID)
	var trail []string
	for _, ev := range evs {
		trail = append(trail, ev.State)
	}
	if strings.Join(trail, ",") != "draft,confirmed,uploading,scheduled_platform,published" {
		t.Fatalf("timeline: %v", trail)
	}
}

func TestRetriesThenFails(t *testing.T) {
	e := setup(t)
	p, _ := e.svc.Create(e.ctx, "item1", "acc1", DraftFields{Settings: map[string]any{"made_for_kids": false}}, ActorPerson)
	e.svc.Confirm(e.ctx, "item1", nil, ActorPerson)
	e.fp.errs = []error{tempErr{}, tempErr{}, tempErr{}}
	e.run()
	got := e.state(t, p.ID)
	if got.State != Confirmed || got.Attempts != 1 || got.NextAttemptAt == nil {
		t.Fatalf("first retry: %+v", got)
	}
	e.run() // not due yet
	if e.fp.count() != 1 {
		t.Fatalf("retried too early: %d", e.fp.count())
	}
	e.clk.Advance(time.Minute)
	e.run()
	e.clk.Advance(5 * time.Minute)
	e.run()
	got = e.state(t, p.ID)
	if got.State != Failed || !strings.Contains(got.Error, "503") || e.fp.count() != 3 {
		t.Fatalf("after retries: %+v (%d uploads)", got, e.fp.count())
	}
	// The person presses Retry: it uploads again and succeeds.
	if _, err := e.svc.Retry(e.ctx, p.ID, ActorPerson); err != nil {
		t.Fatal(err)
	}
	e.run()
	if got := e.state(t, p.ID); got.State != Published || got.Error != "" {
		t.Fatalf("retry: %+v", got)
	}
}

func TestPermanentErrorsFailAtOnce(t *testing.T) {
	for name, err := range map[string]error{"reauth": platform.ErrReauth, "quota": quota.ErrExceeded, "other": errors.New("400 bad request")} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			p, _ := e.svc.Create(e.ctx, "item1", "acc1", DraftFields{Settings: map[string]any{"made_for_kids": false}}, ActorPerson)
			e.svc.Confirm(e.ctx, "item1", nil, ActorPerson)
			e.fp.errs = []error{err}
			e.run()
			if got := e.state(t, p.ID); got.State != Failed || e.fp.count() != 1 {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestRecoverAfterStop(t *testing.T) {
	e := setup(t)
	p, _ := e.svc.Create(e.ctx, "item1", "acc1", DraftFields{Settings: map[string]any{"made_for_kids": false}}, ActorPerson)
	e.svc.Confirm(e.ctx, "item1", nil, ActorPerson)
	e.fp.block = make(chan struct{})
	ctx, stop := context.WithCancel(e.ctx)
	e.svc.work.step(ctx)
	for e.state(t, p.ID).State != Uploading {
		time.Sleep(5 * time.Millisecond)
	}
	if sent, total, ok := e.svc.Progress(p.ID); !ok || sent != 5 || total != 10 {
		t.Fatalf("progress %d/%d %v", sent, total, ok)
	}
	if !e.svc.Busy() {
		t.Fatal("busy while uploading")
	}
	stop() // antro shuts down mid-upload
	e.svc.Wait(time.Second)
	if got := e.state(t, p.ID); got.State != Confirmed {
		t.Fatalf("after stop: %s", got.State)
	}
	// Simulate a crash that left it "uploading": recover puts it back.
	got := e.state(t, p.ID)
	got.State = Uploading
	e.st.Posts().Update(e.ctx, got)
	e.svc.recover(e.ctx)
	e.fp.block = nil
	e.run()
	if got := e.state(t, p.ID); got.State != Published || e.fp.count() != 2 {
		t.Fatalf("after recover: %+v", got)
	}
}

func TestCancel(t *testing.T) {
	e := setup(t)
	rel := e.clk.Now().Add(48 * time.Hour)
	relp := &rel
	p, _ := e.svc.Create(e.ctx, "item1", "acc1", DraftFields{Settings: map[string]any{"made_for_kids": false}, ReleaseAt: &relp}, ActorPerson)
	e.svc.Confirm(e.ctx, "item1", nil, ActorPerson)
	e.run()
	got, err := e.svc.Cancel(e.ctx, p.ID, ActorPerson)
	if err != nil || got.State != Cancelled || len(e.fp.cancelled) != 1 || e.fp.cancelled[0] != "vid1" {
		t.Fatalf("cancel scheduled: %+v %v %v", got, err, e.fp.cancelled)
	}
	if err := e.svc.Delete(e.ctx, p.ID, ActorPerson); err == nil {
		t.Fatal("a post that was uploaded can't be removed")
	}

	// Cancel during an upload stops it; nothing is published.
	e2 := setup(t)
	p2, _ := e2.svc.Create(e2.ctx, "item1", "acc1", DraftFields{Settings: map[string]any{"made_for_kids": false}}, ActorPerson)
	e2.svc.Confirm(e2.ctx, "item1", nil, ActorPerson)
	e2.fp.block = make(chan struct{})
	e2.svc.work.step(e2.ctx)
	for e2.state(t, p2.ID).State != Uploading {
		time.Sleep(5 * time.Millisecond)
	}
	if got, err := e2.svc.Cancel(e2.ctx, p2.ID, ActorPerson); err != nil || got.State != Cancelled {
		t.Fatalf("cancel upload: %+v %v", got, err)
	}
}

func TestPushAndEditRules(t *testing.T) {
	e := setup(t)
	rel := e.clk.Now().Add(48 * time.Hour)
	relp := &rel
	p, _ := e.svc.Create(e.ctx, "item1", "acc1", DraftFields{Settings: map[string]any{"made_for_kids": false}, ReleaseAt: &relp}, ActorPerson)
	if _, err := e.svc.Push(e.ctx, p.ID, ActorPerson); err == nil {
		t.Fatal("push before upload should be refused")
	}
	e.svc.Confirm(e.ctx, "item1", nil, ActorPerson)
	e.run()
	later := rel.Add(time.Hour)
	laterp := &later
	if _, err := e.svc.Update(e.ctx, p.ID, DraftFields{Caption: ptr("New text"), ReleaseAt: &laterp}, ActorPerson); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Push(e.ctx, p.ID, ActorPerson); err != nil {
		t.Fatal(err)
	}
	if len(e.fp.updated) != 1 || e.fp.updated[0].Description != "New text" || !e.fp.updated[0].ReleaseAt.Equal(later) || e.fp.updated[0].RemoteID != "vid1" {
		t.Fatalf("pushed: %+v", e.fp.updated)
	}
	// Past release time on a draft is a problem.
	e.st.Content().Create(e.ctx, store.ContentItem{ID: "item2", Kind: "short", Title: "S", CreatedAt: e.clk.Now(), UpdatedAt: e.clk.Now()})
	past := e.clk.Now().Add(-time.Hour)
	pastp := &past
	p2, _ := e.svc.Create(e.ctx, "item2", "acc1", DraftFields{Settings: map[string]any{"made_for_kids": false}, ReleaseAt: &pastp}, ActorPerson)
	ps, _ := e.svc.Problems(e.ctx, p2)
	var msgs []string
	for _, x := range ps {
		msgs = append(msgs, x.Message)
	}
	if !strings.Contains(strings.Join(msgs, " "), "release time has passed") || !strings.Contains(strings.Join(msgs, " "), "Add the video") {
		t.Fatalf("problems: %v", msgs)
	}
	if _, err := e.svc.Create(e.ctx, "item2", "acc1", DraftFields{}, ActorPerson); err == nil {
		t.Fatal("duplicate target should be refused")
	}
}

func TestTransitions(t *testing.T) {
	if CanMove(Published, Draft) || CanMove(Draft, Uploading) || !CanMove(Failed, Confirmed) || !CanMove(ScheduledPlatform, Cancelled) {
		t.Fatal("transition table")
	}
}

package posts

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// fakeApp is an app-held platform like Instagram: Upload prepares when there
// is a release time, Publish releases.
type fakeApp struct {
	mu        sync.Mutex
	prepared  []platform.Post
	published []platform.Post
	pubErrs   []error
}

func (*fakeApp) ID() string          { return "gram" }
func (*fakeApp) Mode() platform.Mode { return platform.Auto }
func (*fakeApp) Capabilities() platform.Capabilities {
	return platform.Capabilities{Name: "Gram", Formats: map[platform.Format]string{platform.Short: "Reel"}, Hold: platform.HoldApp}
}
func (*fakeApp) PrepareLead() time.Duration                                 { return 30 * time.Minute }
func (*fakeApp) Validate(context.Context, platform.Post) []platform.Problem { return nil }
func (f *fakeApp) Upload(_ context.Context, _ platform.Session, p platform.Post, _ platform.Progress) (platform.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p.ReleaseAt != nil {
		f.prepared = append(f.prepared, p)
		return platform.Result{RemoteID: "container1", Prepared: true, State: "ready"}, nil
	}
	f.published = append(f.published, p)
	return platform.Result{RemoteID: "media1", State: "published", Permalink: "https://gram/p/1"}, nil
}
func (f *fakeApp) Publish(_ context.Context, _ platform.Session, p platform.Post) (platform.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pubErrs) > 0 {
		err := f.pubErrs[0]
		f.pubErrs = f.pubErrs[1:]
		return platform.Result{}, err
	}
	f.published = append(f.published, p)
	return platform.Result{RemoteID: "media1", State: "published", Permalink: "https://gram/p/1"}, nil
}
func (*fakeApp) UpdateScheduled(context.Context, platform.Session, platform.Post) error { return nil }
func (*fakeApp) CancelScheduled(context.Context, platform.Session, platform.Post) error { return nil }

func appSetup(t *testing.T) (*env, *fakeApp, store.Post) {
	e := setup(t)
	fa := &fakeApp{}
	if err := e.svc.o.Platforms.Register(fa); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Accounts().Create(e.ctx, store.Account{ID: "ig1", BrandID: "brand-a", Platform: "gram", DisplayName: "Gram", Mode: "auto", Status: store.StatusConnected}); err != nil {
		t.Fatal(err)
	}
	e.st.Content().Create(e.ctx, store.ContentItem{ID: "item2", Kind: "short", Title: "Reel", CreatedBy: "person", CreatedAt: e.clk.Now(), UpdatedAt: e.clk.Now()})
	e.st.Media().Add(e.ctx, store.Media{ID: "m2", ItemID: "item2", Path: "/tmp/x.mp4", Filename: "x.mp4", Role: store.RoleMain, CreatedAt: e.clk.Now()})
	rel := e.clk.Now().Add(3 * time.Hour)
	relp := &rel
	p, err := e.svc.Create(e.ctx, "item2", "ig1", DraftFields{ReleaseAt: &relp}, ActorPerson)
	if err != nil {
		t.Fatal(err)
	}
	if p.ScheduleMode != ModeApp {
		t.Fatalf("schedule mode %s", p.ScheduleMode)
	}
	res, err := e.svc.Confirm(e.ctx, "item2", nil, ActorPerson)
	if err != nil || res[0].State != Confirmed || !strings.Contains(res[0].Plan, "This PC must be on") {
		t.Fatalf("confirm: %+v %v", res, err)
	}
	return e, fa, p
}

func TestAppHeldPreparesThenPublishesOnTime(t *testing.T) {
	e, fa, p := appSetup(t)
	e.run()
	if got := e.state(t, p.ID); got.State != Confirmed || len(fa.prepared) != 0 {
		t.Fatalf("must wait for the prepare window: %s", got.State)
	}
	e.clk.Advance(2*time.Hour + 40*time.Minute) // 20 minutes before release
	e.run()
	got := e.state(t, p.ID)
	if got.State != QueuedApp || got.PlatformPostID != "container1" || len(fa.prepared) != 1 {
		t.Fatalf("prepared: %+v", got)
	}
	e.clk.Advance(10 * time.Minute)
	e.run()
	if e.state(t, p.ID).State != QueuedApp || len(fa.published) != 0 {
		t.Fatal("must not publish before release")
	}
	e.clk.Advance(11 * time.Minute)
	e.run()
	got = e.state(t, p.ID)
	if got.State != Published || got.Permalink != "https://gram/p/1" || got.PlatformPostID != "media1" || len(fa.published) != 1 {
		t.Fatalf("published: %+v", got)
	}
	if fa.published[0].RemoteID != "container1" {
		t.Fatalf("publish should get the container id, got %q", fa.published[0].RemoteID)
	}
	evs, _ := e.svc.Events(e.ctx, p.ID)
	var trail []string
	for _, ev := range evs {
		trail = append(trail, ev.State)
	}
	if strings.Join(trail, ",") != "draft,confirmed,uploading,queued_app,publishing,published" {
		t.Fatalf("timeline: %v", trail)
	}
}

func TestAppHeldMissedWaitsForPerson(t *testing.T) {
	e, fa, p := appSetup(t)
	e.clk.Advance(2*time.Hour + 40*time.Minute)
	e.run()                      // prepared
	e.clk.Advance(2 * time.Hour) // antro was off past the release time
	e.run()
	got := e.state(t, p.ID)
	if got.State != Missed || len(fa.published) != 0 || got.PlatformPostID != "" {
		t.Fatalf("missed: %+v", got)
	}
	// "Publish now" clears the old time and releases on the next pass.
	if _, err := e.svc.Retry(e.ctx, p.ID, ActorPerson); err != nil {
		t.Fatal(err)
	}
	e.run()
	if got := e.state(t, p.ID); got.State != Published || got.ReleaseAt != nil {
		t.Fatalf("publish now: %+v", got)
	}
}

func TestAppHeldNeverPreparedAndLateIsMissed(t *testing.T) {
	e, _, p := appSetup(t)
	e.clk.Advance(4 * time.Hour) // PC was off the whole window
	e.run()
	if got := e.state(t, p.ID); got.State != Missed {
		t.Fatalf("state %s", got.State)
	}
}

func TestAppHeldPublishRetriesThenFails(t *testing.T) {
	e, fa, p := appSetup(t)
	fa.pubErrs = []error{tempErr{}}
	e.clk.Advance(2*time.Hour + 40*time.Minute)
	e.run()
	e.clk.Advance(21 * time.Minute)
	e.run()
	got := e.state(t, p.ID)
	if got.State != QueuedApp || got.NextAttemptAt == nil || got.Attempts != 1 {
		t.Fatalf("retry: %+v", got)
	}
	e.clk.Advance(2 * time.Minute)
	e.run()
	if got := e.state(t, p.ID); got.State != Published {
		t.Fatalf("after retry: %+v", got)
	}
}

func TestAppHeldCancelBeforeRelease(t *testing.T) {
	e, fa, p := appSetup(t)
	e.clk.Advance(2*time.Hour + 40*time.Minute)
	e.run()
	got, err := e.svc.Cancel(e.ctx, p.ID, ActorPerson)
	if err != nil || got.State != Cancelled {
		t.Fatalf("%+v %v", got, err)
	}
	e.clk.Advance(time.Hour)
	e.run()
	if len(fa.published) != 0 {
		t.Fatal("a cancelled post must never publish")
	}
}

func TestInterruptedPublishIsNotRetriedByItself(t *testing.T) {
	e, _, p := appSetup(t)
	got := e.state(t, p.ID)
	got.State = Publishing
	if err := e.st.Posts().Update(e.ctx, got); err != nil {
		t.Fatal(err)
	}
	e.svc.recover(e.ctx)
	if got := e.state(t, p.ID); got.State != Failed || !strings.Contains(got.Error, "Check the account") {
		t.Fatalf("%+v", got)
	}
}

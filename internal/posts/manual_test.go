package posts

import (
	"strings"
	"testing"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform/tiktok"
	"github.com/EntropicEquanimity/antro/internal/platform/x"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// manualSetup adds an X and a TikTok account and a short with a video.
func manualSetup(t *testing.T, notes *[]Notice) *env {
	t.Helper()
	e := setup(t)
	e.svc.o.Notify = func(n Notice) { *notes = append(*notes, n) }
	if err := e.svc.o.Platforms.Register(x.New()); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.o.Platforms.Register(tiktok.New()); err != nil {
		t.Fatal(err)
	}
	for _, a := range []store.Account{
		{ID: "x1", BrandID: "brand-a", Platform: "x", Handle: "@EntropyMakes", DisplayName: "@EntropyMakes", Mode: "manual", Status: store.StatusConnected},
		{ID: "tt1", BrandID: "brand-a", Platform: "tiktok", Handle: "@entro", DisplayName: "@entro", Mode: "manual", Status: store.StatusConnected},
	} {
		if err := e.st.Accounts().Create(e.ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	now := e.clk.Now()
	e.st.Content().Create(e.ctx, store.ContentItem{ID: "item3", Kind: "short", Title: "Wall jump", Description: "New wall jumps are in!", Tags: []string{"gamedev", "#indiegame"}, CreatedBy: "person", CreatedAt: now, UpdatedAt: now})
	e.st.Media().Add(e.ctx, store.Media{ID: "m3", ItemID: "item3", Path: "/tmp/jump.mp4", Filename: "jump.mp4", Mime: "video/mp4", Role: store.RoleMain, Width: 1080, Height: 1920, DurationMS: 30000, CreatedAt: now})
	return e
}

func TestManualKitReminderAndLog(t *testing.T) {
	var notes []Notice
	e := manualSetup(t, &notes)
	rel := e.clk.Now().Add(2 * time.Hour)
	relp := &rel
	px, err := e.svc.Create(e.ctx, "item3", "x1", DraftFields{ReleaseAt: &relp}, ActorPerson)
	if err != nil || px.ScheduleMode != ModeManual {
		t.Fatalf("create: %+v %v", px, err)
	}
	ptt, err := e.svc.Create(e.ctx, "item3", "tt1", DraftFields{}, ActorPerson)
	if err != nil {
		t.Fatal(err)
	}
	// TikTok asks whether the video has AI-generated content: Confirm refuses until answered.
	res, _ := e.svc.Confirm(e.ctx, "item3", nil, ActorPerson)
	for _, r := range res {
		if r.PostID == ptt.ID && (r.State != Draft || !strings.Contains(r.Problems[0].Message, "AI-generated")) {
			t.Fatalf("tiktok must need the AI answer: %+v", r)
		}
		if r.PostID == px.ID && !strings.Contains(r.Plan, "remind you") {
			t.Fatalf("plan: %s", r.Plan)
		}
	}
	if _, err := e.svc.Update(e.ctx, ptt.ID, DraftFields{Settings: map[string]any{"ai_generated": true}}, ActorPerson); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Confirm(e.ctx, "item3", []string{ptt.ID}, ActorPerson); err != nil {
		t.Fatal(err)
	}
	e.run()
	if e.fp.count() != 0 {
		t.Fatal("nothing may be uploaded for manual platforms")
	}
	gx, gt := e.state(t, px.ID), e.state(t, ptt.ID)
	if gx.State != AwaitingManual || gt.State != AwaitingManual {
		t.Fatalf("states %s %s", gx.State, gt.State)
	}
	// TikTok had no release time: reminded at once. X waits for its time.
	if len(notes) != 1 || !strings.Contains(notes[0].Title, "TikTok") || !strings.HasPrefix(notes[0].Path, "/manual#post-") {
		t.Fatalf("notes: %+v", notes)
	}
	e.run()
	if len(notes) != 1 {
		t.Fatalf("must remind once: %+v", notes)
	}
	e.clk.Advance(2*time.Hour + time.Minute)
	e.run()
	if len(notes) != 2 || !strings.Contains(notes[1].Title, "X") {
		t.Fatalf("X reminder: %+v", notes)
	}
	waiting, logged, err := e.svc.ManualQueue(e.ctx, 10)
	if err != nil || len(waiting) != 2 || len(logged) != 0 {
		t.Fatalf("queue: %d %d %v", len(waiting), len(logged), err)
	}
	k, err := e.svc.Kit(e.ctx, px.ID)
	if err != nil || !k.Due || !strings.Contains(k.Kit.Text, "#gamedev #indiegame") || k.Kit.OpenURL != "https://x.com/compose/post" || len(k.Kit.Files) != 1 {
		t.Fatalf("kit: %+v %v", k, err)
	}

	// Mark posted: a bad link is refused, a good one logs and keeps the numbers.
	if _, err := e.svc.MarkPosted(e.ctx, px.ID, LoggedPost{Link: "not a link"}, ActorPerson); err == nil {
		t.Fatal("bad link accepted")
	}
	if _, err := e.svc.MarkPosted(e.ctx, px.ID, LoggedPost{Link: "x"}, "agent:bot"); err == nil {
		t.Fatal("agent logged a post")
	}
	p, err := e.svc.MarkPosted(e.ctx, px.ID, LoggedPost{Link: "https://x.com/EntropyMakes/status/1", Stats: map[string]float64{"views": 120, "bogus": 5}}, ActorPerson)
	if err != nil || p.State != Logged || p.Permalink == "" || p.PublishedAt == nil {
		t.Fatalf("logged: %+v %v", p, err)
	}
	if s := ManualStats(e.state(t, px.ID)); s["views"] != 120 || len(s) != 1 {
		t.Fatalf("stats: %v", s)
	}
	// Correct the link later, then undo.
	if p, err = e.svc.MarkPosted(e.ctx, px.ID, LoggedPost{Link: "https://x.com/EntropyMakes/status/2"}, ActorPerson); err != nil || p.State != Logged || !strings.HasSuffix(p.Permalink, "/2") {
		t.Fatalf("correct: %+v %v", p, err)
	}
	if p, err = e.svc.Reopen(e.ctx, px.ID, ActorPerson); err != nil || p.State != AwaitingManual || p.Permalink != "" {
		t.Fatalf("reopen: %+v %v", p, err)
	}
	// Skipping a kit cancels it; it can come back to draft.
	if p, err = e.svc.Cancel(e.ctx, ptt.ID, ActorPerson); err != nil || p.State != Cancelled {
		t.Fatalf("cancel: %+v %v", p, err)
	}
}

func TestManualNeverReleasesUnconfirmed(t *testing.T) {
	var notes []Notice
	e := manualSetup(t, &notes)
	p, _ := e.svc.Create(e.ctx, "item3", "x1", DraftFields{}, ActorPerson)
	e.run()
	if got := e.state(t, p.ID); got.State != Draft || len(notes) != 0 {
		t.Fatalf("draft moved: %s %v", got.State, notes)
	}
}

func TestManualXTooLongIsBlocked(t *testing.T) {
	var notes []Notice
	e := manualSetup(t, &notes)
	long := strings.Repeat("word ", 70)
	p, _ := e.svc.Create(e.ctx, "item3", "x1", DraftFields{Caption: &long}, ActorPerson)
	res, _ := e.svc.Confirm(e.ctx, "item3", []string{p.ID}, ActorPerson)
	if res[0].State != Draft || !strings.Contains(res[0].Problems[0].Message, "280") {
		t.Fatalf("%+v", res)
	}
}

package posts

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/quota"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// worker uploads confirmed posts (docs/SPEC.md §8): it wakes every 30
// seconds and whenever something changes, keeps to the upload limits, retries
// network and server errors with backoff, and marks platform-held posts
// published once their release time passes.
type worker struct {
	s       *Service
	kickc   chan struct{}
	mu      sync.Mutex
	running map[string]*upload // post id -> upload in progress
	pubbing map[string]bool    // post id -> app-held publish in progress
	wg      sync.WaitGroup
}

type upload struct {
	platform    string
	sent, total int64
	cancel      context.CancelFunc
	stopped     bool // the person cancelled it
}

func newWorker(s *Service) *worker {
	return &worker{s: s, kickc: make(chan struct{}, 1), running: map[string]*upload{}, pubbing: map[string]bool{}}
}

func (w *worker) kick() {
	select {
	case w.kickc <- struct{}{}:
	default:
	}
}

// Run recovers uploads that a stop interrupted, then works until ctx ends.
// Uploads in progress stop at their next chunk and continue on the next start.
func (s *Service) Run(ctx context.Context) {
	w := s.work
	s.recover(ctx)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		w.step(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w.kickc:
		}
	}
}

// Wait blocks until running uploads have stopped or d passes.
func (s *Service) Wait(d time.Duration) {
	c := make(chan struct{})
	go func() { s.work.wg.Wait(); close(c) }()
	select {
	case <-c:
	case <-time.After(d):
	}
}

// Busy reports whether an upload is running or due now.
func (s *Service) Busy() bool {
	s.work.mu.Lock()
	n := len(s.work.running) + len(s.work.pubbing)
	s.work.mu.Unlock()
	if n > 0 {
		return true
	}
	due, _ := s.due(context.Background())
	return len(due) > 0
}

// Progress reports how far a post's upload is.
func (s *Service) Progress(postID string) (sent, total int64, ok bool) {
	s.work.mu.Lock()
	defer s.work.mu.Unlock()
	u, ok := s.work.running[postID]
	if !ok {
		return 0, 0, false
	}
	return u.sent, u.total, true
}

// Kick asks the worker to look for work now.
func (s *Service) Kick() { s.work.kick() }

// recover puts posts that were uploading when antro stopped back in line.
// The platform module continues their upload session where it stopped.
func (s *Service) recover(ctx context.Context) {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{Uploading}})
	if err != nil {
		s.o.Log.Warn("recover uploads", "err", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range list {
		_ = s.move(ctx, &p, Confirmed, ActorSystem, "antro stopped during the upload; continuing where it stopped")
	}
	// A publish that was interrupted may or may not have gone through. Never
	// retry it by itself: that could post twice.
	if pub, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{Publishing}}); err == nil {
		for _, p := range pub {
			p.Error = "antro stopped while publishing. Check the account to see whether the post went out, then press Retry only if it did not."
			_ = s.move(ctx, &p, Failed, ActorSystem, p.Error)
		}
	}
}

// appGrace is how late an app-held release may still be published when antro
// finds it overdue (a short stall); later than this it is "Missed" and waits
// for the person (docs/SPEC.md §5.2, Q3).
const appGrace = 15 * time.Minute

// appLead returns the prepare lead time of an app-held post's platform.
func (s *Service) appLead(ctx context.Context, p store.Post) (time.Duration, bool) {
	a, err := s.o.Store.Accounts().Get(ctx, p.AccountID)
	if err != nil {
		return 0, false
	}
	pl, ok := s.o.Platforms.Get(a.Platform)
	if !ok {
		return 0, false
	}
	if pl.Capabilities().Hold != platform.HoldApp {
		return 0, false
	}
	if ap, ok := pl.(platform.AppPublisher); ok {
		return ap.PrepareLead(), true
	}
	return 30 * time.Minute, true
}

// holdOf returns how a post's platform releases it.
func (s *Service) holdOf(ctx context.Context, p store.Post) platform.Hold {
	a, err := s.o.Store.Accounts().Get(ctx, p.AccountID)
	if err != nil {
		return platform.HoldPlatform
	}
	pl, ok := s.o.Platforms.Get(a.Platform)
	if !ok {
		return platform.HoldPlatform
	}
	return pl.Capabilities().Hold
}

func (s *Service) due(ctx context.Context) ([]store.Post, error) {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{Confirmed}})
	if err != nil {
		return nil, err
	}
	now := s.o.Clock.Now()
	out := list[:0]
	for _, p := range list {
		if p.NextAttemptAt != nil && p.NextAttemptAt.After(now) {
			continue
		}
		if s.holdOf(ctx, p) == platform.HoldManual {
			continue // kits are prepared by releaseManual, nothing is uploaded
		}
		if p.ReleaseAt != nil {
			if lead, app := s.appLead(ctx, p); app && p.ReleaseAt.Sub(now) > lead {
				continue // prepared shortly before release, not at Confirm (§7.2)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

func (w *worker) step(ctx context.Context) {
	s := w.s
	if ctx.Err() != nil {
		return
	}
	s.autoApprove(ctx)
	w.markMissed(ctx)
	s.releaseManual(ctx)
	s.remind(ctx)
	due, err := s.due(ctx)
	if err != nil {
		s.o.Log.Warn("release worker", "err", err)
		return
	}
	for _, p := range due {
		if p.ConfirmedAt == nil {
			continue // never release what nobody confirmed (§8)
		}
		a, err := s.o.Store.Accounts().Get(ctx, p.AccountID)
		if err != nil {
			continue
		}
		w.mu.Lock()
		perPlatform := 0
		for _, u := range w.running {
			if u.platform == a.Platform {
				perPlatform++
			}
		}
		_, already := w.running[p.ID]
		if already || len(w.running) >= s.o.Total || perPlatform >= s.o.PerPlatform {
			w.mu.Unlock()
			continue
		}
		uctx, cancel := context.WithCancel(ctx)
		w.running[p.ID] = &upload{platform: a.Platform, cancel: cancel}
		w.mu.Unlock()
		w.wg.Add(1)
		go w.upload(uctx, p.ID)
	}
	w.publishDue(ctx)
	w.publishApp(ctx)
}

// markMissed moves confirmed app-held posts whose release time is long gone
// to Missed, so they wait for the person instead of publishing late.
func (w *worker) markMissed(ctx context.Context) {
	s := w.s
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{Confirmed}})
	if err != nil {
		return
	}
	now := s.o.Clock.Now()
	for _, p := range list {
		if p.ReleaseAt == nil || now.Sub(*p.ReleaseAt) <= appGrace {
			continue
		}
		if _, app := s.appLead(ctx, p); !app {
			continue
		}
		w.miss(ctx, p)
	}
}

func (w *worker) miss(ctx context.Context, p store.Post) {
	s := w.s
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.o.Store.Posts().Get(ctx, p.ID)
	if err != nil || (cur.State != Confirmed && cur.State != QueuedApp) {
		return
	}
	cur.PlatformPostID, cur.RemoteState = "", ""
	cur.Error = "antro wasn't running at the release time, so the post was not published. Publish it now, change the time, or cancel it."
	_ = s.move(ctx, &cur, Missed, ActorSystem, "missed: "+cur.Error)
}

// publishApp publishes prepared app-held posts whose release time has come.
func (w *worker) publishApp(ctx context.Context) {
	s := w.s
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{QueuedApp}})
	if err != nil {
		return
	}
	now := s.o.Clock.Now()
	for _, p := range list {
		if p.ReleaseAt == nil || p.ReleaseAt.After(now) || (p.NextAttemptAt != nil && p.NextAttemptAt.After(now)) {
			continue
		}
		if now.Sub(*p.ReleaseAt) > appGrace {
			w.miss(ctx, p)
			continue
		}
		w.mu.Lock()
		if w.pubbing[p.ID] {
			w.mu.Unlock()
			continue
		}
		w.pubbing[p.ID] = true
		w.mu.Unlock()
		w.wg.Add(1)
		go w.publish(ctx, p.ID)
	}
}

func (w *worker) publish(ctx context.Context, postID string) {
	s := w.s
	defer w.wg.Done()
	defer func() {
		w.mu.Lock()
		delete(w.pubbing, postID)
		w.mu.Unlock()
		w.kick()
	}()
	s.mu.Lock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil || p.State != QueuedApp {
		s.mu.Unlock()
		return
	}
	if err := s.move(ctx, &p, Publishing, ActorSystem, "release time reached; publishing"); err != nil {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	var res platform.Result
	t, err := s.Target(ctx, p)
	if err == nil {
		app, ok := t.Platform.(platform.AppPublisher)
		if !ok {
			err = fmt.Errorf("%s can't publish at a set time", t.Platform.Capabilities().Name)
		} else {
			var sess platform.Session
			if sess, _, err = s.o.Sessions.Session(ctx, p.AccountID); err == nil {
				res, err = app.Publish(ctx, sess, t.Publish)
				err = s.o.Sessions.Check(ctx, p.AccountID, err)
			}
		}
	}
	bg := context.WithoutCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, gerr := s.o.Store.Posts().Get(bg, postID); gerr == nil {
		now := s.o.Clock.Now()
		name := "the platform"
		if t.Platform != nil {
			name = t.Platform.Capabilities().Name
		}
		switch {
		case err == nil:
			p.PlatformPostID, p.Permalink, p.RemoteState, p.Error, p.PublishedAt = res.RemoteID, res.Permalink, res.State, "", &now
			msg := "published on " + name
			for _, warn := range res.Warnings {
				msg += ". " + warn
			}
			_ = s.move(bg, &p, Published, ActorSystem, msg)
		case errors.Is(err, context.Canceled):
			_ = s.move(bg, &p, QueuedApp, ActorSystem, "antro stopped before publishing; it will try again on the next start")
		case temporary(err) && p.Attempts < len(s.o.Retries) && now.Sub(*p.ReleaseAt) < appGrace:
			wait := s.o.Retries[p.Attempts]
			p.Attempts++
			next := now.Add(wait)
			p.NextAttemptAt, p.Error = &next, err.Error()
			_ = s.move(bg, &p, QueuedApp, ActorSystem, fmt.Sprintf("publishing failed (%v); trying again %s", err, s.When(next)))
		default:
			p.Error = describe(err, name)
			_ = s.move(bg, &p, Failed, ActorSystem, "publishing failed: "+p.Error)
		}
	}
}

// publishDue marks platform-held posts published once their time passes.
func (w *worker) publishDue(ctx context.Context) {
	s := w.s
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{States: []string{ScheduledPlatform}})
	if err != nil {
		return
	}
	now := s.o.Clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range list {
		if p.ReleaseAt == nil || p.ReleaseAt.After(now) {
			continue
		}
		p.PublishedAt = p.ReleaseAt
		p.RemoteState = str(p.Settings["privacy"], "public")
		_ = s.move(ctx, &p, Published, ActorSystem, "release time reached; the platform made it "+p.RemoteState)
	}
}

func (w *worker) stop(postID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if u, ok := w.running[postID]; ok {
		u.stopped = true
		u.cancel()
	}
}

func (w *worker) upload(ctx context.Context, postID string) {
	s := w.s
	defer w.wg.Done()
	var stopped bool
	defer func() {
		w.mu.Lock()
		if u := w.running[postID]; u != nil {
			u.cancel()
		}
		delete(w.running, postID)
		w.mu.Unlock()
		w.kick() // a slot is free
	}()

	s.mu.Lock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil || p.State != Confirmed {
		s.mu.Unlock()
		return
	}
	t, err := s.Target(ctx, p)
	if err == nil {
		if ps := s.problems(t); platform.HasProblems(ps) {
			err = &Error{Code: "invalid_post", Message: ps[0].Message, Problems: ps}
		}
	}
	if err != nil {
		p.Error = err.Error()
		_ = s.move(ctx, &p, Failed, ActorSystem, "can't upload: "+err.Error())
		s.mu.Unlock()
		return
	}
	if err := s.move(ctx, &p, Uploading, ActorSystem, "upload started"); err != nil {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	pub := t.Platform.(platform.Publisher) // problems() refuses non-publishers
	var res platform.Result
	sess, _, err := s.o.Sessions.Session(ctx, p.AccountID)
	if err == nil {
		res, err = pub.Upload(ctx, sess, t.Publish, func(sent, total int64) {
			w.mu.Lock()
			if u := w.running[postID]; u != nil {
				u.sent, u.total = sent, total
			}
			w.mu.Unlock()
		})
		err = s.o.Sessions.Check(ctx, p.AccountID, err)
	}
	w.mu.Lock()
	if u := w.running[postID]; u != nil {
		stopped = u.stopped
	}
	w.mu.Unlock()

	// Save the outcome even though ctx may be cancelled.
	bg := context.WithoutCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, gerr := s.o.Store.Posts().Get(bg, postID)
	if gerr != nil {
		return
	}
	now := s.o.Clock.Now()
	name := t.Platform.Capabilities().Name
	switch {
	case err == nil:
		p.PlatformPostID, p.Permalink, p.RemoteState, p.Error = res.RemoteID, res.Permalink, res.State, ""
		msg := "uploaded to " + name + ": " + res.State
		for _, warn := range res.Warnings {
			msg += ". " + warn
		}
		if res.Prepared {
			_ = s.move(bg, &p, QueuedApp, ActorSystem, msg+"; antro publishes it "+s.When(*p.ReleaseAt)+". This PC must be on until then")
		} else if res.ReleaseAt != nil {
			p.ReleaseAt = res.ReleaseAt
			_ = s.move(bg, &p, ScheduledPlatform, ActorSystem, msg+"; goes public "+s.When(*res.ReleaseAt))
		} else {
			p.PublishedAt = &now
			_ = s.move(bg, &p, Published, ActorSystem, msg)
		}
	case stopped:
		_ = s.o.Store.UploadSessions().Delete(bg, t.Publish.Key)
		_ = s.move(bg, &p, Cancelled, ActorPerson, "upload cancelled; nothing was published")
	case errors.Is(err, context.Canceled):
		_ = s.move(bg, &p, Confirmed, ActorSystem, "antro stopped during the upload; it continues where it stopped on the next start")
	case temporary(err) && p.Attempts < len(s.o.Retries):
		wait := s.o.Retries[p.Attempts]
		p.Attempts++
		next := now.Add(wait)
		p.NextAttemptAt, p.Error = &next, err.Error()
		_ = s.move(bg, &p, Confirmed, ActorSystem, fmt.Sprintf("upload failed (%v); trying again %s", err, s.When(next)))
	default:
		p.Error = describe(err, name)
		_ = s.move(bg, &p, Failed, ActorSystem, "upload failed: "+p.Error)
	}
}

// temporary reports whether an error is worth retrying by itself: network
// trouble and server-side errors, not refusals.
func temporary(err error) bool {
	if errors.Is(err, platform.ErrReauth) || errors.Is(err, quota.ErrExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	var t interface{ Temporary() bool }
	if errors.As(err, &t) {
		return t.Temporary()
	}
	var ne net.Error
	return errors.As(err, &ne)
}

func describe(err error, platformName string) string {
	switch {
	case errors.Is(err, platform.ErrReauth):
		return "the " + platformName + " account needs to be connected again (Accounts page), then press Retry"
	case errors.Is(err, quota.ErrExceeded):
		return err.Error() + ". Press Retry after the quota resets"
	case errors.Is(err, platform.ErrNotConfigured):
		return "the " + platformName + " app isn't set up (Accounts page, step 1)"
	}
	return err.Error()
}

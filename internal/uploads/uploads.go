// Package uploads runs uploads in the background and reports their progress.
//
// In M1 it backs the "test upload" on the Accounts page, so a scheduled video
// can be proven end to end before M2 adds content items and the post state
// machine. M2's release worker reuses Runner for the actual posts.
package uploads

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Job states.
const (
	Queued    = "queued"
	Uploading = "uploading"
	Done      = "done"
	Failed    = "failed"
)

// Job is one upload.
type Job struct {
	ID        string           `json:"id"`
	AccountID string           `json:"account_id"`
	Platform  string           `json:"platform"`
	Title     string           `json:"title"`
	State     string           `json:"state"`
	Sent      int64            `json:"sent"`
	Total     int64            `json:"total"`
	Result    *platform.Result `json:"result,omitempty"`
	Error     string           `json:"error,omitempty"`
	StartedAt time.Time        `json:"started_at"`
	EndedAt   *time.Time       `json:"ended_at,omitempty"`
}

// Sessions gives authorised sessions (accounts.Service implements it).
type Sessions interface {
	Session(ctx context.Context, accountID string) (platform.Session, store.Account, error)
	Check(ctx context.Context, accountID string, err error) error
}

// Runner runs uploads one at a time per account.
type Runner struct {
	ctx       context.Context
	sessions  Sessions
	platforms *platform.Registry
	store     store.Store
	clock     clock.Clock
	bus       events.Bus
	log       *slog.Logger
	mu        sync.Mutex
	jobs      map[string]*Job
	locks     map[string]*sync.Mutex
	wg        sync.WaitGroup
}

// NewRunner returns a runner whose uploads stop when ctx ends.
func NewRunner(ctx context.Context, s Sessions, reg *platform.Registry, st store.Store, c clock.Clock, bus events.Bus, log *slog.Logger) *Runner {
	return &Runner{ctx: ctx, sessions: s, platforms: reg, store: st, clock: c, bus: bus, log: log, jobs: map[string]*Job{}, locks: map[string]*sync.Mutex{}}
}

// Publisher returns the account's platform publisher.
func (r *Runner) Publisher(ctx context.Context, accountID string) (platform.Publisher, store.Account, error) {
	a, err := r.store.Accounts().Get(ctx, accountID)
	if err != nil {
		return nil, a, err
	}
	p, ok := r.platforms.Get(a.Platform)
	if !ok {
		return nil, a, fmt.Errorf("platform %q is not available", a.Platform)
	}
	pub, ok := p.(platform.Publisher)
	if !ok {
		return nil, a, fmt.Errorf("antro can't publish to %s itself; it's a manual platform", a.Platform)
	}
	return pub, a, nil
}

// ErrInvalid wraps validation problems.
type ErrInvalid struct{ Problems []platform.Problem }

func (e *ErrInvalid) Error() string { return "post is not valid: " + e.Problems[0].Message }

// Start validates p for the account and uploads it in the background.
func (r *Runner) Start(ctx context.Context, accountID string, p platform.Post) (Job, error) {
	pub, a, err := r.Publisher(ctx, accountID)
	if err != nil {
		return Job{}, err
	}
	if ps := cleanPaths(&p); len(ps) > 0 {
		return Job{}, &ErrInvalid{Problems: ps}
	}
	if ps := pub.Validate(ctx, p); platform.HasProblems(ps) {
		return Job{}, &ErrInvalid{Problems: ps}
	}
	if _, _, err := r.sessions.Session(ctx, accountID); err != nil {
		return Job{}, err
	}
	j := &Job{ID: id.New(), AccountID: accountID, Platform: a.Platform, Title: p.Title, State: Queued, StartedAt: r.clock.Now()}
	if p.Key == "" {
		// Same account + same file = same key, so starting the upload again
		// after antro was closed continues the interrupted session.
		p.Key = "upload:" + accountID + ":" + p.MediaPath
	}
	r.mu.Lock()
	r.jobs[j.ID] = j
	lock := r.locks[accountID]
	if lock == nil {
		lock = &sync.Mutex{}
		r.locks[accountID] = lock
	}
	r.mu.Unlock()
	r.wg.Add(1)
	go r.run(j, lock, pub, p)
	return r.snapshot(j), nil
}

func (r *Runner) run(j *Job, lock *sync.Mutex, pub platform.Publisher, p platform.Post) {
	defer r.wg.Done()
	lock.Lock()
	defer lock.Unlock()
	ctx := r.ctx
	r.update(j, func(j *Job) { j.State = Uploading })
	sess, a, err := r.sessions.Session(ctx, j.AccountID)
	var res platform.Result
	if err == nil {
		res, err = pub.Upload(ctx, sess, p, func(sent, total int64) {
			r.update(j, func(j *Job) { j.Sent, j.Total = sent, total })
		})
		err = r.sessions.Check(ctx, j.AccountID, err)
	}
	now := r.clock.Now()
	act := store.Activity{At: now, Actor: "person", ObjectType: "account", ObjectID: j.AccountID}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			err = errors.New("antro stopped during the upload; upload the same file to the same account again and it continues where it stopped")
		}
		r.update(j, func(j *Job) { j.State, j.Error, j.EndedAt = Failed, err.Error(), &now })
		act.Verb, act.Message = "upload_failed", fmt.Sprintf("upload of %q to %s failed: %v", p.Title, a.DisplayName, err)
		r.log.Warn("upload failed", "job", j.ID, "account", j.AccountID, "err", err)
	} else {
		r.update(j, func(j *Job) { j.State, j.Result, j.EndedAt = Done, &res, &now })
		act.Verb, act.ObjectType, act.ObjectID = "uploaded", "remote_post", res.RemoteID
		act.Message = fmt.Sprintf("uploaded %q to %s (%s)", p.Title, a.DisplayName, res.State)
		r.log.Info("uploaded", "job", j.ID, "account", j.AccountID, "remote", res.RemoteID)
	}
	_ = r.store.Activity().Add(context.Background(), act)
	r.bus.Publish(events.Event{Type: "upload." + r.Get(j.ID).State, At: now, Actor: "system", Data: j.ID})
}

func (r *Runner) update(j *Job, f func(*Job)) {
	r.mu.Lock()
	f(j)
	r.mu.Unlock()
}

func (r *Runner) snapshot(j *Job) Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := *j
	return c
}

// Get returns a job by id (zero Job if unknown).
func (r *Runner) Get(id string) Job {
	r.mu.Lock()
	j, ok := r.jobs[id]
	r.mu.Unlock()
	if !ok {
		return Job{}
	}
	return r.snapshot(j)
}

// List returns jobs, newest first.
func (r *Runner) List() []Job {
	r.mu.Lock()
	out := make([]Job, 0, len(r.jobs))
	for _, j := range r.jobs {
		out = append(out, *j)
	}
	r.mu.Unlock()
	sort.Slice(out, func(a, b int) bool { return out[a].StartedAt.After(out[b].StartedAt) })
	return out
}

// Wait blocks until running uploads have stopped (after ctx ends) or d passes.
func (r *Runner) Wait(d time.Duration) {
	c := make(chan struct{})
	go func() { r.wg.Wait(); close(c) }()
	select {
	case <-c:
	case <-time.After(d):
	}
}

// ResumeStore adapts store.UploadSessionRepo to platform.ResumeStore.
type ResumeStore struct {
	Repo     store.UploadSessionRepo
	Platform string
	Log      *slog.Logger
}

func (s ResumeStore) Load(ctx context.Context, key string) (string, bool) {
	v, err := s.Repo.Get(ctx, key)
	return v, err == nil
}

func (s ResumeStore) Save(ctx context.Context, key, state string) {
	if err := s.Repo.Put(ctx, key, s.Platform, state); err != nil && s.Log != nil {
		s.Log.Warn("saving upload session", "key", key, "err", err)
	}
}

func (s ResumeStore) Clear(ctx context.Context, key string) { _ = s.Repo.Delete(ctx, key) }

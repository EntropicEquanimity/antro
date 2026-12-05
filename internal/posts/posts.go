package posts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/events"
	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// Sessions gives authorised platform sessions (accounts.Service implements it).
type Sessions interface {
	Session(ctx context.Context, accountID string) (platform.Session, store.Account, error)
	// Check turns a platform error into ErrReauth handling (marks the account).
	Check(ctx context.Context, accountID string, err error) error
}

// Options configure the service.
type Options struct {
	Store     store.Store
	Platforms *platform.Registry
	Sessions  Sessions
	Clock     clock.Clock
	Bus       events.Bus
	Log       *slog.Logger
	Location  *time.Location // the person's time zone, for plans and messages
	// Notify tells the person something needs them now (a Windows toast). May be nil.
	Notify func(Notice)
	Rules  RuleSource // release rules for agent submissions; nil = every submission waits for the person
	// PerPlatform and Total cap simultaneous uploads (docs/SPEC.md §8).
	PerPlatform, Total int
	// Retries are the waits before automatic retries of a network or server
	// error. Default 1, 5 and 15 minutes.
	Retries []time.Duration
}

// Service runs the post lifecycle.
type Service struct {
	o    Options
	mu   sync.Mutex // serialises state changes
	work *worker
}

// New returns the service. Start the release worker with Run.
func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Location == nil {
		o.Location = time.UTC
	}
	if o.Bus == nil {
		o.Bus = events.NewMemory()
	}
	if o.PerPlatform <= 0 {
		o.PerPlatform = 1
	}
	if o.Total <= 0 {
		o.Total = 2
	}
	if o.Retries == nil {
		o.Retries = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}
	}
	s := &Service{o: o}
	s.work = newWorker(s)
	return s
}

// Error is a refusal the person can act on (wrong state, bad input).
type Error struct {
	Code, Message string
	Problems      []platform.Problem
}

func (e *Error) Error() string { return e.Message }

func refuse(code, format string, a ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

// DraftFields is the editable part of a post.
type DraftFields struct {
	Rationale *string        // an agent's reason for the post, shown to the person
	Title     *string        // nil = unchanged; "" = use the item's title
	Caption   *string        // nil = unchanged; "" = use the item's description
	Settings  map[string]any // merged into the post's settings; a nil value removes a key
	ReleaseAt **time.Time    // nil = unchanged; pointer to nil = release on Confirm
}

// Create adds a draft post of item for an account. Platform field defaults
// are filled in, except required ones, which someone must choose.
func (s *Service) Create(ctx context.Context, itemID, accountID string, f DraftFields, actor string) (store.Post, error) {
	item, err := s.o.Store.Content().Get(ctx, itemID)
	if err != nil {
		return store.Post{}, err
	}
	if IsAgent(actor) && item.CreatedBy == ActorPerson {
		return store.Post{}, refuse("person_item", "This item was made by the person; agents can't add posts to it.")
	}
	acct, err := s.o.Store.Accounts().Get(ctx, accountID)
	if err != nil {
		return store.Post{}, fmt.Errorf("account %s: %w", accountID, err)
	}
	pl, ok := s.o.Platforms.Get(acct.Platform)
	if !ok {
		return store.Post{}, refuse("unknown_platform", "antro has no %s module.", acct.Platform)
	}
	caps := pl.Capabilities()
	if _, ok := caps.Formats[platform.Format(item.Kind)]; !ok {
		return store.Post{}, refuse("format_not_supported", "%s can't take a %s.", caps.Name, kindLabel(item.Kind))
	}
	existing, err := s.o.Store.Posts().List(ctx, store.PostFilter{ItemID: itemID, AccountID: accountID})
	if err != nil {
		return store.Post{}, err
	}
	if len(existing) > 0 {
		return existing[0], refuse("duplicate_post", "This item already has a post for %s.", acct.DisplayName)
	}
	now := s.o.Clock.Now()
	p := store.Post{ID: id.New(), ItemID: itemID, AccountID: accountID, State: Draft, ScheduleMode: ModeNow,
		Settings: map[string]any{}, CreatedBy: actor, CreatedAt: now, UpdatedAt: now}
	for _, fs := range caps.Fields {
		if fs.Default != nil && !fs.Required {
			p.Settings[fs.Key] = fs.Default
		}
	}
	apply(&p, f, caps.Hold)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.o.Store.Posts().Create(ctx, p); err != nil {
		return store.Post{}, err
	}
	s.event(ctx, p, "", Draft, actor, "added "+acct.DisplayName+" as a target")
	return p, nil
}

func apply(p *store.Post, f DraftFields, hold platform.Hold) {
	if f.Title != nil {
		p.Title = strings.TrimSpace(*f.Title)
	}
	if f.Caption != nil {
		p.Caption = *f.Caption
	}
	if f.Rationale != nil {
		p.Rationale = strings.TrimSpace(*f.Rationale)
	}
	if p.Settings == nil {
		p.Settings = map[string]any{}
	}
	for k, v := range f.Settings {
		if v == nil {
			delete(p.Settings, k)
		} else {
			p.Settings[k] = v
		}
	}
	if f.ReleaseAt != nil {
		p.ReleaseAt = *f.ReleaseAt
	}
	p.ScheduleMode = scheduleMode(p.ReleaseAt, hold)
}

func scheduleMode(rel *time.Time, hold platform.Hold) string {
	if rel == nil {
		return ModeNow
	}
	switch hold {
	case platform.HoldApp:
		return ModeApp
	case platform.HoldManual:
		return ModeManual
	}
	return ModePlatform
}

// Update edits a post. Before upload anything can change. Once the platform
// holds the post the change is saved here and the person applies it with
// Push.
func (s *Service) Update(ctx context.Context, postID string, f DraftFields, actor string) (store.Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return p, err
	}
	switch {
	case IsAgent(actor) && p.CreatedBy == ActorPerson:
		return p, refuse("person_post", "This post was made by the person; agents can read it but not change it.")
	case IsAgent(actor) && !AgentEditable(p.State):
		return p, refuse("not_editable", "A post that is %s can't be changed by an agent. Withdraw it first if it is waiting for approval.", strings.ToLower(Labels[p.State]))
	case Editable(p.State):
	case p.State == ScheduledPlatform || p.State == Published:
		if f.ReleaseAt != nil && p.State == Published {
			return p, refuse("already_published", "This post is already live, so its release time can't change.")
		}
	default:
		return p, refuse("not_editable", "A post that is %s can't be edited right now.", strings.ToLower(Labels[p.State]))
	}
	hold := platform.HoldPlatform
	if a, err := s.o.Store.Accounts().Get(ctx, p.AccountID); err == nil {
		if pl, ok := s.o.Platforms.Get(a.Platform); ok {
			hold = pl.Capabilities().Hold
		}
	}
	apply(&p, f, hold)
	p.UpdatedAt = s.o.Clock.Now()
	if err := s.o.Store.Posts().Update(ctx, p); err != nil {
		return p, err
	}
	s.o.Bus.Publish(events.Event{Type: "post.updated", At: p.UpdatedAt, Actor: actor, Data: p.ID})
	return p, nil
}

// Delete removes a post that never reached a platform.
func (s *Service) Delete(ctx context.Context, postID, actor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return err
	}
	if IsAgent(actor) && (p.CreatedBy == ActorPerson || !AgentEditable(p.State)) {
		return refuse("not_removable", "Agents can only remove their own drafts.")
	}
	if p.State != Draft && p.State != Cancelled && p.State != Failed && p.State != Vetoed || p.PlatformPostID != "" {
		return refuse("not_removable", "Only drafts that were never uploaded can be removed. Cancel it instead.")
	}
	if err := s.o.Store.Posts().Delete(ctx, postID); err != nil {
		return err
	}
	s.o.Bus.Publish(events.Event{Type: "post.deleted", At: s.o.Clock.Now(), Actor: actor, Data: postID})
	return nil
}

// Target is everything needed to send a post to its platform.
type Target struct {
	Post     store.Post
	Item     store.ContentItem
	Account  store.Account
	Platform platform.Platform
	Publish  platform.Post
}

// Target builds the platform's view of a post from the item, its media and
// the post's own fields.
func (s *Service) Target(ctx context.Context, p store.Post) (Target, error) {
	t := Target{Post: p}
	var err error
	if t.Item, err = s.o.Store.Content().Get(ctx, p.ItemID); err != nil {
		return t, err
	}
	if t.Account, err = s.o.Store.Accounts().Get(ctx, p.AccountID); err != nil {
		return t, err
	}
	pl, ok := s.o.Platforms.Get(t.Account.Platform)
	if !ok {
		return t, refuse("unknown_platform", "antro has no %s module.", t.Account.Platform)
	}
	t.Platform = pl
	media, err := s.o.Store.Media().ListByItem(ctx, p.ItemID)
	if err != nil {
		return t, err
	}
	pp := platform.Post{Key: "post:" + p.ID, Format: platform.Format(t.Item.Kind), Title: t.Item.Title, Description: t.Item.Description,
		Tags: t.Item.Tags, ReleaseAt: p.ReleaseAt, Fields: map[string]any{}, RemoteID: p.PlatformPostID}
	if p.Title != "" {
		pp.Title = p.Title
	}
	if p.Caption != "" {
		pp.Description = p.Caption
	}
	for k, v := range p.Settings {
		pp.Fields[k] = v
	}
	for _, m := range media {
		switch m.Role {
		case store.RoleMain:
			if pp.MediaPath == "" {
				pp.MediaPath = m.Path
				pp.Main = mediaFile(m)
			}
		case store.RoleThumbnail:
			pp.Thumbnail = m.Path
		case store.RoleSlide:
			pp.Slides = append(pp.Slides, mediaFile(m))
		}
	}
	if pp.Format == platform.Carousel && len(pp.Slides) == 0 && pp.MediaPath != "" {
		pp.Slides = []platform.MediaFile{pp.Main} // a single image post
	}
	t.Publish = pp
	return t, nil
}

func mediaFile(m store.Media) platform.MediaFile {
	return platform.MediaFile{Path: m.Path, Video: strings.HasPrefix(m.Mime, "video/"), Width: m.Width, Height: m.Height, DurationMS: m.DurationMS, Bytes: m.Bytes}
}

// Problems lists what stops a post from being released, from antro's own
// checks and the platform's.
func (s *Service) Problems(ctx context.Context, p store.Post) ([]platform.Problem, error) {
	t, err := s.Target(ctx, p)
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) {
			return []platform.Problem{{Field: "account", Message: pe.Message, Blocking: true}}, nil
		}
		return nil, err
	}
	return s.problems(t), nil
}

func (s *Service) problems(t Target) []platform.Problem {
	var ps []platform.Problem
	bad := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg, Blocking: true}) }
	switch t.Account.Status {
	case store.StatusConnected:
	case store.StatusNeedsReauth:
		bad("account", t.Account.DisplayName+" needs to be connected again (Accounts page).")
	default:
		bad("account", t.Account.DisplayName+" is not connected.")
	}
	caps := t.Platform.Capabilities()
	if _, ok := caps.Formats[t.Publish.Format]; !ok {
		bad("format", fmt.Sprintf("%s can't take a %s.", caps.Name, kindLabel(string(t.Publish.Format))))
	}
	if t.Publish.MediaPath == "" && len(t.Publish.Slides) == 0 {
		bad("media", "Add the video file (or images for a carousel) first.")
	}
	// An app-held post may be a little late (a short stall); longer is "Missed".
	slack := time.Minute
	if caps.Hold == platform.HoldApp {
		slack = -appGrace
	}
	if t.Post.ReleaseAt != nil && !Uploaded(t.Post.State) && t.Post.State != QueuedApp && t.Post.State != AwaitingManual && t.Post.State != Logged && !t.Post.ReleaseAt.After(s.o.Clock.Now().Add(slack)) {
		bad("release_at", "The release time has passed. Pick a new time, or clear it to release on Confirm.")
	}
	if t.Publish.MediaPath == "" && len(t.Publish.Slides) == 0 {
		return ps
	}
	if mh, ok := t.Platform.(platform.ManualHelper); ok {
		return append(ps, mh.ValidateManual(t.Publish)...)
	}
	pub, ok := t.Platform.(platform.Publisher)
	if !ok {
		bad("account", caps.Name+" can't be posted to by antro or by hand yet.")
		return ps
	}
	return append(ps, pub.Validate(context.Background(), t.Publish)...)
}

// ConfirmResult says what Confirm did with one post.
type ConfirmResult struct {
	PostID   string             `json:"post_id"`
	State    string             `json:"state"`
	Plan     string             `json:"plan,omitempty"`
	Problems []platform.Problem `json:"problems,omitempty"`
}

// Confirm releases draft posts of an item: each one without blocking
// problems becomes confirmed and the worker uploads it. Only a person may
// confirm (the HTTP layer enforces it). postIDs empty = every draft.
func (s *Service) Confirm(ctx context.Context, itemID string, postIDs []string, actor string) ([]ConfirmResult, error) {
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{ItemID: itemID})
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, id := range postIDs {
		want[id] = true
	}
	var out []ConfirmResult
	s.mu.Lock()
	for _, p := range list {
		if len(want) > 0 && !want[p.ID] {
			continue
		}
		if p.State != Draft {
			if want[p.ID] {
				out = append(out, ConfirmResult{PostID: p.ID, State: p.State,
					Problems: []platform.Problem{{Message: "Only drafts can be confirmed; this one is " + strings.ToLower(Labels[p.State]) + ".", Blocking: true}}})
			}
			continue
		}
		t, err := s.Target(ctx, p)
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		r := ConfirmResult{PostID: p.ID, Plan: s.Plan(t)}
		if r.Problems = s.problems(t); platform.HasProblems(r.Problems) {
			r.State = p.State
			out = append(out, r)
			continue
		}
		now := s.o.Clock.Now()
		p.ConfirmedAt, p.ConfirmedBy, p.Error, p.Attempts, p.NextAttemptAt = &now, actor, "", 0, nil
		if err := s.move(ctx, &p, Confirmed, actor, "confirmed: "+r.Plan); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		r.State = p.State
		out = append(out, r)
	}
	s.mu.Unlock()
	s.work.kick()
	return out, nil
}

// Plan says in words what happens to a post on Confirm.
func (s *Service) Plan(t Target) string {
	caps := t.Platform.Capabilities()
	name := caps.Name + " · " + t.Account.DisplayName
	if caps.Hold == platform.HoldManual {
		if t.Post.ReleaseAt == nil {
			return "Prepare the " + caps.Name + " kit for " + t.Account.DisplayName + " now and remind you to post it by hand."
		}
		return "Prepare the " + caps.Name + " kit for " + t.Account.DisplayName + " and remind you to post it by hand at " + s.When(*t.Post.ReleaseAt) + ". antro must be running then to remind you."
	}
	if t.Post.ReleaseAt == nil {
		return "Upload to " + name + " now and release it right away (" + str(t.Publish.Fields["privacy"], "public") + ")."
	}
	when := s.When(*t.Post.ReleaseAt)
	switch caps.Hold {
	case platform.HoldPlatform:
		return "Upload to " + name + " now as private; " + caps.Name + " makes it public at " + when + ", even if this PC is off."
	case platform.HoldApp:
		lead := 30 * time.Minute
		if ap, ok := t.Platform.(platform.AppPublisher); ok {
			lead = ap.PrepareLead()
		}
		return fmt.Sprintf("Prepare the post on %s about %d minutes before %s and publish it at that time. This PC must be on from then until it is published.", name, int(lead.Minutes()), when)
	}
	return "Remind you to post on " + name + " at " + when + "."
}

// When formats a time for the person: "Sat 12 Dec 20:00 (Asia/Taipei)".
func (s *Service) When(t time.Time) string {
	return t.In(s.o.Location).Format("Mon 2 Jan 15:04") + " (" + s.o.Location.String() + ")"
}

// Cancel stops a post. A video the platform holds for a later release is set
// back to private with no release time; antro never deletes a video.
func (s *Service) Cancel(ctx context.Context, postID, actor string) (store.Post, error) {
	var cancelDeleted bool
	s.mu.Lock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		s.mu.Unlock()
		return p, err
	}
	switch p.State {
	case Uploading:
		s.mu.Unlock()
		s.work.stop(postID) // the worker moves it to cancelled when the upload ends
		return s.waitState(ctx, postID, Cancelled)
	case ScheduledPlatform, QueuedApp:
		s.mu.Unlock()
		t, err := s.Target(ctx, p)
		if err != nil {
			return p, err
		}
		if pub, ok := t.Platform.(platform.Publisher); ok {
			sess, _, err := s.o.Sessions.Session(ctx, p.AccountID)
			if err == nil {
				err = s.o.Sessions.Check(ctx, p.AccountID, pub.CancelScheduled(ctx, sess, t.Publish))
			}
			if err != nil {
				return p, fmt.Errorf("couldn't cancel on %s: %w", t.Platform.Capabilities().Name, err)
			}
		}
		s.mu.Lock()
		p, _ = s.o.Store.Posts().Get(ctx, postID)
		p.RemoteState = "private, release cancelled"
		if p.State == QueuedApp {
			p.RemoteState = "cancelled before publishing"
		}
		if t.Platform.Capabilities().CancelDeletes {
			p.RemoteState = "removed from the platform"
		}
		cancelDeleted = t.Platform.Capabilities().CancelDeletes
	}
	defer s.mu.Unlock()
	if !CanMove(p.State, Cancelled) {
		return p, refuse("not_cancellable", "A post that is %s can't be cancelled.", strings.ToLower(Labels[p.State]))
	}
	msg := "cancelled"
	switch {
	case cancelDeleted:
		msg = "cancelled; the scheduled post was removed from the platform"
	case p.State == QueuedApp:
		msg = "cancelled; nothing was published"
	case p.PlatformPostID != "":
		msg = "cancelled; the video stays on the channel as private"
	}
	return p, s.move(ctx, &p, Cancelled, actor, msg)
}

func (s *Service) waitState(ctx context.Context, postID, state string) (store.Post, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		p, err := s.o.Store.Posts().Get(ctx, postID)
		if err != nil || p.State == state || time.Now().After(deadline) {
			return p, err
		}
		select {
		case <-ctx.Done():
			return p, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Retry sends a failed post to the worker again.
func (s *Service) Retry(ctx context.Context, postID, actor string) (store.Post, error) {
	s.mu.Lock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		s.mu.Unlock()
		return p, err
	}
	if p.State != Failed && p.State != Missed {
		s.mu.Unlock()
		return p, refuse("not_failed", "Only failed or missed posts can be retried.")
	}
	if p.State == Missed { // "Publish now": the old release time is gone
		p.ReleaseAt, p.ScheduleMode = nil, ModeNow
	}
	t, err := s.Target(ctx, p)
	if err != nil {
		s.mu.Unlock()
		return p, err
	}
	if ps := s.problems(t); platform.HasProblems(ps) {
		s.mu.Unlock()
		return p, &Error{Code: "invalid_post", Message: ps[0].Message, Problems: ps}
	}
	p.Error, p.Attempts, p.NextAttemptAt = "", 0, nil
	if p.ConfirmedAt == nil {
		now := s.o.Clock.Now()
		p.ConfirmedAt, p.ConfirmedBy = &now, actor
	}
	err = s.move(ctx, &p, Confirmed, actor, "retry")
	s.mu.Unlock()
	s.work.kick()
	return p, err
}

// Unconfirm takes a confirmed or failed post back to draft (before upload).
func (s *Service) Unconfirm(ctx context.Context, postID, actor string) (store.Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return p, err
	}
	if p.PlatformPostID != "" || !CanMove(p.State, Draft) {
		return p, refuse("not_unconfirmable", "Only posts that haven't been uploaded can go back to draft.")
	}
	p.ConfirmedAt, p.ConfirmedBy, p.Error, p.NextAttemptAt = nil, "", "", nil
	return p, s.move(ctx, &p, Draft, actor, "back to draft")
}

// Push applies a changed title, description, release time or settings to a
// post the platform already holds.
func (s *Service) Push(ctx context.Context, postID, actor string) (store.Post, error) {
	p, err := s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return p, err
	}
	if !Uploaded(p.State) || p.PlatformPostID == "" {
		return p, refuse("not_uploaded", "Changes to a post that isn't uploaded yet are used when it uploads.")
	}
	t, err := s.Target(ctx, p)
	if err != nil {
		return p, err
	}
	pub, ok := t.Platform.(platform.Publisher)
	if !ok {
		return p, refuse("manual_platform", "antro can't edit posts on %s.", t.Platform.Capabilities().Name)
	}
	if ps := pub.Validate(ctx, t.Publish); platform.HasProblems(ps) {
		return p, &Error{Code: "invalid_post", Message: ps[0].Message, Problems: ps}
	}
	sess, _, err := s.o.Sessions.Session(ctx, p.AccountID)
	if err == nil {
		err = s.o.Sessions.Check(ctx, p.AccountID, pub.UpdateScheduled(ctx, sess, t.Publish))
	}
	if err != nil {
		return p, fmt.Errorf("couldn't update on %s: %w", t.Platform.Capabilities().Name, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err = s.o.Store.Posts().Get(ctx, postID)
	if err != nil {
		return p, err
	}
	now := s.o.Clock.Now()
	if p.State == ScheduledPlatform && p.ReleaseAt == nil {
		// Cleared release time on a scheduled video: YouTube now holds it at its privacy.
		p.PublishedAt = &now
		p.RemoteState = str(p.Settings["privacy"], "public")
		return p, s.move(ctx, &p, Published, actor, "applied changes; released now")
	}
	p.UpdatedAt = now
	if err := s.o.Store.Posts().Update(ctx, p); err != nil {
		return p, err
	}
	s.event(ctx, p, p.State, p.State, actor, "applied changes on "+t.Platform.Capabilities().Name)
	return p, nil
}

// move changes a post's state and records it. Callers hold s.mu.
func (s *Service) move(ctx context.Context, p *store.Post, to, actor, msg string) error {
	from := p.State
	if from != to && !CanMove(from, to) {
		return refuse("bad_transition", "A post can't go from %s to %s.", Labels[from], Labels[to])
	}
	p.State = to
	p.UpdatedAt = s.o.Clock.Now()
	if err := s.o.Store.Posts().Update(ctx, *p); err != nil {
		return err
	}
	s.event(ctx, *p, from, to, actor, msg)
	return nil
}

func (s *Service) event(ctx context.Context, p store.Post, from, to, actor, msg string) {
	now := s.o.Clock.Now()
	if err := s.o.Store.PostEvents().Add(ctx, store.PostEvent{PostID: p.ID, At: now, FromState: from, State: to, Actor: actor, Message: msg}); err != nil {
		s.o.Log.Warn("post event", "post", p.ID, "err", err)
	}
	if from != to {
		_ = s.o.Store.Activity().Add(ctx, store.Activity{At: now, Actor: actor, Verb: "post_" + to, ObjectType: "post", ObjectID: p.ID, Message: msg})
	}
	s.o.Bus.Publish(events.Event{Type: "post." + to, At: now, Actor: actor, Data: p.ID})
}

// Events returns a post's timeline.
func (s *Service) Events(ctx context.Context, postID string) ([]store.PostEvent, error) {
	return s.o.Store.PostEvents().List(ctx, postID)
}

func kindLabel(k string) string {
	switch k {
	case string(platform.Long):
		return "long video"
	case string(platform.Short):
		return "Short"
	case string(platform.Carousel):
		return "carousel"
	}
	return k
}

func str(v any, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

// Package posts owns the post lifecycle (docs/SPEC.md §5): drafts, Confirm,
// the release worker that uploads confirmed posts, cancel and retry. A post is
// one content item going to one account.
//
// It depends on store and platform interfaces only; it never imports a
// platform module, the database driver or the HTTP layer.
package posts

// Post states (docs/SPEC.md §5.1). The agent states (awaiting_approval,
// veto_window, vetoed) arrive with M6; app-held states with M3, manual states with M4.
const (
	Draft             = "draft"
	AwaitingApproval  = "awaiting_approval"
	VetoWindow        = "veto_window"
	Vetoed            = "vetoed"
	Confirmed         = "confirmed"
	Uploading         = "uploading"
	ScheduledPlatform = "scheduled_platform"
	QueuedApp         = "queued_app"
	Publishing        = "publishing"
	Published         = "published"
	AwaitingManual    = "awaiting_manual"
	Logged            = "logged"
	Failed            = "failed"
	Cancelled         = "cancelled"
	Missed            = "missed" // an app-held release time passed while antro was not running (§5.2)
)

// Schedule modes: who releases the post.
const (
	ModeNow      = "now"      // upload and release on Confirm
	ModePlatform = "platform" // the platform holds the release time
	ModeApp      = "app"      // antro publishes at the release time (M3)
	ModeManual   = "manual"   // the person posts by hand (M4)
)

// Actors.
const (
	ActorPerson = "person"
	ActorSystem = "system"
	ActorRule   = "rule"
)

// IsAgent reports whether an actor is an agent ("agent:<name>").
func IsAgent(actor string) bool { return len(actor) > 6 && actor[:6] == "agent:" }

// transitions lists the allowed moves. Every move writes a post_event.
var transitions = map[string][]string{
	Draft:             {Confirmed, AwaitingApproval, VetoWindow, Cancelled},
	AwaitingApproval:  {Confirmed, Vetoed, Draft, Cancelled},
	VetoWindow:        {Confirmed, Vetoed, Draft, AwaitingApproval, Cancelled},
	Vetoed:            {Draft, AwaitingApproval, VetoWindow, Cancelled},
	Confirmed:         {Uploading, AwaitingManual, Draft, Cancelled, Failed, Missed},
	Uploading:         {ScheduledPlatform, QueuedApp, Published, Failed, Confirmed, Cancelled},
	ScheduledPlatform: {Published, Cancelled, Failed},
	QueuedApp:         {Publishing, Missed, Cancelled, Failed},
	Publishing:        {Published, QueuedApp, Failed},
	AwaitingManual:    {Logged, Draft, Cancelled},
	Logged:            {AwaitingManual},
	Missed:            {Confirmed, Draft, Cancelled},
	Failed:            {Confirmed, Draft, Cancelled},
	Cancelled:         {Draft},
}

// CanMove reports whether a post may go from one state to another.
func CanMove(from, to string) bool {
	for _, s := range transitions[from] {
		if s == to {
			return true
		}
	}
	return false
}

// Labels are the person-facing state names.
var Labels = map[string]string{
	Draft:             "Draft",
	AwaitingApproval:  "Awaiting approval",
	VetoWindow:        "Veto window",
	Vetoed:            "Vetoed",
	Confirmed:         "Waiting to upload",
	Uploading:         "Uploading",
	ScheduledPlatform: "Scheduled",
	QueuedApp:         "Queued",
	Publishing:        "Publishing",
	Published:         "Published",
	AwaitingManual:    "Post by hand",
	Logged:            "Posted by hand",
	Failed:            "Failed",
	Cancelled:         "Cancelled",
	Missed:            "Missed",
}

// Editable reports whether the person can change a post's fields freely
// (nothing has reached the platform yet). Editing a submitted post by hand
// keeps its state and veto timer (§5.3).
func Editable(state string) bool {
	switch state {
	case Draft, Confirmed, Failed, Cancelled, AwaitingApproval, VetoWindow, Vetoed, Missed, AwaitingManual:
		return true
	}
	return false
}

// AgentEditable reports whether an agent may change a post: only before it
// is submitted, or after a veto. To change a submitted post, withdraw it.
func AgentEditable(state string) bool { return state == Draft || state == Vetoed }

// Submitted reports whether a post waits for the person or a veto window.
func Submitted(state string) bool { return state == AwaitingApproval || state == VetoWindow }

// Uploaded reports whether the platform holds the post.
func Uploaded(state string) bool {
	return state == ScheduledPlatform || state == Published
}

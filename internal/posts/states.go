// Package posts owns the post lifecycle (docs/SPEC.md §5): drafts, Confirm,
// the release worker that uploads confirmed posts, cancel and retry. A post is
// one content item going to one account.
//
// It depends on store and platform interfaces only; it never imports a
// platform module, the database driver or the HTTP layer.
package posts

// Post states (docs/SPEC.md §5.1). The agent states (awaiting_approval,
// veto_window, vetoed) arrive with M6; app-held and manual states with M3/M4.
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
)

// transitions lists the allowed moves. Every move writes a post_event.
var transitions = map[string][]string{
	Draft:             {Confirmed, Cancelled},
	Confirmed:         {Uploading, Draft, Cancelled, Failed},
	Uploading:         {ScheduledPlatform, Published, Failed, Confirmed, Cancelled},
	ScheduledPlatform: {Published, Cancelled, Failed},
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
}

// Editable reports whether a post's fields can change freely (nothing has
// reached the platform yet).
func Editable(state string) bool {
	return state == Draft || state == Confirmed || state == Failed || state == Cancelled
}

// Uploaded reports whether the platform holds the post.
func Uploaded(state string) bool {
	return state == ScheduledPlatform || state == Published
}

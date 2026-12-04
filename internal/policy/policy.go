// Package policy decides what happens when an agent submits a post
// (docs/SPEC.md §5.3). It is pure logic: callers load the rule, guardrails
// and counts, and act on the Decision.
//
// The decision is a chain of steps. Each step can settle the outcome or
// leave it to the next, so a guardrail is added or removed by editing Chain.
package policy

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Rule modes.
const (
	Ask  = "ask"  // the person approves every submission
	Auto = "auto" // approves itself after the veto window unless the person vetoes
	Off  = "off"  // agents can't submit for this account
)

// Outcomes.
const (
	AwaitApproval = "awaiting_approval"
	VetoWindow    = "veto_window"
	Refused       = "refused"
)

// Rule is the release rule that applies to one account.
type Rule struct {
	Mode      string
	VetoHours float64
	DailyCap  int
	Scope     string // where it came from: brand:<id> or account:<id>
}

// Guardrails apply on top of every rule.
type Guardrails struct {
	Paused       bool
	PausedAt     *time.Time
	MinVetoHours float64 // a veto window is never shorter than this
	QuietHours   string  // "23:00-08:00" in the person's zone; "" = none
}

// DefaultGuardrails are the starting values (SPEC Q9).
func DefaultGuardrails() Guardrails { return Guardrails{MinVetoHours: 1} }

// Input is everything a decision needs.
type Input struct {
	Now       time.Time
	Location  *time.Location
	ReleaseAt *time.Time // nil = release when approved
	Rule      Rule
	Guard     Guardrails
	Problems  []string // blocking validation problems
	// AutoThatDay counts this account's agent posts already auto-approved,
	// or waiting in a veto window, on the local day the new one would
	// auto-approve. Callers fill it with CountDay.
	AutoThatDay func(day time.Time) int
}

// Decision is what happens to the submission.
type Decision struct {
	Outcome       string
	Code          string // for refusals: agents_off, agents_paused
	AutoApproveAt *time.Time
	Reasons       []string // why it waits for the person, in plain words
}

// Step looks at the input and the decision so far; done stops the chain.
type Step func(in Input, d *Decision) (done bool)

// Chain is the order of checks. Edit it to add or drop a guardrail.
var Chain = []Step{offStep, pausedStep, askStep, windowStep, problemsStep, minWindowStep, quietStep, capStep}

// Decide runs the chain.
func Decide(in Input) Decision {
	if in.Location == nil {
		in.Location = time.UTC
	}
	d := Decision{Outcome: AwaitApproval}
	for _, s := range Chain {
		if s(in, &d) {
			break
		}
	}
	if d.Outcome != VetoWindow {
		d.AutoApproveAt = nil
	}
	return d
}

func offStep(in Input, d *Decision) bool {
	if in.Rule.Mode == Off {
		d.Outcome, d.Code = Refused, "agents_off"
		d.Reasons = []string{"Agents are off for this account; the person releases it by hand."}
		return true
	}
	return false
}

func pausedStep(in Input, d *Decision) bool {
	if in.Guard.Paused {
		d.Outcome, d.Code = Refused, "agents_paused"
		d.Reasons = []string{"All agents are paused."}
		return true
	}
	return false
}

func askStep(in Input, d *Decision) bool {
	if in.Rule.Mode != Auto {
		d.Outcome = AwaitApproval
		d.Reasons = append(d.Reasons, "The rule for this account is Ask me.")
		return true
	}
	return false
}

func windowStep(in Input, d *Decision) bool {
	veto := time.Duration(in.Rule.VetoHours * float64(time.Hour))
	at := in.Now.Add(veto)
	if in.ReleaseAt != nil {
		at = in.ReleaseAt.Add(-veto)
	}
	d.Outcome, d.AutoApproveAt = VetoWindow, &at
	return false
}

func problemsStep(in Input, d *Decision) bool {
	if len(in.Problems) > 0 {
		d.Outcome = AwaitApproval
		d.Reasons = append(d.Reasons, "It has problems to fix first: "+strings.Join(in.Problems, " "))
		return true
	}
	return false
}

func minWindowStep(in Input, d *Decision) bool {
	min := time.Duration(in.Guard.MinVetoHours * float64(time.Hour))
	if d.AutoApproveAt.Sub(in.Now) < min {
		d.Outcome = AwaitApproval
		d.Reasons = append(d.Reasons, fmt.Sprintf("The release is too close for a veto window of at least %s.", Hours(in.Guard.MinVetoHours)))
		return true
	}
	return false
}

func quietStep(in Input, d *Decision) bool {
	if InQuietHours(in.Guard.QuietHours, d.AutoApproveAt.In(in.Location)) {
		d.Outcome = AwaitApproval
		d.Reasons = append(d.Reasons, "It would auto-approve during quiet hours ("+in.Guard.QuietHours+").")
		return true
	}
	return false
}

func capStep(in Input, d *Decision) bool {
	if in.Rule.DailyCap <= 0 || in.AutoThatDay == nil {
		return false
	}
	if n := in.AutoThatDay(d.AutoApproveAt.In(in.Location)); n >= in.Rule.DailyCap {
		d.Outcome = AwaitApproval
		d.Reasons = append(d.Reasons, fmt.Sprintf("This account already has %d agent posts releasing by themselves that day (the cap is %d).", n, in.Rule.DailyCap))
		return true
	}
	return false
}

// CanAutoApprove is checked again when a veto window ends: the post may have
// gained problems, or it may now be quiet hours. ok=false sends it to the
// person with the reason.
func CanAutoApprove(now time.Time, loc *time.Location, g Guardrails, problems []string) (ok bool, reason string) {
	if loc == nil {
		loc = time.UTC
	}
	switch {
	case g.Paused:
		return false, "" // timers stop while paused; not a reason to move it
	case len(problems) > 0:
		return false, "Its veto window ended, but it has problems to fix first: " + strings.Join(problems, " ")
	case InQuietHours(g.QuietHours, now.In(loc)):
		return false, "Its veto window ended during quiet hours (" + g.QuietHours + ")."
	}
	return true, ""
}

// InQuietHours reports whether t (already in the person's zone) falls in a
// "HH:MM-HH:MM" range; ranges may cross midnight.
func InQuietHours(spec string, t time.Time) bool {
	from, to, ok := ParseQuiet(spec)
	if !ok {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if from <= to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

// ParseQuiet reads "23:00-08:00" into minutes after midnight.
func ParseQuiet(spec string) (from, to int, ok bool) {
	a, b, found := strings.Cut(strings.ReplaceAll(spec, " ", ""), "-")
	if !found {
		return 0, 0, false
	}
	f, ok1 := hm(a)
	t, ok2 := hm(b)
	return f, t, ok1 && ok2 && f != t
}

func hm(s string) (int, bool) {
	h, m, ok := strings.Cut(s, ":")
	if !ok {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// Hours formats 1.5 as "1 h 30 min".
func Hours(h float64) string {
	d := time.Duration(h * float64(time.Hour)).Round(time.Minute)
	hh, mm := int(d.Hours()), int(d.Minutes())%60
	switch {
	case hh == 0:
		return fmt.Sprintf("%d min", mm)
	case mm == 0:
		return fmt.Sprintf("%d h", hh)
	}
	return fmt.Sprintf("%d h %d min", hh, mm)
}

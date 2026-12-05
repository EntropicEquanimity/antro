package policy

import (
	"strings"
	"testing"
	"time"
)

func TestDecide(t *testing.T) {
	taipei, _ := time.LoadLocation("Asia/Taipei")
	now := time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC) // 10:00 Taipei
	rel := now.Add(24 * time.Hour)
	auto := Rule{Mode: Auto, VetoHours: 12, DailyCap: 3}
	base := Input{Now: now, Location: taipei, ReleaseAt: &rel, Rule: auto, Guard: DefaultGuardrails()}

	d := Decide(base)
	if d.Outcome != VetoWindow || !d.AutoApproveAt.Equal(rel.Add(-12*time.Hour)) {
		t.Fatalf("auto: %+v", d)
	}
	noRel := base
	noRel.ReleaseAt = nil
	if d := Decide(noRel); d.Outcome != VetoWindow || !d.AutoApproveAt.Equal(now.Add(12*time.Hour)) {
		t.Fatalf("release when approved: %+v", d)
	}

	cases := map[string]struct {
		mut  func(*Input)
		want string
		why  string
	}{
		"ask":      {func(i *Input) { i.Rule.Mode = Ask }, AwaitApproval, "Ask me"},
		"off":      {func(i *Input) { i.Rule.Mode = Off }, Refused, "off"},
		"paused":   {func(i *Input) { i.Guard.Paused = true }, Refused, "paused"},
		"problems": {func(i *Input) { i.Problems = []string{"Title too long."} }, AwaitApproval, "Title too long"},
		"too close": {func(i *Input) {
			r := now.Add(12*time.Hour + 30*time.Minute)
			i.ReleaseAt = &r
		}, AwaitApproval, "too close"},
		// Window ends 14:00 UTC = 22:00 Taipei.
		"quiet":     {func(i *Input) { i.Guard.QuietHours = "21:00-08:00" }, AwaitApproval, "quiet hours"},
		"not quiet": {func(i *Input) { i.Guard.QuietHours = "23:00-08:00" }, VetoWindow, ""},
		"cap":       {func(i *Input) { i.AutoThatDay = func(time.Time) int { return 3 } }, AwaitApproval, "cap is 3"},
		"under cap": {func(i *Input) { i.AutoThatDay = func(time.Time) int { return 2 } }, VetoWindow, ""},
	}
	for name, c := range cases {
		in := base
		c.mut(&in)
		d := Decide(in)
		if d.Outcome != c.want || !strings.Contains(strings.Join(d.Reasons, " ")+d.Code, c.why) {
			t.Errorf("%s: %+v", name, d)
		}
		if d.Outcome != VetoWindow && d.AutoApproveAt != nil {
			t.Errorf("%s: no auto-approve time unless in a veto window", name)
		}
	}
}

func TestQuietAndApproval(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 1, 1, h, m, 0, 0, time.UTC) }
	if !InQuietHours("23:00-08:00", at(2, 0)) || InQuietHours("23:00-08:00", at(12, 0)) || !InQuietHours("12:00-13:00", at(12, 30)) || InQuietHours("bad", at(1, 0)) {
		t.Fatal("quiet hours")
	}
	if ok, _ := CanAutoApprove(at(12, 0), nil, Guardrails{}, nil); !ok {
		t.Fatal("plain approval")
	}
	if ok, why := CanAutoApprove(at(12, 0), nil, Guardrails{}, []string{"x"}); ok || why == "" {
		t.Fatal("problems")
	}
	if ok, why := CanAutoApprove(at(12, 0), nil, Guardrails{Paused: true}, nil); ok || why != "" {
		t.Fatal("paused waits silently")
	}
	if Hours(1.5) != "1 h 30 min" || Hours(12) != "12 h" || Hours(0.25) != "15 min" {
		t.Fatal(Hours(1.5), Hours(12), Hours(0.25))
	}
}

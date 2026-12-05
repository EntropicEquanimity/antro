package app

import (
	"testing"
	"time"
)

func TestExpiryText(t *testing.T) {
	cases := []struct {
		left time.Duration
		days int
		want string
	}{
		{0, 0, "YouTube sign-in ended · Reconnect"},
		{5 * time.Hour, 0, "YouTube sign-in ends today · Reconnect"},
		{30 * time.Hour, 1, "YouTube sign-in ends tomorrow · Reconnect"},
		{4 * 24 * time.Hour, 4, "YouTube sign-in ends in 4 days"},
	}
	for _, c := range cases {
		if got := expiryText(expiring{Left: c.left, DaysLeft: c.days}); got != c.want {
			t.Errorf("left %v: %q, want %q", c.left, got, c.want)
		}
	}
}

package app

import (
	"context"
	"fmt"
	"time"

	"github.com/EntropicEquanimity/antro/internal/httpapi"
	"github.com/EntropicEquanimity/antro/internal/platform/youtube"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// googleTestingLife is how long Google keeps a sign-in alive while the person's
// Google app is in "Testing". Publishing the app removes the limit.
const googleTestingLife = 7 * 24 * time.Hour

// warnBefore is how long before the end antro starts asking for a reconnect.
const warnBefore = 24 * time.Hour

type expiring struct {
	Account  store.Account
	DaysLeft int // whole days, 0 = under a day
	Left     time.Duration
}

// expiringSignIns lists connected YouTube channels whose Google sign-in will end
// (or has ended) because the Google app is still in Testing.
func (a *App) expiringSignIns(ctx context.Context) []expiring {
	if httpapi.LoadPrefs(ctx, a.Store).GooglePublished {
		return nil
	}
	accts, err := a.Store.Accounts().List(ctx)
	if err != nil {
		return nil
	}
	now := a.Clock.Now()
	var out []expiring
	for _, ac := range accts {
		if ac.Platform != youtube.ID || ac.Status != store.StatusConnected || ac.ConnectedAt == nil {
			continue
		}
		left := ac.ConnectedAt.Add(googleTestingLife).Sub(now)
		if left < 0 {
			left = 0
		}
		out = append(out, expiring{Account: ac, DaysLeft: int(left / (24 * time.Hour)), Left: left})
	}
	return out
}

// watchExpiry warns once per sign-in, a day before Google ends it, with a
// notification that opens the reconnect.
func (a *App) watchExpiry(ctx context.Context) {
	check := func() {
		for _, e := range a.expiringSignIns(ctx) {
			if e.Left > warnBefore {
				continue
			}
			key := "expiry.warned." + e.Account.ID
			stamp := e.Account.ConnectedAt.UTC().Format(time.RFC3339)
			if v, ok, _ := a.Store.Settings().Get(ctx, key); ok && v == stamp {
				continue
			}
			if err := a.Store.Settings().Set(ctx, key, stamp); err != nil {
				continue
			}
			name := e.Account.DisplayName
			if name == "" {
				name = e.Account.Handle
			}
			a.Notices.Send(ctx, "needs_reconnect", name+": YouTube sign-in ends soon",
				"Google ends the sign-in a week after it was made while your Google app is in Testing. Reconnect now (one click), or publish the app in the Setup guide to stop this.",
				"/accounts?reconnect="+e.Account.ID)
		}
	}
	check()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		}
	}
}

// expiryText is the short header text for the soonest ending sign-in.
func expiryText(e expiring) string {
	switch {
	case e.Left == 0:
		return "YouTube sign-in ended · Reconnect"
	case e.DaysLeft == 0:
		return "YouTube sign-in ends today · Reconnect"
	case e.DaysLeft == 1:
		return "YouTube sign-in ends tomorrow · Reconnect"
	}
	return fmt.Sprintf("YouTube sign-in ends in %d days", e.DaysLeft)
}

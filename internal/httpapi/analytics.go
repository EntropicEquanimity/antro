package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/EntropicEquanimity/antro/internal/analytics"
)

// AnalyticsService is what the analytics endpoints need (analytics.Service).
type AnalyticsService interface {
	Report(ctx context.Context, sc analytics.Scope, days int) (analytics.Report, error)
	SetFollowers(ctx context.Context, accountID string, n float64, at time.Time) error
	SyncAll(ctx context.Context)
}

func (d Deps) mountAnalytics(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/analytics", d.analyticsReport)
	mux.HandleFunc("GET /api/v1/accounts/{id}/stats", d.accountStats)
	mux.HandleFunc("POST /api/v1/accounts/{id}/stats", personOnly(d.setFollowers))
	mux.HandleFunc("POST /api/v1/analytics/sync", d.syncAnalytics)
}

func daysParam(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("days"))
	return n // the service clamps; 0 = default 28
}

func (d Deps) analyticsReport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rep, err := d.Analytics.Report(r.Context(), analytics.Scope{BrandID: q.Get("brand"), AccountID: q.Get("account")}, daysParam(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, rep)
}

func (d Deps) accountStats(w http.ResponseWriter, r *http.Request) {
	if _, err := d.Store.Accounts().Get(r.Context(), r.PathValue("id")); err != nil {
		d.fail(w, err)
		return
	}
	rep, err := d.Analytics.Report(r.Context(), analytics.Scope{AccountID: r.PathValue("id")}, daysParam(r))
	if err != nil {
		d.fail(w, err)
		return
	}
	WriteJSON(w, 200, rep)
}

func (d Deps) setFollowers(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Followers *float64   `json:"followers"`
		At        *time.Time `json:"at"`
	}
	if err := readJSON(r, &in); err != nil || in.Followers == nil {
		WriteError(w, 400, "bad_request", "send {\"followers\": number}")
		return
	}
	var at time.Time
	if in.At != nil {
		at = *in.At
	}
	if err := d.Analytics.SetFollowers(r.Context(), r.PathValue("id"), *in.Followers, at); err != nil {
		if err == analytics.ErrNotManual || err == analytics.ErrNegative {
			WriteError(w, 409, "not_allowed", err.Error())
			return
		}
		d.fail(w, err)
		return
	}
	d.accountStats(w, r)
}

func (d Deps) syncAnalytics(w http.ResponseWriter, r *http.Request) {
	d.Analytics.SyncAll(r.Context())
	WriteJSON(w, 200, map[string]any{"ok": true})
}

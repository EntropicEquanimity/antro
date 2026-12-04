package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/EntropicEquanimity/antro/internal/update"
)

// UpdateService is the self-updater (docs/SPEC.md §15.1).
type UpdateService interface {
	Status(ctx context.Context) update.Status
	SetMode(ctx context.Context, m update.Mode, prerelease bool) error
	SetToken(ctx context.Context, token string) error
	ClearToken(ctx context.Context) error
	Check(ctx context.Context) error
	Install(ctx context.Context) error
	Rollback(ctx context.Context) error
}

func (d Deps) mountUpdate(mux *http.ServeMux) {
	if d.Updates == nil {
		return
	}
	u := d.Updates
	mux.HandleFunc("GET /api/v1/update", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, 200, u.Status(r.Context()))
	})
	mux.HandleFunc("PUT /api/v1/update/settings", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Mode        update.Mode `json:"mode"`
			Prereleases bool        `json:"include_prereleases"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			WriteError(w, 400, "invalid", "send {mode, include_prereleases}")
			return
		}
		if err := u.SetMode(r.Context(), in.Mode, in.Prereleases); err != nil {
			WriteError(w, 422, "invalid", err.Error())
			return
		}
		WriteJSON(w, 200, u.Status(r.Context()))
	})
	mux.HandleFunc("PUT /api/v1/update/token", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Token string `json:"token"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			WriteError(w, 400, "invalid", "send {token}")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := u.SetToken(ctx, in.Token); err != nil {
			WriteError(w, 422, "token_rejected", err.Error())
			return
		}
		WriteJSON(w, 200, u.Status(r.Context()))
	})
	mux.HandleFunc("DELETE /api/v1/update/token", func(w http.ResponseWriter, r *http.Request) {
		if err := u.ClearToken(r.Context()); err != nil {
			WriteError(w, 500, "storage", err.Error())
			return
		}
		WriteJSON(w, 200, u.Status(r.Context()))
	})
	mux.HandleFunc("POST /api/v1/update/check", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
		err := u.Check(ctx)
		switch {
		case err == nil, errors.Is(err, update.ErrNoRelease):
			WriteJSON(w, 200, u.Status(r.Context()))
		case errors.Is(err, update.ErrBusy):
			WriteError(w, 409, "busy", err.Error())
		default:
			WriteError(w, 422, "check_failed", err.Error())
		}
	})
	mux.HandleFunc("POST /api/v1/update/install", func(w http.ResponseWriter, r *http.Request) {
		if err := u.Install(r.Context()); err != nil {
			WriteError(w, 422, "install_failed", err.Error())
			return
		}
		WriteJSON(w, 202, map[string]string{"status": "restarting"})
	})
	mux.HandleFunc("POST /api/v1/update/rollback", func(w http.ResponseWriter, r *http.Request) {
		if err := u.Rollback(r.Context()); err != nil {
			WriteError(w, 422, "rollback_failed", err.Error())
			return
		}
		WriteJSON(w, 202, map[string]string{"status": "restarting"})
	})
}

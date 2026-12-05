package httpapi

import (
	"context"
	"net/http"

	"github.com/EntropicEquanimity/antro/internal/backup"
	"github.com/EntropicEquanimity/antro/internal/notify"
	"github.com/EntropicEquanimity/antro/internal/store"
)

// NoticesService is the bell and the notification settings (internal/notify).
type NoticesService interface {
	Settings(ctx context.Context) notify.Settings
	Save(ctx context.Context, s notify.Settings) error
	Send(ctx context.Context, kind, title, body, path string)
}

// BackupService makes and lists database copies (internal/backup).
type BackupService interface {
	List() []backup.Item
	Now(ctx context.Context, kind string) (backup.Item, error)
}

// mountCare adds the bell, notification settings and backups. All changes are
// person-only: agents are never on the allowlist for these paths.
// KeyNotifyTested is the setting that records a test notification was sent.
const KeyNotifyTested = "setup.notify_tested"

func (d Deps) mountCare(mux *http.ServeMux) {
	if d.Notices != nil {
		mux.HandleFunc("GET /api/v1/notices", func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			list, err := d.Store.Notices().List(ctx, 50)
			if err != nil {
				WriteError(w, http.StatusInternalServerError, "internal", err.Error())
				return
			}
			unread, _ := d.Store.Notices().Unread(ctx)
			if list == nil {
				list = []store.Notice{}
			}
			out := make([]map[string]any, 0, len(list))
			for _, n := range list {
				out = append(out, map[string]any{"id": n.ID, "kind": n.Kind, "title": n.Title, "body": n.Body, "path": n.Path, "at": n.At, "read": n.ReadAt != nil})
			}
			WriteJSON(w, http.StatusOK, map[string]any{"notices": out, "unread": unread})
		})
		act := func(do func(ctx context.Context, id string) error) http.HandlerFunc {
			return personOnly(func(w http.ResponseWriter, r *http.Request) {
				var in struct {
					ID string `json:"id"` // "" = all
				}
				if r.ContentLength > 0 {
					if err := readJSON(r, &in); err != nil {
						WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
						return
					}
				}
				if err := do(r.Context(), in.ID); err != nil {
					WriteError(w, http.StatusInternalServerError, "internal", err.Error())
					return
				}
				WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			})
		}
		mux.HandleFunc("POST /api/v1/notices/read", act(func(ctx context.Context, id string) error {
			return d.Store.Notices().MarkRead(ctx, id, d.Clock.Now())
		}))
		mux.HandleFunc("POST /api/v1/notices/dismiss", act(func(ctx context.Context, id string) error {
			return d.Store.Notices().Dismiss(ctx, id, d.Clock.Now())
		}))
		mux.HandleFunc("GET /api/v1/notifications/settings", func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, http.StatusOK, map[string]any{"settings": d.Notices.Settings(r.Context()), "kinds": notify.Kinds, "digest_hour": notify.DigestHour})
		})
		mux.HandleFunc("PUT /api/v1/notifications/settings", personOnly(func(w http.ResponseWriter, r *http.Request) {
			var in notify.Settings
			if err := readJSON(r, &in); err != nil {
				WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
				return
			}
			if err := d.Notices.Save(r.Context(), in); err != nil {
				WriteError(w, http.StatusInternalServerError, "internal", err.Error())
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{"settings": d.Notices.Settings(r.Context())})
		}))
		mux.HandleFunc("POST /api/v1/notifications/test", personOnly(func(w http.ResponseWriter, r *http.Request) {
			d.Notices.Send(r.Context(), "digest", "antro test notification", "If you can read this, notifications work.", "/settings#notifications")
			// The Setup guide ticks "Check that notifications reach you" once a test was sent.
			if err := d.Store.Settings().Set(r.Context(), KeyNotifyTested, "1"); err != nil {
				d.Log.Warn("remembering the notification test", "err", err)
			}
			WriteJSON(w, http.StatusOK, map[string]string{"status": "sent"})
		}))
	}
	if d.Backups != nil {
		mux.HandleFunc("GET /api/v1/backups", func(w http.ResponseWriter, r *http.Request) {
			list := d.Backups.List()
			if list == nil {
				list = []backup.Item{}
			}
			WriteJSON(w, http.StatusOK, map[string]any{"backups": list})
		})
		mux.HandleFunc("POST /api/v1/backups", personOnly(func(w http.ResponseWriter, r *http.Request) {
			it, err := d.Backups.Now(r.Context(), backup.Manual)
			if err != nil {
				WriteError(w, http.StatusInternalServerError, "backup_failed", err.Error())
				return
			}
			WriteJSON(w, http.StatusCreated, it)
		}))
	}
}

package httpapi

import "net/http"

// SystemControl stops or restarts the running antro. Both return at once; the
// server finishes the response, then shuts down gracefully.
type SystemControl interface {
	Stop()
	Restart()
}

func (d Deps) mountSystem(mux *http.ServeMux) {
	if d.System == nil {
		return
	}
	mux.HandleFunc("POST /api/v1/system/stop", func(w http.ResponseWriter, r *http.Request) {
		d.Log.Info("stop requested from the dashboard or CLI")
		WriteJSON(w, http.StatusAccepted, map[string]string{"status": "stopping"})
		d.System.Stop()
	})
	mux.HandleFunc("POST /api/v1/system/restart", func(w http.ResponseWriter, r *http.Request) {
		d.Log.Info("restart requested from the dashboard or CLI")
		WriteJSON(w, http.StatusAccepted, map[string]string{"status": "restarting"})
		d.System.Restart()
	})
}

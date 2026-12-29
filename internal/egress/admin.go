package egress

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

// admin lists and assigns AI keys for edge. Instances reach this port too, so only edge's token opens it.
func (e *egress) admin(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	refuse := func(status int, message string) { reply(status, map[string]string{"message": message}) }
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+e.secret.KeyAdmin())) != 1 {
		slog.Warn("refused", "allowed", false, "client", clientIP(r).String(), "reason", "AI key list without edge's token")
		refuse(http.StatusUnauthorized, "unauthorized")
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == aikeys.ListPath:
		list, err := e.keys.List()
		if err != nil {
			slog.Error("reading the AI keys", "error", err)
			refuse(http.StatusServiceUnavailable, "the AI keys cannot be read")
			return
		}
		out := aikeys.Listing{Keys: list}
		if e.keys.Default.Secret != "" {
			out.DefaultProvider = e.keys.Default.Provider
		}
		reply(http.StatusOK, out)
	case r.Method == http.MethodPost && r.URL.Path == aikeys.AssignPath:
		var in aikeys.Assignment
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
			refuse(http.StatusBadRequest, "invalid request")
			return
		}
		reopen, err := e.keys.Reassign(in.Instance, in.Key)
		if err != nil {
			slog.Warn("assigning an AI key", "instance", in.Instance, "error", err)
			refuse(http.StatusBadRequest, err.Error())
			return
		}
		slog.Info("AI key assigned", "instance", in.Instance, "key", in.Key)
		reply(http.StatusOK, aikeys.Assigned{Reopen: reopen})
	default:
		refuse(http.StatusNotFound, "not found")
	}
}

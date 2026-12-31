package egress

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

// admin manages the AI keys for edge. It never gives one out. Instances reach this port too, so only edge's token opens it.
func (e *egress) admin(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	refuse := func(status int, message string) { reply(status, map[string]string{"message": message}) }
	refuseChange := func(err error) {
		if errors.Is(err, aikeys.ErrFile) {
			refuse(http.StatusServiceUnavailable, "the AI keys cannot be changed")
			return
		}
		refuse(http.StatusBadRequest, err.Error())
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+e.secret.KeyAdmin())) != 1 {
		slog.Warn("refused", "allowed", false, "client", clientIP(r).String(), "reason", "AI key list without edge's token")
		refuse(http.StatusUnauthorized, "unauthorized")
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == aikeys.ListPath:
		list, err := e.keys.List()
		if err == nil {
			err = e.addBudgets(list)
		}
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
			refuseChange(err)
			return
		}
		slog.Info("AI key assigned", "instance", in.Instance, "key", in.Key)
		reply(http.StatusOK, aikeys.Assigned{Reopen: reopen})
	case r.Method == http.MethodPost && r.URL.Path == aikeys.SavePath:
		var in aikeys.Saving
		// The error is dropped: it could quote a key. So are names in the log, until they are known to be names.
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil {
			refuse(http.StatusBadRequest, "invalid request")
			return
		}
		if err := e.keys.Save(in.Name, in.Key, in.Replace); err != nil {
			slog.Warn("saving an AI key", "error", err)
			refuseChange(err)
			return
		}
		slog.Info("AI key saved", "key", in.Name, "provider", in.Key.Provider, "replaced", in.Replace)
		reply(http.StatusOK, struct{}{})
	case r.Method == http.MethodPost && r.URL.Path == aikeys.RemovePath:
		var in aikeys.Removal // names every instance that uses the key
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			refuse(http.StatusBadRequest, "invalid request")
			return
		}
		if err := e.keys.Remove(in.Name, in.InUse...); err != nil {
			slog.Warn("deleting an AI key", "error", err)
			refuseChange(err)
			return
		}
		slog.Info("AI key deleted", "key", in.Name, "usedBy", in.InUse)
		reply(http.StatusOK, struct{}{})
	default:
		refuse(http.StatusNotFound, "not found")
	}
}

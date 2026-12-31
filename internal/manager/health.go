package manager

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// healthTime bounds Docker's part of one instance's measurement.
const healthTime = 10 * time.Second

// change is a kind of call that changes an instance: one that starts it (ensure, which also comes for a running one),
// or any other.
type change struct {
	id    string
	start bool
}

// health is what was measured last. It only waits for its own lock, which nobody holds while asking Docker.
type health struct {
	mu      sync.Mutex
	now     map[string]managerapi.Health // running instances
	oom     map[string]time.Time         // when memory last ran out, also in an earlier run
	killed  map[string]time.Time         // when the last run ended, if it crashed or was killed, by no call
	changes map[change]time.Time         // when the last one ended, or a time to come while it goes on
}

// changing notes that a call changes the instance, until done is called.
func (h *health) changing(id string, start bool) (done func()) {
	h.change(change{id, start}, time.Now().Add(opTimeout))
	return func() { h.change(change{id, start}, time.Now()) }
}

func (h *health) change(c change, until time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.changes == nil {
		h.changes = map[change]time.Time{}
	}
	h.changes[c] = until
	if !c.start {
		delete(h.now, c.id) // it stops or is held, and what was measured no longer holds
	}
}

// forget is for a deleted instance: a new one may get its ID.
func (h *health) forget(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.oom, id)
	delete(h.killed, id)
}

func (h *health) all() map[string]managerapi.Health {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]managerapi.Health, len(h.now))
	for id, at := range h.killed {
		// Docker tells of both separately, in any order. Pi Roam ends with the program or soon after it.
		if oom, ok := h.oom[id]; ok && at.Sub(oom).Abs() < 10*time.Second {
			out[id] = managerapi.Health{Ended: true}
		}
	}
	maps.Copy(out, h.now)
	for id, one := range out {
		if at, ok := h.oom[id]; ok {
			one.OutOfMemory = at.UTC().Format(time.RFC3339Nano)
			out[id] = one
		}
	}
	return out
}

// answered takes in what edge found when it asked an instance, and measures its memory. What a call that changes the
// instance may have caused is left out: a stop, a pause or a start is no failure.
func (m *manager) answered(ctx context.Context, id string, a managerapi.Answer) error {
	now := time.Now()
	asked := now.Add(-time.Duration(a.MS) * time.Millisecond)
	ctx, cancel := context.WithTimeout(ctx, healthTime)
	defer cancel()
	c, err := m.instance(ctx, id)
	if err != nil || !running(c) || c.State.Paused {
		return err
	}
	memory, limit, memoryErr := m.memoryOf(ctx, c.ID)

	h := &m.health
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.changes[change{id, false}].After(asked) {
		return nil
	}
	one := h.now[id]
	if one.StartedAt != c.State.StartedAt {
		one = managerapi.Health{StartedAt: c.State.StartedAt}
	}
	if memoryErr == nil {
		one.Memory, one.MemoryLimit = memory, limit
	}
	// While it starts, only an answer counts. Once it has answered, ensure is only someone opening it.
	starting := one.AnsweredAt == "" && h.changes[change{id, true}].After(asked)
	if a.OK || !starting {
		one.CheckedAt = asked.UTC().Format(time.RFC3339Nano)
	}
	if a.OK {
		one.AnsweredAt, one.AnswerMS = now.UTC().Format(time.RFC3339Nano), a.MS
	}
	if h.now == nil {
		h.now = map[string]managerapi.Health{}
	}
	h.now[id] = one
	return memoryErr
}

// memoryOf returns the memory a container uses, and its limit. Unlike docker stats it leaves out all of the page cache,
// also what was read more than once: Linux frees that too before it kills anything.
func (m *manager) memoryOf(ctx context.Context, container string) (used, limit int64, err error) {
	res, err := m.docker.ContainerStats(ctx, container, client.ContainerStatsOptions{})
	if err != nil {
		return 0, 0, err
	}
	defer res.Body.Close()
	return readMemory(json.NewDecoder(res.Body))
}

func readMemory(from *json.Decoder) (used, limit int64, err error) {
	var s container.StatsResponse
	if err := from.Decode(&s); err != nil {
		return 0, 0, err
	}
	of := s.MemoryStats.Stats
	cache := of["inactive_file"] + of["active_file"]
	if _, v1 := of["total_inactive_file"]; v1 { // cgroup v1; the names without total_ leave out nested groups
		cache = of["total_inactive_file"] + of["total_active_file"]
	}
	return max(0, int64(s.MemoryStats.Usage)-int64(cache)), int64(s.MemoryStats.Limit), nil
}

// watchHealth follows Docker's events for as long as ctx lasts: which instance ran out of memory, also when only one of
// its programs was killed, and which one ended, also by itself.
func (m *manager) watchHealth(ctx context.Context) {
	since := time.Unix(0, 1) // the first time all Docker still knows: its last 256 events of any kind
	for ctx.Err() == nil {
		// One may have ended unseen. The others are measured again soon.
		m.health.mu.Lock()
		clear(m.health.now)
		m.health.mu.Unlock()
		stream := m.docker.Events(ctx, client.EventsListOptions{
			Since:   since.Format(time.RFC3339Nano),
			Filters: make(client.Filters).Add("label", labelConfig).Add("event", string(events.ActionOOM), string(events.ActionDie)),
		})
		for open := true; open; {
			select {
			case e := <-stream.Messages:
				since = time.Unix(0, e.TimeNano+1)
				m.health.event(e)
			case err := <-stream.Err:
				open = false
				if ctx.Err() == nil {
					slog.Warn("Docker's events ended, asking again", "error", err)
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func (h *health) event(e events.Message) {
	id, at := e.Actor.Attributes[labelInstance], time.Unix(0, e.TimeNano)
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.Action == events.ActionDie {
		delete(h.now, id)
		delete(h.killed, id)
		// An answer from before that may still be on its way in. A call that goes on stays noted.
		if c, now := (change{id, false}), time.Now(); now.After(h.changes[c]) {
			// Pi Roam also gives up by itself without memory (134). 0 and 143 are ends that someone asked for.
			if code := e.Actor.Attributes["exitCode"]; code != "0" && code != "143" {
				if h.killed == nil {
					h.killed = map[string]time.Time{}
				}
				h.killed[id] = at
			}
			if h.changes == nil {
				h.changes = map[change]time.Time{}
			}
			h.changes[c] = now
		}
		return
	}
	if h.oom == nil {
		h.oom = map[string]time.Time{}
	}
	h.oom[id] = at
}

func (m *manager) serveHealth(api *http.ServeMux) {
	api.HandleFunc("GET /v1/health", func(w http.ResponseWriter, _ *http.Request) { reply(w, http.StatusOK, m.health.all()) })
	api.HandleFunc("POST /v1/instances/{id}/answer", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var a managerapi.Answer
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&a)
		if err != nil || a.MS < 0 || !keys.ValidInstanceID(id) {
			reply(w, http.StatusBadRequest, &managerapi.Error{Code: managerapi.CodeInvalid, Message: "invalid request"})
			return
		}
		if err := m.answered(r.Context(), id, a); err != nil {
			slog.Warn("measuring the health of an instance", "instance", id, "error", err)
			reply(w, http.StatusInternalServerError, &managerapi.Error{Code: managerapi.CodeInternal, Message: "internal error, see the manager log"})
			return
		}
		reply(w, http.StatusOK, struct{}{})
	})
}

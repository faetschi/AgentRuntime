package manager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/api/types/volume"

	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

func TestHealth(t *testing.T) {
	const first, second = "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z"
	state := container.State{Status: container.StateRunning, StartedAt: first}
	onStop := func() {}
	onStats := func() {}
	m := &manager{secret: keys.Secret(strings.Repeat("s", 32)), config: config{edge: "e", egress: "g"}}
	m.docker = fakeDocker(t, map[string]http.HandlerFunc{
		"GET /containers/ar-i-it/json": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusOK, container.InspectResponse{ID: "c", State: &state, Config: &container.Config{Labels: map[string]string{labelInstance: "it"}}})
		},
		"GET /containers/c/stats": func(w http.ResponseWriter, _ *http.Request) {
			onStats()
			answer(w, http.StatusOK, container.StatsResponse{MemoryStats: container.MemoryStats{Usage: 100, Limit: 400, Stats: map[string]uint64{"inactive_file": 20, "active_file": 30}}})
		},
		"POST /containers/c/stop":        func(w http.ResponseWriter, _ *http.Request) { onStop(); w.WriteHeader(http.StatusNoContent) },
		"DELETE /containers/c":           func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"GET /volumes":                   func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, volume.ListResponse{}) },
		"GET /networks/ar-n-it":          func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusNotFound, nil) },
		"POST /networks/{id}/disconnect": func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, nil) },
	})
	s := httptest.NewServer(m.handler())
	defer s.Close()
	api := &managerapi.Client{BaseURL: s.URL, Token: m.secret.Manager()}
	health := func() (managerapi.Health, bool) {
		t.Helper()
		all, err := api.Health(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		h, ok := all["it"]
		return h, ok
	}
	tell := func(ok bool, ms int64) {
		t.Helper()
		time.Sleep(20 * time.Millisecond) // longer than a tick of any clock, so this is later than all before
		if err := api.Answered(t.Context(), "it", managerapi.Answer{OK: ok, MS: ms}); err != nil {
			t.Fatal(err)
		}
	}
	event := func(a events.Action, at time.Time) {
		m.health.event(events.Message{Action: a, TimeNano: at.UnixNano(), Actor: events.Actor{Attributes: map[string]string{labelInstance: "it"}}})
	}
	// silent is how the pages see that an instance does not answer.
	silent := func(h managerapi.Health) bool {
		checked, _ := time.Parse(time.RFC3339, h.CheckedAt)
		answered, _ := time.Parse(time.RFC3339, h.AnsweredAt)
		return checked.After(answered)
	}

	if _, ok := health(); ok {
		t.Error("measured before anyone asked")
	}
	// It answers at once, also while Docker takes its time.
	onStats = func() { health() }
	tell(true, 7)
	onStats = func() {}
	h, _ := health()
	if silent(h) || h.CheckedAt == "" || h.AnswerMS != 7 || h.Memory != 50 || h.MemoryLimit != 400 || h.StartedAt != first || h.OutOfMemory != "" {
		t.Errorf("after an answer: %+v", h)
	}
	tell(false, 0)
	if after, _ := health(); !silent(after) || after.AnsweredAt != h.AnsweredAt || after.AnswerMS != 7 {
		t.Errorf("after no answer: %+v", after)
	}

	// One that hangs is not starting only because someone opens it.
	tell(true, 0)
	opened := m.health.changing("it", true)
	tell(false, 0)
	if h, _ := health(); !silent(h) {
		t.Errorf("no answer while someone opens it: %+v", h)
	}
	opened()

	// A stop is no failure: not before it, not during it, and not when the question was asked during it.
	onStop = func() {
		if h, ok := health(); ok {
			t.Errorf("while it stops: %+v", h)
		}
		event(events.ActionDie, time.Now()) // the call still goes on
		tell(false, 0)
		if h, ok := health(); ok {
			t.Errorf("ended, but the call goes on: %+v", h)
		}
	}
	if _, err := api.Stop(t.Context(), "it"); err != nil {
		t.Fatal(err)
	}
	tell(false, 60_000)
	if h, ok := health(); ok {
		t.Errorf("after a stop: %+v", h)
	}

	// Nor is a start, until it has answered.
	state.StartedAt = second
	started := m.health.changing("it", true)
	tell(false, 0)
	if h, ok := health(); !ok || h.CheckedAt != "" || h.Memory != 50 || h.StartedAt != second {
		t.Errorf("while it starts: %+v", h)
	}
	started()
	tell(false, 0)
	if h, _ := health(); !silent(h) {
		t.Errorf("started without an answer: %+v", h)
	}
	tell(true, 0)

	// Nor a pause.
	state.Status, state.Paused = container.StatePaused, true
	tell(false, 0)
	if h, _ := health(); silent(h) {
		t.Errorf("while it is held: %+v", h)
	}

	// The time of the last kill outlives the run.
	event(events.ActionOOM, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if h, _ := health(); h.OutOfMemory != "2026-01-02T03:04:05Z" {
		t.Errorf("out of memory: %+v", h)
	}
	event(events.ActionDie, time.Now())
	if h, ok := health(); ok {
		t.Errorf("after it ended: %+v", h)
	}
	state = container.State{Status: container.StateExited, StartedAt: second}
	tell(false, 0)
	if h, ok := health(); ok {
		t.Errorf("of a stopped one: %+v", h)
	}
	state = container.State{Status: container.StateRunning, StartedAt: second}
	tell(true, 0)
	if h, _ := health(); h.OutOfMemory == "" {
		t.Errorf("the kill is forgotten: %+v", h)
	}

	// One that ends while its answer is taken in does not come back.
	onStats = func() { event(events.ActionDie, time.Now()) }
	tell(true, 1)
	onStats = func() {}
	if h, ok := health(); ok {
		t.Errorf("ended while it was measured: %+v", h)
	}

	// A new one with the ID of a deleted one has a clean slate.
	onStop = func() {}
	if err := api.Remove(t.Context(), "it"); err != nil {
		t.Fatal(err)
	}
	tell(true, 0)
	if h, ok := health(); !ok || h.OutOfMemory != "" {
		t.Errorf("after it was deleted and made again: %+v", h)
	}

	// Stopped because memory ran out: Docker may tell of the end first.
	oom := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	died := func(code string, at time.Time) {
		m.health.event(events.Message{Action: events.ActionDie, TimeNano: at.UnixNano(), Actor: events.Actor{Attributes: map[string]string{labelInstance: "it", "exitCode": code}}})
	}
	for _, c := range []struct {
		name  string
		tell  func()
		ended bool
	}{
		{"killed", func() { event(events.ActionOOM, oom); died("137", oom.Add(10*time.Millisecond)) }, true},
		{"told the other way round", func() { died("137", oom.Add(time.Hour)); event(events.ActionOOM, oom.Add(time.Hour)) }, true},
		{"gave up by itself", func() { event(events.ActionOOM, oom); died("134", oom.Add(time.Second)) }, true},
		{"told to end", func() { event(events.ActionOOM, oom); died("143", oom) }, false},
		{"ended by itself", func() { event(events.ActionOOM, oom); died("0", oom) }, false},
		{"killed much later", func() { event(events.ActionOOM, oom); died("137", oom.Add(time.Hour)) }, false},
		{"stopped by a call", func() {
			done := m.health.changing("it", false)
			event(events.ActionOOM, oom)
			died("137", oom)
			done()
		}, false},
	} {
		time.Sleep(20 * time.Millisecond) // as in tell: the end before counts as a call until the clock moves
		c.tell()
		if h, _ := health(); h.Ended != c.ended || h.Ended && h.OutOfMemory == "" {
			t.Errorf("%s: %+v", c.name, h)
		}
	}
	time.Sleep(20 * time.Millisecond)
	died("137", oom)
	state.StartedAt = "2026-01-04T00:00:00Z"
	tell(true, 0)
	if h, _ := health(); h.Ended || h.OutOfMemory == "" {
		t.Errorf("it runs again: %+v", h)
	}

	if err := api.Answered(t.Context(), "it", managerapi.Answer{MS: -1}); err == nil {
		t.Error("a negative time was accepted")
	}
}

func TestReadMemory(t *testing.T) {
	for name, stats := range map[string]string{
		"cgroup v1": `{"cache":100,"inactive_file":1,"active_file":2,"total_inactive_file":10,"total_active_file":90}`,
		"cgroup v2": `{"file":130,"shmem":30,"inactive_file":10,"active_file":90}`,
	} {
		used, limit, err := readMemory(json.NewDecoder(strings.NewReader(`{"memory_stats":{"usage":150,"limit":200,"stats":` + stats + `}}`)))
		if used != 50 || limit != 200 || err != nil {
			t.Errorf("%s: %d of %d, %v", name, used, limit, err)
		}
	}
}

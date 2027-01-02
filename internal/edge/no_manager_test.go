package edge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

// hangingManager does not answer questions about one instance while hang is set, like one whose Docker hangs.
type hangingManager struct {
	*fakeManager
	hang  atomic.Bool
	hung  atomic.Int32  // questions so far that got no answer
	until chan struct{} // if set, ends the wait for a question about workers
}

func (m *hangingManager) Status(ctx context.Context, id string) (managerapi.Status, error) {
	if m.hang.Load() {
		m.hung.Add(1)
		<-ctx.Done()
		return managerapi.Status{}, ctx.Err()
	}
	return m.fakeManager.Status(ctx, id)
}

func (m *hangingManager) StatusWithWorkers(ctx context.Context, id string) (managerapi.Status, error) {
	if m.until != nil {
		m.hung.Add(1)
		<-m.until
	}
	return m.fakeManager.Status(ctx, id)
}

func hanging(t *testing.T) (*env, *hangingManager) {
	m := &hangingManager{}
	v := setup(t, func(c *config) { m.fakeManager = c.manager.(*fakeManager); c.manager = m })
	t.Cleanup(func() { v.e.jobs.stop() })
	return v, m
}

// quick fails if a request takes so long that it must have waited for the manager. It returns the status.
func (v *env) quick(session string, opts ...opt) int {
	v.t.Helper()
	ctx, cancel := context.WithTimeout(v.t.Context(), askManager/2)
	defer cancel()
	limit := func(r *http.Request) { *r = *r.WithContext(ctx) }
	return v.get(it, "/api", session, append(opts, limit)...).StatusCode
}

func (v *env) locked(i *instance) bool {
	if i.mu.TryLock() {
		i.mu.Unlock()
		return false
	}
	return true
}

// A page reload while the manager hangs: others go on, the page comes after one short wait, and that is not repeated.
func TestReloadWhileManagerHangs(t *testing.T) {
	v, m := hanging(t)
	v.must(v.db.AddMember("it", "bob", false))
	ann, bob := v.enter(v.login("ann"), "it"), v.enter(v.login("bob"), "it")
	v.stopWatcher()
	ticket := v.ticket(v.login("ann"), "it")
	v.e.startWait = 10 * time.Millisecond
	m.hang.Store(true)
	if page := text(v.want(v.get(it, "/", ann, navigate), 200)); !strings.Contains(page, "refresh") {
		t.Fatal(page)
	}
	eventually(t, func() bool { return m.hung.Load() == 1 })
	for range 20 {
		if status := v.quick(ann); status != 200 {
			t.Fatal(status)
		}
	}
	// Who may use it is still looked up each time.
	v.must(v.db.SetDisabled("bob", true))
	if status := v.quick(bob); status != 401 {
		t.Fatal("a disabled person got", status)
	}
	v.must(v.db.SetDisabled("bob", false)) // the instance was told of him, so the rights are as confirmed again
	if !v.locked(v.e.instance("it")) {
		t.Fatal("the question ended too early for this test")
	}

	v.e.startWait = time.Minute
	began := time.Now()
	if page := text(v.want(v.get(it, "/", ann, navigate), 200)); page != "from instance" {
		t.Fatal(page)
	}
	if took := time.Since(began); took > 2*askManager {
		t.Fatal("waited", took)
	}
	for range 20 {
		if status := v.quick(ann, navigate); status != 200 {
			t.Fatal(status)
		}
	}
	v.want(v.do("POST", it, enterPath, "t="+ticket, portalOrigin), 303)
	if n := m.hung.Load(); n != 1 {
		t.Fatal("asked", n, "times")
	}

	// It asks again after a while, and then notices a restart behind its back.
	m.hang.Store(false)
	m.set(func() { m.running["it"] = "restarted" })
	i := v.e.instance("it")
	i.mu.Lock()
	if left := time.Until(i.silent); left <= 0 || left > noAnswerFor {
		t.Error("asks again in", left)
	}
	i.silent = time.Time{}
	i.mu.Unlock()
	v.want(v.get(it, "/", ann, navigate), 200)
	if at := v.e.startedAt(i); at != "restarted" {
		t.Fatal("still the run", at)
	}
}

// The regular check of a keep-running instance holds nobody up.
func TestKeepRunningWhileManagerHangs(t *testing.T) {
	v, m := hanging(t)
	session := v.enter(v.login("ann"), "it")
	m.hang.Store(true)
	v.must(v.db.SetKeepRunning("it", true))
	eventually(t, func() bool { return m.hung.Load() == 1 })
	i := v.e.instance("it")
	requests := 0
	for v.locked(i) {
		if status := v.quick(session); status != 200 {
			t.Fatal(status)
		}
		requests++
	}
	if requests < 2 {
		t.Fatal("only", requests, "requests during the question")
	}
}

// Without the manager only a run that is confirmed, with the rights it was told, gets requests.
func TestNothingUnconfirmedWithoutManager(t *testing.T) {
	down := errors.New("connection refused")
	for name, change := range map[string]func(v *env){
		"rights changed":  func(v *env) { v.must(v.db.AddMember("it", "bob", true)) },
		"limited users":   func(v *env) { v.must(v.db.SetLimitedUsers("it", true)) },
		"restart goes on": func(v *env) { _, err := v.db.Changing("it"); v.must(err) },
		"restarted":       func(v *env) { done, err := v.db.Changing("it"); v.must(err); done() },
		"did not answer":  func(v *env) { v.e.forget("it") },
		"refused by manager": func(v *env) {
			v.manager.set(func() { v.manager.err = &managerapi.Error{Code: managerapi.CodeInternal} })
		},
		"changed while waiting": nil,
	} {
		t.Run(name, func(t *testing.T) {
			v, m := hanging(t)
			session := v.enter(v.login("ann"), "it")
			v.stopWatcher()
			if change == nil {
				m.hang.Store(true)
				got := make(chan error, 1)
				go func() { got <- v.e.admit(t.Context(), "it", true) }()
				eventually(t, func() bool { return m.hung.Load() == 1 })
				v.e.forget("it")
				if err := <-got; err == nil {
					t.Fatal("let through")
				}
				return
			}
			m.set(func() { m.err = down })
			v.want(v.get(it, "/", session, navigate), 200)
			i := v.e.instance("it")
			i.mu.Lock()
			if name == "refused by manager" {
				i.silent = time.Time{} // or it is not asked
			}
			i.mu.Unlock()
			change(v)
			v.mu.Lock()
			v.last = nil
			v.mu.Unlock()
			page := text(v.want(v.get(it, "/", session, navigate), 503))
			if !strings.Contains(page, "not available right now. Try again in a moment") {
				t.Fatal(page)
			}
			if name != "refused by manager" {
				v.want(v.get(it, "/api", session), 503)
			}
			v.mu.Lock()
			defer v.mu.Unlock()
			if v.last != nil {
				t.Fatal("the instance got a request")
			}
		})
	}
}

// An instance that is gone although it was confirmed: its requests reach no other one, and it is not taken as running
// again until the manager says so.
func TestGoneWithoutManager(t *testing.T) {
	var wrong atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { wrong.Add(1) }))
	defer other.Close()
	its := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "from instance") }))
	defer its.Close()
	v := setup(t, func(c *config) {
		c.backend = func(id string) string {
			if id == "it" {
				return its.URL
			}
			return other.URL
		}
	})
	v.must(v.db.AddMember("legal", "ann", false))
	ann := v.login("ann")
	session := v.enter(ann, "it")
	v.enter(ann, "legal")
	v.stopWatcher()
	syncs := wrong.Load()
	v.manager.set(func() { v.manager.err = errors.New("connection refused") })
	v.want(v.get(it, "/", session, navigate), 200)

	its.Close()
	v.want(v.get(it, "/", session, navigate), 502)
	v.want(v.get(it, "/", session, navigate), 503)
	v.want(v.get(it, "/api", session), 503)
	if wrong.Load() != syncs {
		t.Fatal("another instance got its requests")
	}
	v.must(v.db.DeleteInstance("it"))
	v.want(v.get(it, "/api", session), 401)
}

// Requests pass while the manager is asked whether an unused instance may be stopped. Then it is in use and stays.
// Once it is being stopped, none passes.
func TestUsedWhileAskedToStop(t *testing.T) {
	for name, stop := range map[string]func(v *env, i *instance){
		"idle": func(v *env, i *instance) {
			i.mu.Lock()
			defer i.mu.Unlock()
			v.e.stopIdle(context.Background(), i, "it")
		},
		"for room": func(v *env, _ *instance) { v.e.makeRoom(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			v, m := hanging(t)
			session := v.enter(v.login("ann"), "it")
			v.stopWatcher()
			i := v.e.instance("it")
			ask := func(meanwhile func()) {
				v.e.mu.Lock()
				i.active = time.Now().Add(-2 * v.e.idle)
				v.e.mu.Unlock()
				m.until = make(chan struct{})
				m.hung.Store(0)
				done := make(chan struct{})
				go func() { defer close(done); stop(v, i) }()
				defer func() { close(m.until); <-done }() // also when meanwhile fails, or nothing would end
				eventually(t, func() bool { return m.hung.Load() == 1 })
				meanwhile()
			}
			ask(func() {
				if status := v.quick(session); status != 200 { // over before the manager answers
					t.Fatal(status)
				}
			})
			if n := m.count(&m.stops); n != 0 || v.e.startedAt(i) == "" {
				t.Fatal("stopped although in use:", n)
			}
			confirmed := ""
			m.set(func() { m.onStop = func() { confirmed = v.e.startedAt(i) } })
			ask(func() {})
			if n := m.count(&m.stops); n != 1 || confirmed != "" {
				t.Fatalf("stops %d, still confirmed during it: %q", n, confirmed)
			}
			v.want(v.get(it, "/api", session), 503)
		})
	}
}

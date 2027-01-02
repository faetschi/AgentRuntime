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
		if end, ok := ctx.Deadline(); !ok || time.Until(end) > 30*time.Second {
			return managerapi.Status{}, errors.New("asked without a limit")
		}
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
				go func() { got <- v.e.admit(t.Context(), "it", byPortal) }()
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

// uncheckedManager can't check whether a running instance is ready, like one whose programs use up all its processes.
type uncheckedManager struct {
	*fakeManager
	err    error
	during func() // called by each check
	checks int
}

func (m *uncheckedManager) Ready(ctx context.Context, id string) (managerapi.Status, error) {
	return m.Ensure(ctx, id)
}

func (m *uncheckedManager) Ensure(ctx context.Context, id string) (managerapi.Status, error) {
	m.mu.Lock()
	err, during := m.err, m.during
	if m.running[id] == "" || err == nil {
		m.mu.Unlock()
		return m.fakeManager.Ensure(ctx, id)
	}
	m.checks++
	m.mu.Unlock()
	if during != nil {
		during()
	}
	return managerapi.Status{}, err
}

func unchecked(t *testing.T) (*env, *uncheckedManager) {
	m := &uncheckedManager{err: &managerapi.Error{Status: 500, Code: managerapi.CodeInternal, Message: "internal error"}}
	v := setup(t, func(c *config) { m.fakeManager = c.manager.(*fakeManager); c.manager = m })
	return v, m
}

func (v *env) told() [][]string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.syncs
}

// A running instance that the manager can't check, but that answers, serves people after edge restarted or a request
// failed. It is told who may use it first, and is not checked for every request.
func TestRunningButUnchecked(t *testing.T) {
	for name, err := range map[string]error{
		"internal error": &managerapi.Error{Status: 500, Code: managerapi.CodeInternal}, "no answer": errors.New("connection reset"),
	} {
		t.Run(name, func(t *testing.T) {
			v, m := unchecked(t)
			session := v.enter(v.login("ann"), "it")
			v.stopWatcher()
			m.set(func() { m.fakeManager.onStop = func() { t.Error("stopped") }; m.err = err })
			v.e.forget("it") // as after a failed request, and as a new edge begins
			v.must(v.db.AddMember("it", "bob", false))
			before := len(v.told())
			for range 20 {
				v.want(v.get(it, "/api", session), 200)
				v.want(v.get(it, "/", session, navigate), 200)
			}
			if n := m.count(&m.checks); n != 1 {
				t.Fatal("checks:", n)
			}
			if told := v.told(); len(told) != before+1 || len(told[before]) != 2 {
				t.Fatal("told:", told[before:])
			}
		})
	}
}

func TestKeepRunningButUnchecked(t *testing.T) {
	v, m := unchecked(t)
	m.set(func() { m.running["it"] = "earlier" })
	v.must(v.db.SetKeepRunning("it", true))
	i := v.e.instance("it")
	eventually(t, func() bool { return v.e.startedAt(i) == "earlier" })
	// The next regular checks find it as it was.
	for range 3 {
		asked := m.count(&m.asked)
		i.mu.Lock()
		i.kept = time.Time{}
		i.mu.Unlock()
		eventually(t, func() bool { return m.count(&m.asked) > asked })
	}
	if n := m.count(&m.checks); n != 1 || len(v.told()) != 1 || m.count(&m.stops) != 0 {
		t.Fatalf("checks %d, syncs %d, stops %d", n, len(v.told()), m.count(&m.stops))
	}

	// One that does not answer either is tried again only with the next regular check.
	v.mu.Lock()
	v.syncFail = true
	v.mu.Unlock()
	v.e.forget("it")
	i.mu.Lock()
	i.kept = time.Time{}
	i.mu.Unlock()
	eventually(t, func() bool { return m.count(&m.checks) == 2 })
	time.Sleep(time.Second) // 20 rounds of the watcher
	if n := m.count(&m.checks); n != 2 || v.e.startedAt(i) != "" {
		t.Fatalf("checks %d, confirmed %q", n, v.e.startedAt(i))
	}
}

// What still keeps people out of a running instance that can't be checked.
func TestUncheckedRefused(t *testing.T) {
	refuse := func(code string) func(*env, *uncheckedManager) {
		return func(_ *env, m *uncheckedManager) {
			m.set(func() { m.err = &managerapi.Error{Status: 503, Code: code} })
		}
	}
	during := func(f func(v *env, m *uncheckedManager)) func(*env, *uncheckedManager) {
		return func(v *env, m *uncheckedManager) { m.set(func() { m.during = func() { f(v, m) } }) }
	}
	for name, c := range map[string]struct {
		change func(*env, *uncheckedManager)
		want   string
	}{
		managerapi.CodeCapacity: {refuse(managerapi.CodeCapacity), "Too many instances"},
		managerapi.CodeDisk:     {refuse(managerapi.CodeDisk), "disk is almost full"},
		managerapi.CodeNetwork:  {refuse(managerapi.CodeNetwork), "no free network"},
		managerapi.CodeRestore:  {refuse(managerapi.CodeRestore), "restored from a backup"},
		managerapi.CodeInvalid:  {refuse(managerapi.CodeInvalid), "not available"},
		"does not answer": {func(v *env, _ *uncheckedManager) { v.mu.Lock(); v.syncFail = true; v.mu.Unlock() },
			"If this goes on, ask your administrator to stop the instance."},
		"restarted meanwhile": {during(func(_ *env, m *uncheckedManager) { m.set(func() { m.running["it"] = "new run" }) }), "not available"},
		"stopped meanwhile":   {during(func(_ *env, m *uncheckedManager) { m.set(func() { delete(m.running, "it") }) }), "not available"},
		"manager gone":        {during(func(_ *env, m *uncheckedManager) { m.set(func() { m.fakeManager.err = errors.New("down") }) }), "not available"},
		"restart begins":      {during(func(v *env, _ *uncheckedManager) { _, err := v.db.Changing("it"); v.must(err) }), "not available"},
		"restart ended":       {during(func(v *env, _ *uncheckedManager) { done, err := v.db.Changing("it"); v.must(err); done() }), "not available"},
		"restart goes on":     {func(v *env, _ *uncheckedManager) { _, err := v.db.Changing("it"); v.must(err) }, "not available"},
	} {
		t.Run(name, func(t *testing.T) {
			v, m := unchecked(t)
			session := v.enter(v.login("ann"), "it")
			v.stopWatcher()
			v.e.forget("it")
			c.change(v, m)
			if page := text(v.want(v.get(it, "/api", session), 503)); !strings.Contains(page, c.want) {
				t.Fatal(page)
			}
			if at := v.e.startedAt(v.e.instance("it")); at != "" {
				t.Fatal("confirmed:", at)
			}
			v.mu.Lock()
			defer v.mu.Unlock()
			if v.last != nil {
				t.Fatal("the instance got a request")
			}
		})
	}
}

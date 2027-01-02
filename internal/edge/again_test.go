package edge

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/actions"
)

// live is an open page that wants its connection back. It returns the answer's status.
func (v *env) live(id, session string, change ...opt) int {
	v.t.Helper()
	req, err := http.NewRequest("GET", v.url+livePath, nil)
	v.must(err)
	req.Host = id + "." + host
	for k, val := range map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Origin": "https://" + req.Host} {
		req.Header.Set(k, val)
	}
	for _, o := range append([]opt{cookie(instanceCookie, session)}, change...) {
		o(req)
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	v.must(err)
	res.Body.Close()
	return res.StatusCode
}

// gone ends the instance's run behind edge's back, as a crash or a reboot does.
func (v *env) gone(id string) {
	v.manager.set(func() { delete(v.manager.running, id) })
	v.e.forget(id)
}

// later lets the pause between starts for open pages pass.
func (v *env) later() {
	i := v.e.instance("it")
	i.mu.Lock()
	i.began = time.Time{}
	i.mu.Unlock()
	v.e.mu.Lock()
	defer v.e.mu.Unlock()
	for _, s := range v.e.starts {
		if s.finished() {
			s.at = s.at.Add(-time.Hour)
		}
	}
}

func (v *env) unused(id string, d time.Duration) {
	v.t.Helper()
	i := v.e.instance(id)
	eventually(v.t, func() bool { return len(v.e.connections()) == 0 }) // closed by the test, which edge hears of later
	v.e.mu.Lock()
	defer v.e.mu.Unlock()
	i.active = time.Now().Add(-d)
}

func (v *env) starts() int { return v.manager.count(&v.manager.ensures) }

// refused checks what an open page and its person see: nothing starts, the page is told to load itself again, and
// then says what happened.
func (v *env) refused(session, why string) {
	v.t.Helper()
	starts, stops := v.starts(), v.manager.count(&v.manager.stops)
	if s := v.live("it", session); s != 503 {
		v.t.Fatal("live connection:", s)
	}
	if got := text(v.want(v.get(it, versionPath, session), 200)); got != `"stopped"` {
		v.t.Fatal("the page is not told to load again:", got)
	}
	if page := text(v.want(v.get(it, "/", session, navigate), 503)); !strings.Contains(page, why) || !strings.Contains(page, `href="https://`+host+`/"`) {
		v.t.Fatal(page)
	}
	if v.starts() != starts || v.manager.count(&v.manager.stops) != stops {
		v.t.Fatal("started or stopped something")
	}
}

func TestOpenPageBringsInstanceBack(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.stopWatcher()
	i := v.e.instance("it")
	for name, end := range map[string]func(){
		"crash or reboot": func() { v.gone("it") },
		"idle": func() {
			v.unused("it", 2*v.e.idle)
			i.mu.Lock()
			defer i.mu.Unlock()
			v.e.stopIdle(t.Context(), i, "it")
		},
		"to make room": func() {
			v.unused("it", 2*v.e.idle)
			if !v.e.makeRoom(t.Context()) {
				t.Fatal("no room made")
			}
		},
	} {
		v.later()
		end()
		v.must(v.db.AddMember("it", "bob", name == "idle")) // the new run must hear of it before anyone is let in
		v.mu.Lock()
		v.syncs = nil
		v.mu.Unlock()
		starts := v.starts()
		if s := v.live("it", session); s != 101 || v.starts() != starts+1 {
			t.Fatalf("%s: status %d, %d starts", name, s, v.starts()-starts)
		}
		v.mu.Lock()
		if len(v.syncs) != 1 || len(v.syncs[0]) != 2 {
			t.Fatalf("%s: members told: %v", name, v.syncs)
		}
		v.mu.Unlock()
	}
	// One that ends again at once is not started again and again.
	v.gone("it")
	starts := v.starts()
	if s := v.live("it", session); s != 503 || v.starts() != starts {
		t.Fatal("started without a pause:", s)
	}
}

func TestOnlyOpenPagesBringInstanceBack(t *testing.T) {
	v := setup(t)
	ann := v.login("ann")
	session := v.enter(ann, "it")
	v.stopWatcher()
	v.gone("it")
	v.later()
	starts := v.starts()
	origin := func(o string) opt { return func(r *http.Request) { r.Header.Set("Origin", o) } }
	for name, c := range map[string]struct {
		got, want int
	}{
		"no session":          {v.live("it", "made-up"), 401},
		"the portal's":        {v.live("it", ann), 401},
		"another instance":    {v.live("legal", session), 401},
		"another site":        {v.live("it", session, origin("https://evil.example")), 403},
		"no origin":           {v.live("it", session, func(r *http.Request) { r.Header.Del("Origin") }), 503},
		"another path":        {v.live("it", session, func(r *http.Request) { r.URL.Path = "/x" }), 503},
		"no live connection":  {v.get(it, livePath, session, header("Origin", "https://"+it)).StatusCode, 503},
		"the page's question": {v.get(it, versionPath, session).StatusCode, 503},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d, want %d", name, c.got, c.want)
		}
	}
	v.must(v.db.SetDisabled("ann", true))
	if s := v.live("it", session); s != 401 {
		t.Error("a disabled person:", s)
	}
	if v.starts() != starts {
		t.Fatal("something else started it")
	}
}

func TestStoppedOnPurposeStays(t *testing.T) {
	v := setup(t)
	ann := v.login("ann")
	session := v.enter(ann, "it")
	v.stopWatcher()
	i := v.e.instance("it")
	for name, stop := range map[string]func() error{
		"admin": func() error { return actions.Stop(t.Context(), v.db, v.manager, "it") },
		"restore": func() error {
			v.gone("it")
			return v.db.Record("instance restore it-x.tar.gz", "it")
		},
		"disk": func() error {
			i.mu.Lock()
			defer i.mu.Unlock()
			if !v.e.stopAndRecord(t.Context(), i, "it", "over its disk limit") {
				return errors.New("not stopped")
			}
			return nil
		},
	} {
		v.must(stop()) // also right after the start
		// Also after a restart of edge, which then knows nothing but the database.
		v.e.forget("it")
		v.refused(session, "was stopped")
		// A later backup or a try to open the page changes nothing.
		v.must(v.db.Record("instance backup", "it"))
		v.later()
		v.refused(session, "was stopped")
		v.ticket(ann, "it") // from the portal
		if s := v.live("it", session); s != 101 {
			t.Fatalf("%s: after opening it again: %d", name, s)
		}
		v.later()
		v.gone("it")
		if s := v.live("it", session); s != 101 {
			t.Fatalf("%s: a crash after that: %d", name, s)
		}
	}
}

// While an instance is being stopped, backed up or restored, a page waits: a backup brings the instance back itself.
func TestOpenPageWaitsForChange(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.stopWatcher()
	done, err := v.db.Changing("it")
	v.must(err)
	v.gone("it")
	v.later()
	starts := v.starts()
	if s := v.live("it", session); s != 503 || v.starts() != starts {
		t.Fatal("started during a change:", s)
	}
	v.want(v.get(it, versionPath, session), 503)
	done()
	if s := v.live("it", session); s != 101 {
		t.Fatal("after the change:", s)
	}
}

// All places are taken: an open page alone pushes nobody out, a person does.
func TestOpenPageMakesNoRoom(t *testing.T) {
	v := setup(t)
	ann := v.login("ann")
	session := v.enter(ann, "it")
	v.stopWatcher()
	v.gone("it")
	v.later()
	v.manager.set(func() { v.manager.running["legal"], v.manager.max = "earlier", 1 })
	v.unused("legal", 2*v.e.idle)
	v.refused(session, "Too many instances")
	v.ticket(ann, "it")
	if v.manager.count(&v.manager.stops) != 1 {
		t.Fatal("a person got no place")
	}
}

// After a reboot all open pages come back at once.
func TestFewStartsAtOnce(t *testing.T) {
	v := setup(t)
	v.stopWatcher()
	ann, ids := v.login("ann"), []string{"a1", "a2", "a3", "a4", "a5"}
	sessions := map[string]string{}
	for _, id := range ids {
		v.must(v.db.CreateInstance(id, id, false))
		v.must(v.db.AddMember(id, "ann", false))
		v.manager.set(func() { v.manager.running[id] = "earlier" })
		sessions[id] = v.enter(ann, id)
	}
	v.e.startWait = 10 * time.Millisecond
	hold := make(chan struct{})
	v.manager.set(func() { v.manager.startHold = hold })
	for _, id := range ids {
		v.gone(id)
	}
	v.later()
	// Those that wait for their own start would hold this up, so only the first try of each.
	for _, id := range ids {
		if s := v.live(id, sessions[id]); s != 503 {
			t.Fatal(id, s)
		}
	}
	v.e.mu.Lock()
	going := 0
	for _, s := range v.e.starts {
		if !s.finished() {
			going++
		}
	}
	v.e.mu.Unlock()
	if going != reconnectStarts {
		t.Fatal("starts at once:", going)
	}
	close(hold)
	eventually(t, func() bool {
		return !slices.ContainsFunc(ids, func(id string) bool { return v.live(id, sessions[id]) != 101 })
	})
}

func TestProgramsKeepInstanceRunning(t *testing.T) {
	v := setup(t)
	v.stopWatcher()
	i := v.e.instance("it")
	check := func(workers, programs int, unused time.Duration) (running bool) {
		v.manager.set(func() {
			v.manager.running["it"], v.manager.workers, v.manager.programs = "x", workers, programs
		})
		v.unused("it", unused)
		i.mu.Lock()
		defer i.mu.Unlock()
		v.e.stopIdle(t.Context(), i, "it")
		v.manager.set(func() { _, running = v.manager.running["it"] })
		return running
	}
	for name, c := range map[string]struct {
		workers, programs int
		unused            time.Duration
		stays             bool
	}{
		"nothing runs":             {0, 0, 2 * time.Hour, false},
		"a program":                {0, 1, 2 * time.Hour, true},
		"a program, nearly 12 h":   {0, 1, 12*time.Hour - time.Minute, true},
		"a program after 12 hours": {0, 1, 12*time.Hour + time.Minute, false},
		"an agent after 12 hours":  {1, 2, 13 * time.Hour, true},
		"unknown, the first time":  {0, -1, 2 * time.Hour, true},
	} {
		i.unread.Store(0)
		if got := check(c.workers, c.programs, c.unused); got != c.stays {
			t.Errorf("%s: goes on %t", name, got)
		}
	}
	i.unread.Store(0)
	if check(0, -1, 2*time.Hour); !check(0, -1, 2*time.Hour) || check(0, -1, 2*time.Hour) {
		t.Error("unknown programs: not stopped at the third look")
	}
	// Looking is no use of it, and comes again only after another idle period.
	check(0, 1, 2*time.Hour)
	if v.e.due(i) || time.Since(v.e.unusedSince(i)) < time.Hour {
		t.Error("the idle check counts as a use, or looks again at once")
	}
}

// Firefox lets Pi Roam's service worker pass a page visit on, which then no longer looks like one.
func TestPageVisitInFirefox(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.stopWatcher()
	v.gone("it")
	starts := v.starts()
	sameOrigin, html := header("Sec-Fetch-Mode", "same-origin"), header("Accept", "text/html,*/*;q=0.8")
	upgrade := header("Upgrade-Insecure-Requests", "1")
	v.want(v.get(it, "/", session, sameOrigin, html), 503)
	v.want(v.get(it, "/", session, sameOrigin, upgrade), 503)
	v.want(v.get(it, "/", session, header("Sec-Fetch-Mode", "cors"), html, upgrade), 503)
	if v.starts() != starts {
		t.Fatal("a script's request started it")
	}
	v.want(v.get(it, "/", session, sameOrigin, html, upgrade), 200)
	v.must(actions.Stop(t.Context(), v.db, v.manager, "it"))
	if page := text(v.want(v.get(it, "/", session, sameOrigin, html, upgrade), 503)); !strings.Contains(page, `href="https://`+host+`/"`) {
		t.Fatal("no way on:", page)
	}
}

// An open page may not start the instance just now. Someone who loads a page may.
func TestOpenPageKeepsNobodyOut(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it") // started just now
	v.stopWatcher()
	v.gone("it")
	if s := v.live("it", session); s != 503 {
		t.Fatal(s)
	}
	v.want(v.get(it, "/", session, navigate), 200)

	// A stop that was cut off leaves its mark.
	_, err := v.db.Changing("it")
	v.must(err)
	v.gone("it")
	v.later()
	if s := v.live("it", session); s != 503 {
		t.Fatal(s)
	}
	v.want(v.get(it, "/", session, navigate), 200)
}

func TestKeepRunningComesBackAfterStop(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.stopWatcher()
	v.must(v.db.SetKeepRunning("it", true))
	v.must(actions.Stop(t.Context(), v.db, v.manager, "it"))
	v.want(v.get(it, versionPath, session), 503) // not told that it stays stopped
	v.later()
	if s := v.live("it", session); s != 101 {
		t.Fatal(s)
	}
}

// A start that takes longer than edge waits for it is a start all the same.
func TestLateStartCounts(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.stopWatcher()
	stopped := func() (yes bool) {
		yes, err := v.db.StoppedOnPurpose("it")
		v.must(err)
		return yes
	}
	v.must(actions.Stop(t.Context(), v.db, v.manager, "it"))
	v.manager.set(func() { v.manager.running["it"] = "late" })

	// While it is being stopped again, that it runs says nothing.
	done, err := v.db.Changing("it")
	v.must(err)
	v.want(v.get(it, "/api", session), 200)
	if !stopped() {
		t.Fatal("a run that is being stopped counts as a start")
	}
	done()
	v.e.forget("it")
	v.want(v.get(it, "/api", session), 200)
	if stopped() {
		t.Fatal("still counts as stopped on purpose")
	}
	v.gone("it")
	v.later()
	if s := v.live("it", session); s != 101 {
		t.Fatal("after a crash:", s)
	}
}

// The instance still runs when a page asks for it, and is stopped before the manager gets to that.
func TestStopOvertakesOpenPage(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.stopWatcher()
	for name, want := range map[string]func() *http.Response{
		"a request": func() *http.Response { return v.get(it, "/api", session) },
		"a visit":   func() *http.Response { return v.get(it, "/", session, navigate) },
	} {
		v.manager.set(func() {
			v.manager.running["it"] = "x"
			v.manager.queued = func() { v.must(actions.Stop(t.Context(), v.db, v.manager, "it")) }
		})
		v.e.forget("it")
		starts := v.starts()
		if res := want(); res.StatusCode != 503 || v.starts() != starts {
			t.Errorf("%s: status %d, %d starts", name, res.StatusCode, v.starts()-starts)
		}
	}
}

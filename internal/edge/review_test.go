package edge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/actions"
	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

func text(res *http.Response) string {
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

// One client's logins with random names never take all four password checks.
func TestLoginsPerClient(t *testing.T) {
	var c clients
	ctx := context.Background()
	var one func()
	for range checksPerClient {
		release, ok := c.acquire(ctx, "a")
		if !ok {
			t.Fatal("no turn")
		}
		one = release
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, ok := c.acquire(short, "a"); ok || checksPerClient >= cap(newEdge(config{}).hashing) {
		t.Fatal("one client can take every check")
	}
	if _, ok := c.acquire(ctx, "b"); !ok {
		t.Fatal("another client waits")
	}
	one()
	if _, ok := c.acquire(ctx, "a"); !ok {
		t.Fatal("no turn after release")
	}
	for range waitingPerClient - checksPerClient {
		go c.acquire(ctx, "a")
	}
	eventually(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.gates["a"].users == waitingPerClient })
	if _, ok := c.acquire(ctx, "a"); ok {
		t.Fatal("waiting without end")
	}

	for _, x := range []struct{ remote, forwarded, want string }{
		{"172.18.0.2:5", "", "172.18.0.2"},
		{"172.18.0.2:5", "6.6.6.6, 203.0.113.9", "203.0.113.9"},
		{"172.18.0.2:5", "2001:db8:1:2:3::4", "2001:db8:1:2::/64"},
	} {
		r := httptest.NewRequest("POST", "/login", nil)
		r.RemoteAddr = x.remote
		if x.forwarded != "" {
			r.Header.Set("X-Forwarded-For", x.forwarded)
		}
		if got := clientAddress(r); got != x.want {
			t.Error(x, got)
		}
	}
}

func TestPortalOnlyForTheProxy(t *testing.T) {
	v := setup(t, func(c *config) { c.front = "192.0.2.1" }) // not where the test comes from
	for _, p := range []string{"/", "/login", "/oidc/login", "/admin"} {
		v.want(v.do("GET", host, p, ""), 404)
	}
	v.want(v.do("POST", host, "/login", url.Values{"name": {"ann"}, "password": {password}}.Encode(), portalOrigin,
		header("X-Forwarded-For", "192.0.2.1")), 404)
	v.want(v.do("GET", "edge:8080", "/healthz", ""), 200)
	v.e.front = "127.0.0.1"
	v.login("ann")
}

func TestDefaultPortNamed(t *testing.T) {
	v := setup(t, func(c *config) { c.host = "ar.test" })
	for _, h := range []string{"ar.test", "ar.test:443", "AR.test:443"} {
		v.want(v.do("GET", h, "/", ""), 200)
	}
	v.want(v.do("GET", "it.ar.test:443", "/", ""), 401)
	v.want(v.do("GET", "ar.test:8443", "/", ""), 404)
}

func TestStartingPage(t *testing.T) {
	v := setup(t)
	v.e.startWait, v.e.startHold = 30*time.Millisecond, 30*time.Millisecond
	ann, bob := v.login("ann"), v.login("bob")
	get := func(session string) *http.Response {
		return v.do("GET", host, "/open/it", "", cookie(portalCookie, session))
	}
	post := func() *http.Response {
		return v.do("POST", host, "/open/it", "", portalOrigin, cookie(portalCookie, ann))
	}

	// Without a start of their own, a GET starts nothing.
	res := v.want(get(ann), 303)
	if res.Header.Get("Location") != "/" || v.manager.count(&v.manager.ensures) != 0 {
		t.Fatal("a GET started something")
	}
	hold := make(chan struct{})
	v.manager.set(func() { v.manager.startHold = hold })
	for _, res := range []*http.Response{post(), get(ann), get(ann), post()} {
		page := text(v.want(res, 200))
		if !strings.Contains(page, `http-equiv="refresh" content="2;url=/open/it"`) || strings.Contains(page, "<script") || strings.Contains(page, `name="t"`) {
			t.Fatal(page)
		}
	}
	v.want(get(bob), 404)
	v.want(v.do("GET", host, "/open/it", ""), 200) // the login page
	close(hold)
	eventually(t, func() bool { return strings.Contains(text(get(ann)), `name="t"`) })
	v.e.startWait = time.Minute // the ticket below is a new start, which must not show the starting page
	if n := v.manager.count(&v.manager.ensures); n != 1 {
		t.Fatal("starts:", n)
	}
	ticket := v.ticket(ann, "it")
	res = v.want(v.do("POST", it, enterPath, "t="+ticket, portalOrigin), 303)
	session := res.Cookies()[0].Value

	// A page visit to a stopped instance shows the same, and its refresh goes on to the instance.
	v.e.startWait = 30 * time.Millisecond
	v.manager.set(func() { delete(v.manager.running, "it"); v.manager.startHold = make(chan struct{}) })
	v.e.forget("it")
	for range 3 {
		res = v.want(v.get(it, "/x?y=1", session, navigate), 200)
		if page := text(res); !strings.Contains(page, `http-equiv="refresh" content="2"`) || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal(page)
		}
	}
	v.want(v.get(it, stylePath, session), 200)
	v.manager.set(func() { close(v.manager.startHold) })
	v.e.startWait = time.Minute
	eventually(t, func() bool { return text(v.get(it, "/", session, navigate)) == "from instance" })
	if n := v.manager.count(&v.manager.ensures); n != 2 {
		t.Fatal("starts:", n)
	}
}

// The starting page's reload is answered as soon as the start ends. A click during the start gets the page at once.
func TestStartingPageReloadWaits(t *testing.T) {
	v := setup(t)
	ann := v.login("ann")
	session := v.enter(ann, "it")
	v.e.startWait, v.e.startHold = 10*time.Millisecond, time.Minute
	for _, reload := range []func() *http.Response{
		func() *http.Response { return v.do("GET", host, "/open/it", "", cookie(portalCookie, ann)) },
		func() *http.Response { return v.get(it, "/", session, navigate) },
	} {
		hold := make(chan struct{})
		v.manager.set(func() { delete(v.manager.running, "it"); v.manager.startHold = hold })
		v.e.forget("it")
		for range 2 {
			page := text(v.want(v.do("POST", host, "/open/it", "", portalOrigin, cookie(portalCookie, ann)), 200))
			if !strings.Contains(page, "refresh") || strings.Contains(page, "memory ran out") {
				t.Fatal(page)
			}
		}
		v.manager.set(func() {
			v.manager.health = map[string]managerapi.Health{"it": {Ended: true, OutOfMemory: time.Now().UTC().Format(time.RFC3339)}}
		})
		if page := text(v.do("POST", host, "/open/it", "", portalOrigin, cookie(portalCookie, ann))); !strings.Contains(page, "because memory ran out") {
			t.Fatal(page)
		}
		v.manager.set(func() { v.manager.health = nil })
		answer := make(chan string)
		go func() { answer <- text(reload()) }()
		select {
		case page := <-answer:
			t.Fatal("answered before the start ended: ", page)
		case <-time.After(100 * time.Millisecond):
		}
		close(hold)
		if page := <-answer; !strings.Contains(page, `name="t"`) && page != "from instance" {
			t.Fatal(page)
		}
	}
}

func TestStartFails(t *testing.T) {
	v := setup(t)
	v.e.startWait = 0
	ann := v.login("ann")
	for code, want := range map[string]string{
		managerapi.CodeCapacity: "Too many instances", managerapi.CodeDisk: "disk is almost full", managerapi.CodeInternal: "not available",
		managerapi.CodeNetwork: "no free network", managerapi.CodeRestore: "restored from a backup",
	} {
		v.manager.set(func() { v.manager.err = &managerapi.Error{Code: code, Message: "x"} })
		v.do("POST", host, "/open/it", "", portalOrigin, cookie(portalCookie, ann))
		var page string
		eventually(t, func() bool {
			res := v.do("GET", host, "/open/it", "", cookie(portalCookie, ann))
			page = text(res)
			return res.StatusCode == 503
		})
		if !strings.Contains(page, want) || strings.Contains(page, "refresh") {
			t.Fatal(code, page)
		}
	}
}

// The workers of an instance can't be read: it is stopped after several idle periods, not the first.
func TestIdleStopUnreadWorkers(t *testing.T) {
	v := setup(t, idle(300*time.Millisecond))
	// The watcher may have seen it before start, and the idle time counts from then.
	start := time.Now()
	v.e.touch(v.e.instance("it"))
	v.manager.set(func() { v.manager.workers = -1; v.manager.running["it"] = "x" })
	eventually(t, func() bool { return v.manager.count(&v.manager.stops) == 1 })
	if took := time.Since(start); took < 2*v.e.idle {
		t.Fatal("stopped at once:", took)
	}
}

// Stopped instances are asked about together, not one by one.
func TestNoQuestionsAboutStopped(t *testing.T) {
	v := setup(t, idle(100*time.Millisecond))
	eventually(t, func() bool { return v.manager.count(&v.manager.lists) > 2 })
	if n := v.manager.count(&v.manager.asked); n != 0 {
		t.Fatal("asked one by one:", n)
	}
	v.manager.set(func() { v.manager.lists = 0 })
	ann := v.boss()
	for _, p := range []string{"/", "/admin", "/admin/instances"} {
		v.view(ann, p, 200)
	}
	if v.manager.count(&v.manager.asked) != 0 {
		t.Fatal("a page asked one by one")
	}
}

// A restart by a command, which is another process, must be synced before anything else gets through.
func TestRestartByCommand(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	syncs := func() int { v.mu.Lock(); defer v.mu.Unlock(); return len(v.syncs) }
	v.want(v.get(it, "/api", session), 200)
	before := syncs()

	v.mu.Lock()
	v.syncFail = true // the new run can't be told the members
	v.mu.Unlock()
	if _, err := actions.Restart(t.Context(), v.db, v.manager, &store.Job{Instance: "it"}); err != nil {
		t.Fatal(err)
	}
	v.want(v.get(it, "/api", session), 503)
	v.mu.Lock()
	v.syncFail = false
	v.mu.Unlock()
	v.want(v.get(it, "/api", session), 200)
	if syncs() <= before {
		t.Fatal("no sync before the request")
	}

	// While one goes on, every request asks how the instance is.
	done, err := v.db.Changing("it")
	v.must(err)
	v.manager.set(func() { v.manager.running["it"] = "new run" })
	before = syncs()
	v.want(v.get(it, "/api", session), 200)
	if syncs() <= before {
		t.Fatal("not synced during the change")
	}
	done()
}

// A cancelled backup goes on in the manager, which starts the instance again when it is done.
func TestCancelledBackupByCommand(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.manager.set(func() { v.manager.hold = make(chan struct{}) })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := actions.Backup(ctx, v.db, v.manager, "it"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	v.want(v.get(it, "/api", session), 200) // still the old run

	v.mu.Lock()
	v.syncFail = true // the new run can't be told the members
	v.mu.Unlock()
	v.manager.set(func() { v.manager.running["it"] = "new run" })
	v.want(v.get(it, "/api", session), 503)
	v.mu.Lock()
	v.syncFail = false
	v.mu.Unlock()
	v.want(v.get(it, "/api", session), 200)
}

func TestRestartDoesNotStartAgain(t *testing.T) {
	v := setup(t)
	v.manager.set(func() { v.manager.running["it"], v.manager.running["legal"], v.manager.max = "x", "x", 1 })
	v.must(v.e.startJob("it", "restart", "ann", nil))
	v.settled()
	if j := v.job("it"); j.State != "failed" || !strings.Contains(j.Message, "was stopped") || strings.Contains(j.Message, "programs") {
		t.Fatal(j)
	}
}

func TestResumeWaitsForManager(t *testing.T) {
	v := setup(t)
	v.e.retry = time.Millisecond
	_, err := v.db.AddJob("it", "delete", "ann")
	v.must(err)
	v.manager.set(func() { v.manager.downFor = 100 }) // more than any fixed number of tries
	v.must(v.e.resumeJobs())
	v.settled()
	if v.manager.count(&v.manager.removes) != 1 || v.manager.count(&v.manager.downFor) != 0 {
		t.Fatal("did not wait")
	}
}

func TestDeleteReleasesKey(t *testing.T) {
	v := setup(t)
	keys := v.e.keyStore.(*fakeKeys)
	assigned := func(id string) string { keys.mu.Lock(); defer keys.mu.Unlock(); return keys.assigned[id] }
	ann := v.boss()
	v.done(ann, "/admin/keys", "instance", "it", "key", "team")
	v.done(ann, "/admin/instances/it/delete", "confirm", "it")
	v.settled()
	if assigned("it") != aikeys.Default || v.job("it").State != "done" {
		t.Fatal(assigned("it"), v.job("it"))
	}
	v.logged("ann: key assign default it")

	// A failure does not block the deletion, and the keys page releases it later.
	v.done(ann, "/admin/keys", "instance", "legal", "key", "team")
	keys.mu.Lock()
	keys.err = errors.New("egress is down")
	keys.mu.Unlock()
	v.done(ann, "/admin/instances/legal/delete", "confirm", "legal")
	v.settled()
	if j := v.job("legal"); j.State != "done" || !strings.Contains(j.Message, "could not be released") {
		t.Fatal(j)
	}
	keys.mu.Lock()
	keys.err, keys.assigned["legal"] = nil, "team"
	keys.mu.Unlock()
	if page := v.view(ann, "/admin/keys", 200); !strings.Contains(page, "legal (no such instance)") {
		t.Fatal(page)
	}
	if at := v.done(ann, "/admin/keys", "instance", "legal", "key", "default"); at != "/admin/keys?done=released" || assigned("legal") != "default" {
		t.Fatal(at)
	}
	if status, _ := v.post(ann, "/admin/keys", "instance", "legal", "key", "team"); status != 400 {
		t.Fatal("gave a key to an instance that is not there")
	}
}

func TestDiskWarning(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	for free, want := range map[int64]string{90: "", 9: "Backups are refused now. Below 5.0 GB no instance starts", 4: "No instance starts now, and backups"} {
		v.manager.set(func() { v.manager.limits = managerapi.Limits{DiskFree: free << 30, DiskTotal: 100 << 30} })
		if page := v.view(ann, "/admin", 200); strings.Contains(page, "nearly full") != (want != "") || !strings.Contains(page, want) {
			t.Fatal(free, page)
		}
	}
}

func TestUserNamesInAudit(t *testing.T) {
	v := setup(t)
	v.must(v.db.AddMember("legal", "BOB", false))
	_, err := v.db.RemoveMember("legal", "Bob", false)
	v.must(err)
	v.must(v.db.SetDisabled("BoB", true))
	v.must(v.db.SetDisabled("BOB", false))
	v.must(v.db.SetPassword("Bob", password))
	v.logged("command line: member add admin=false legal bob", "command line: member remove legal bob",
		"command line: user disable bob", "command line: user enable bob", "command line: user passwd bob")
}

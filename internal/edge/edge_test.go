package edge

import (
	"bufio"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

const host, password = "ar.test:8443", "correct horse battery"

type fakeManager struct {
	mu                   sync.Mutex
	running              map[string]string
	workers              int
	ensures, stops, runs int
	err                  error
	backups, removes     int
	hold                 chan struct{} // if set, a backup waits for it
	startHold            chan struct{} // if set, a start waits for it
	limits               managerapi.Limits
	downFor, asked       int // Limits fails this often; Status calls so far
	lists                int
	onList               func() // called by List, with mu held
	backupErr            error
	max                  int // if set, so many may run
	programs             int
	lacks                string // what a start beyond max is refused for, if not capacity
	usage                map[string]managerapi.Usage
	measured             int           // Usage calls so far
	measuring, most      int           // Usage calls now, and the most at once
	slow                 time.Duration // what a Usage call takes
	usageErr             error
	reach                int                         // if set, a Usage call has time for so many, and skips the others
	reached              []string                    // by the last Usage call
	queued               func()                      // called by Ready before its turn comes
	onStop               func()                      // called by Stop, with mu held
	still                map[string]managerapi.Usage // what UsageStill finds; an error if it is not there
	health               map[string]managerapi.Health
	healthErr            error
	held                 []string // whose programs were held for that
}

func (m *fakeManager) UsageStill(_ context.Context, id string) (managerapi.Usage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.held = append(m.held, id)
	u, ok := m.still[id]
	if !ok {
		return u, errors.New("no answer")
	}
	return u, nil
}

func (m *fakeManager) Usage(ctx context.Context, ids ...string) (map[string]managerapi.Usage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.measured++
	m.measuring++
	m.most = max(m.most, m.measuring)
	defer func() { m.measuring-- }()
	if m.slow > 0 {
		m.mu.Unlock()
		select {
		case <-time.After(m.slow):
		case <-ctx.Done():
		}
		m.mu.Lock()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	all := map[string]managerapi.Usage{}
	m.reached = nil
	for n, id := range ids {
		if m.reach > 0 && n >= m.reach {
			all[id] = managerapi.Usage{Skipped: true}
			continue
		}
		m.reached = append(m.reached, id)
		if u, ok := m.usage[id]; ok {
			all[id] = u
		}
	}
	return all, cmp.Or(m.usageErr, m.err)
}

func (m *fakeManager) status(id string) managerapi.Status {
	if at, ok := m.running[id]; ok {
		return managerapi.Status{ID: id, State: managerapi.Running, StartedAt: at, Workers: m.workers, Programs: m.programs}
	}
	return managerapi.Status{ID: id, State: managerapi.Stopped}
}

func (m *fakeManager) Status(_ context.Context, id string) (managerapi.Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked++
	return m.status(id), m.err
}

func (m *fakeManager) List(context.Context) (map[string]managerapi.Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lists++
	if m.onList != nil {
		m.onList()
	}
	all := map[string]managerapi.Status{}
	for id := range m.running {
		all[id] = managerapi.Status{ID: id, State: managerapi.Running, Workers: -1}
	}
	return all, m.err
}

func (m *fakeManager) Health(context.Context) (map[string]managerapi.Health, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.health), cmp.Or(m.healthErr, m.err)
}

func (m *fakeManager) StatusWithWorkers(ctx context.Context, id string) (managerapi.Status, error) {
	return m.Status(ctx, id)
}

func (m *fakeManager) Ensure(ctx context.Context, id string) (managerapi.Status, error) {
	m.mu.Lock()
	hold := m.startHold
	m.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return managerapi.Status{}, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.max > 0 && m.running[id] == "" && len(m.running) >= m.max {
		return managerapi.Status{}, &managerapi.Error{Status: 503, Code: cmp.Or(m.lacks, managerapi.CodeCapacity)}
	}
	if m.err != nil {
		return managerapi.Status{}, m.err
	}
	if _, ok := m.running[id]; !ok {
		m.runs++
		m.running[id] = strings.Repeat("x", m.runs)
	}
	m.ensures++
	return m.status(id), nil
}

func (m *fakeManager) Ready(ctx context.Context, id string) (managerapi.Status, error) {
	m.mu.Lock()
	queued := m.queued
	m.mu.Unlock()
	if queued != nil {
		queued()
	}
	if s, err := m.Status(ctx, id); err != nil || s.State != managerapi.Running {
		return s, err
	}
	return m.Ensure(ctx, id)
}

func (m *fakeManager) Stop(_ context.Context, id string) (managerapi.Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stops++
	delete(m.running, id)
	if m.onStop != nil {
		m.onStop()
	}
	return m.status(id), nil
}

func (m *fakeManager) Backup(ctx context.Context, id string) (managerapi.BackupFile, error) {
	m.mu.Lock()
	hold := m.hold
	m.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return managerapi.BackupFile{}, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.backups++
	return managerapi.BackupFile{File: id + "-x.tar.gz"}, m.backupErr
}

func (m *fakeManager) Remove(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removes++
	delete(m.running, id)
	return m.err
}

func (m *fakeManager) Limits(context.Context) (managerapi.Limits, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.downFor > 0 {
		m.downFor--
		return managerapi.Limits{}, errors.New("connection refused")
	}
	l := m.limits
	l.MaxRunning = 7
	return l, nil
}

func (m *fakeManager) set(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f()
}

func (m *fakeManager) count(p *int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *p
}

type env struct {
	t       *testing.T
	e       *edge
	db      *store.Store
	manager *fakeManager
	url     string
	ahead   atomic.Int64 // how far the store's clock is ahead
	// stopWatcher ends edge's background work, for a test that it would disturb.
	stopWatcher func()

	mu       sync.Mutex
	last     *http.Request // the last proxied request the backend saw
	syncs    [][]string
	projects []map[string]string // with each sync
	syncFail bool
}

func setup(t *testing.T, change ...func(*config)) *env {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	v := &env{t: t, db: db, manager: &fakeManager{running: map[string]string{}}}
	// Set now: the watcher reads the clock, so a test moves v.ahead and does not replace it.
	db.Now = func() time.Time { return time.Now().Add(time.Duration(v.ahead.Load())) }

	backend := httptest.NewServer(http.HandlerFunc(v.backend))
	t.Cleanup(backend.Close)
	c := config{
		secret: keys.Secret(strings.Repeat("s", 32)), host: host, idle: time.Hour, store: db,
		manager: v.manager, keyStore: &fakeKeys{assigned: map[string]string{}}, backend: func(string) string { return backend.URL },
	}
	for _, f := range change {
		f(&c)
	}
	v.e = newEdge(c)
	v.e.startWait = time.Minute // a slow machine must not get the starting page; tests about it set their own
	front := httptest.NewServer(v.e)
	t.Cleanup(front.Close)
	v.url = front.URL

	for _, name := range []string{"ann", "bob"} {
		v.must(db.AddUser(name, "", password))
	}
	v.must(db.CreateInstance("it", "IT", false))
	v.must(db.CreateInstance("legal", "Legal", false))
	v.must(db.AddMember("it", "ann", false))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); v.e.watch(ctx, 50*time.Millisecond) }()
	v.stopWatcher = func() {
		cancel()
		<-done
		v.e.mu.Lock()
		all := slices.Collect(maps.Values(v.e.instances))
		v.e.mu.Unlock()
		// The watcher took these locks before it ended, and what it began may still hold them.
		for _, i := range all {
			i.mu.Lock()
			i.mu.Unlock()
		}
	}
	t.Cleanup(func() {
		cancel()
		<-done
		v.e.jobs.stop()
		v.e.jobs.wg.Wait()
		v.e.closeAll()
		time.Sleep(50 * time.Millisecond)
	})
	return v
}

func (v *env) must(err error) {
	v.t.Helper()
	if err != nil {
		v.t.Fatal(err)
	}
}

func (v *env) backend(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if r.URL.Path == bridgePath+"sync" {
		if v.syncFail || r.Host != internalHost {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var body struct{ Note string }
		json.NewDecoder(r.Body).Decode(&body)
		payload, _, _ := strings.Cut(body.Note, ".")
		raw, _ := base64.RawURLEncoding.DecodeString(payload)
		var claims struct {
			Members  []string
			Projects map[string]string
		}
		json.Unmarshal(raw, &claims)
		v.projects = append(v.projects, claims.Projects)
		v.syncs = append(v.syncs, claims.Members)
		return
	}
	v.last = r.Clone(context.Background())
	if r.Header.Get("Upgrade") != "" {
		c, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		buf.Flush()
		go func() { defer c.Close(); io.Copy(c, buf) }()
		return
	}
	if r.URL.Path == "/moved" {
		w.Header().Add("Set-Cookie", instanceCookie+"=evil; Path=/")
		w.Header().Add("Set-Cookie", "theme=dark")
		w.Header().Add("Set-Cookie", "wide=1; Domain=example.com")
		w.Header().Set("Clear-Site-Data", `"cookies"`)
		w.Header().Set("Location", "http://"+internalHost+"/there?a=1")
		w.Header().Set("Content-Security-Policy", "script-src https://"+internalHost+"/x/; connect-src wss://"+internalHost)
		w.WriteHeader(http.StatusFound)
		return
	}
	if n, _ := strconv.Atoi(r.FormValue("header")); n > 0 {
		w.Header().Set("X-Long", strings.Repeat("x", n))
	}
	io.WriteString(w, "from instance")
}

type opt func(*http.Request)

func header(k, val string) opt { return func(r *http.Request) { r.Header.Add(k, val) } }
func cookie(name, val string) opt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: val}) }
}

var navigate = header("Sec-Fetch-Mode", "navigate")

func (v *env) do(method, h, path, body string, opts ...opt) *http.Response {
	v.t.Helper()
	req, err := http.NewRequest(method, v.url+path, strings.NewReader(body))
	v.must(err)
	req.Host = h
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, o := range opts {
		o(req)
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	v.must(err)
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	res.Body = io.NopCloser(strings.NewReader(string(b)))
	return res
}

func (v *env) want(res *http.Response, status int) *http.Response {
	v.t.Helper()
	if res.StatusCode != status {
		b, _ := io.ReadAll(res.Body)
		v.t.Fatalf("status %d, want %d: %s", res.StatusCode, status, b)
	}
	return res
}

var portalOrigin = header("Origin", "https://"+host)

func (v *env) login(name string) string {
	v.t.Helper()
	res := v.want(v.do("POST", host, "/login", url.Values{"name": {name}, "password": {password}}.Encode(), portalOrigin), 303)
	c := res.Cookies()[0]
	if c.Name != "__Host-agentruntime" || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" {
		v.t.Fatalf("portal cookie %v", c)
	}
	return c.Value
}

func (v *env) ticket(session, id string) string {
	v.t.Helper()
	res := v.want(v.do("POST", host, "/open/"+id, "", portalOrigin, cookie(portalCookie, session)), 200)
	page, _ := io.ReadAll(res.Body)
	m := regexp.MustCompile(`action="https://` + id + `\.` + host + enterPath + `"><input type="hidden" name="t" value="([A-Z0-9]+)"`).FindSubmatch(page)
	if m == nil {
		v.t.Fatalf("no form in %s", page)
	}
	return string(m[1])
}

// enter returns the instance cookie of a member who opened the instance.
func (v *env) enter(session, id string) string {
	v.t.Helper()
	res := v.want(v.do("POST", id+"."+host, enterPath, "t="+v.ticket(session, id), portalOrigin), 303)
	if !strings.HasPrefix(res.Header.Get("Location"), bridgePath+"#") {
		v.t.Fatalf("redirected to %s", res.Header.Get("Location"))
	}
	return res.Cookies()[0].Value
}

const it = "it." + host

func (v *env) get(h, path, session string, opts ...opt) *http.Response {
	v.t.Helper()
	return v.do("GET", h, path, "", append(opts, cookie(instanceCookie, session))...)
}

func TestAccess(t *testing.T) {
	v := setup(t)
	ann, bob := v.login("ann"), v.login("bob")
	v.want(v.do("POST", host, "/open/it", "", portalOrigin, cookie(portalCookie, bob)), 404)
	v.want(v.do("POST", host, "/open/legal", "", portalOrigin, cookie(portalCookie, ann)), 404)
	if v.manager.count(&v.manager.ensures) != 0 {
		t.Fatal("a refused open started an instance")
	}

	session := v.enter(ann, "it")
	v.want(v.get(it, "/", session), 200)
	v.want(v.get("legal."+host, "/", session), 401)
	v.want(v.do("GET", it, "/", ""), 401)
	res := v.want(v.do("GET", it, "/", "", navigate), 303)
	if res.Header.Get("Location") != "https://"+host+"/" {
		t.Fatal(res.Header.Get("Location"))
	}
	if res := v.want(v.get(it, "/", session), 200); res.Header.Get("Content-Security-Policy") != "" {
		t.Fatal("portal headers on an instance response")
	}
	v.want(v.get(it, "/_agentruntime/other", session), 404)

	page := v.want(v.do("GET", host, "/", "", cookie(portalCookie, ann)), 200)
	body, _ := io.ReadAll(page.Body)
	if !strings.Contains(string(body), `action="/open/it"`) || strings.Contains(string(body), "legal") {
		t.Fatalf("list: %s", body)
	}
	if !strings.Contains(page.Header.Get("Content-Security-Policy"), "form-action 'self' https://*."+host) {
		t.Fatal("CSP")
	}

	// Logging out ends the instance session made from it.
	v.want(v.do("POST", host, "/logout", "", portalOrigin, cookie(portalCookie, ann)), 303)
	v.want(v.get(it, "/", session), 401)
}

func TestTickets(t *testing.T) {
	v := setup(t)
	ann := v.login("ann")
	enter := func(h, ticket string) *http.Response {
		return v.want(v.do("POST", h, enterPath, "t="+ticket, portalOrigin), 303)
	}

	ticket := v.ticket(ann, "it")
	// A ticket sent to someone as a link, or posted by another site or instance, stays unused.
	for _, res := range []*http.Response{
		v.do("GET", it, enterPath+"?t="+ticket, "", navigate),
		v.do("POST", it, enterPath, "t="+ticket),
		v.do("POST", it, enterPath, "t="+ticket, header("Origin", "null")),
		v.do("POST", it, enterPath, "t="+ticket, header("Origin", "https://legal."+host)),
		v.do("POST", it, enterPath, "t="+ticket, header("Origin", "https://"+it)),
	} {
		if len(res.Cookies()) != 0 {
			t.Fatalf("a ticket worked without the portal: %d", res.StatusCode)
		}
	}
	if len(enter("legal."+host, ticket).Cookies()) != 0 {
		t.Fatal("ticket worked on another instance")
	}
	if len(enter(it, ticket).Cookies()) != 1 {
		t.Fatal("ticket refused")
	}
	if len(enter(it, ticket).Cookies()) != 0 {
		t.Fatal("ticket worked twice")
	}

	ticket = v.ticket(ann, "it")
	v.ahead.Store(int64(61 * time.Second))
	if len(enter(it, ticket).Cookies()) != 0 {
		t.Fatal("expired ticket worked")
	}
}

func TestPortalPosts(t *testing.T) {
	v := setup(t)
	ann := v.login("ann")
	for _, origin := range []string{"", "null", "https://" + it, "https://evil.test", "http://" + host} {
		for _, path := range []string{"/login", "/logout", "/open/it"} {
			opts := []opt{cookie(portalCookie, ann)}
			if origin != "" {
				opts = append(opts, header("Origin", origin))
			}
			v.want(v.do("POST", host, path, "name=ann&password="+password, opts...), 403)
		}
	}
	v.want(v.do("GET", "evil.test", "/", ""), 404)
	v.want(v.do("GET", "localhost:8080", "/healthz", ""), 200)
}

func TestLoginFailures(t *testing.T) {
	v := setup(t)
	try := func(name, pw string) (int, string) {
		res := v.do("POST", host, "/login", url.Values{"name": {name}, "password": {pw}}.Encode(), portalOrigin)
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	s1, b1 := try("ann", "wrong wrong wrong")
	s2, b2 := try("nobody", password)
	v.must(v.db.SetDisabled("bob", true))
	s3, b3 := try("bob", password)
	if s1 != 401 || s2 != 401 || s3 != 401 || b1 != b2 || b1 != b3 {
		t.Fatal("failures differ", s1, s2, s3)
	}
	for range 3 {
		try("ann", "wrong wrong wrong")
	}
	next := func(set ...time.Time) time.Time {
		v.e.throttle.mu.Lock()
		defer v.e.throttle.mu.Unlock()
		for _, at := range set {
			v.e.throttle.names["ann"].next = at
		}
		return v.e.throttle.names["ann"].next
	}
	before := time.Now()
	try("ann", "wrong wrong wrong") // the fifth failure
	if at := next(); at.Before(before.Add(time.Second)) || at.After(time.Now().Add(time.Second)) {
		t.Fatal("wait:", at.Sub(before))
	}
	// The wait is moved, not slept through: it could end before a slow machine's next attempt arrives.
	held := next(time.Now().Add(time.Hour))
	if s, _ := try("ann", password); s != 429 {
		t.Fatal("not slowed down:", s)
	}
	if !next().Equal(held) {
		t.Fatal("the refused attempt extended the wait")
	}
	if s, _ := try(" Ann	", password); s != 429 {
		t.Fatal("spaces around the name go around the wait:", s)
	}
	next(time.Now()) // the wait is over
	if s, _ := try("ann", password); s != 303 {
		t.Fatal("locked out:", s)
	}
	// Keyboards of phones add a space.
	if s, _ := try(" ann ", password); s != 303 {
		t.Fatal("a space around the name:", s)
	}
	if s, _ := try("ann", password+" "); s != 401 {
		t.Fatal("a space after the password:", s)
	}
	if log := v.log(); log[len(log)-1] != "ann: login " {
		t.Fatal(log)
	}
}

func TestForwardedRequest(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.want(v.get(it, "/a?q=1", session,
		header("Origin", "https://"+it), header("X-Forwarded-For", "1.2.3.4"), header("X-Forwarded-Port", "1"),
		header("Forwarded", "for=1"), header("Authorization", "Bearer pi"),
		cookie(portalCookie, "p"), cookie("pi", "keep")), 200)
	v.mu.Lock()
	r := v.last
	v.mu.Unlock()
	if r.Host != internalHost || r.Header.Get("Origin") != "https://"+internalHost || r.URL.RequestURI() != "/a?q=1" {
		t.Fatal(r.Host, r.Header.Get("Origin"), r.URL)
	}
	if got := r.Header.Get("Cookie"); got != "pi=keep" {
		t.Fatalf("cookies %q", got)
	}
	for name := range r.Header {
		if strings.HasPrefix(name, "X-Forwarded") || name == "Forwarded" {
			t.Fatal("forwarded", name)
		}
	}
	if r.Header.Get("Authorization") != "Bearer pi" {
		t.Fatal("Authorization dropped")
	}

	for _, origin := range []string{"https://evil.test", "null", "https://" + host, "https://legal." + host, "http://" + it} {
		v.want(v.get(it, "/", session, header("Origin", origin)), 403)
	}

	res := v.want(v.get(it, "/moved", session), 302)
	if got := res.Header.Get("Content-Security-Policy"); got != "script-src https://"+it+"/x/; connect-src wss://"+it {
		t.Fatal(got)
	}
	if res.Header.Get("Location") != "https://"+it+"/there?a=1" {
		t.Fatal(res.Header.Get("Location"))
	}
	if c := res.Header.Values("Set-Cookie"); len(c) != 1 || c[0] != "theme=dark" {
		t.Fatal(c)
	}
}

func TestOwnerLinkBlocked(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	for _, p := range []string{
		"/_pi-roam/sign-in/owner", "/_p4/sign-in/owner", "/_pi-roam/sign-in/owner/", "/_pi-roam/sign-in/owner/abc?x=1",
		"/_PI-ROAM/Sign-In/OWNER", "//_pi-roam//sign-in///owner", "/_pi-roam%2Fsign-in%2fowner", "/_pi-roam/sign-in/%6Fwner",
		"/_pi-roam/x/../sign-in/owner", "/_pi-roam/./sign-in/owner", "/_pi-roam/sign-in/owner/../x",
		"/_pi-roam/x/%2e%2e/sign-in/owner", "/_pi-roam%5Csign-in%5Cowner", "/x/..//_p4/sign-in/owner",
	} {
		v.want(v.get(it, p, session, navigate), 404)
	}
	v.want(v.get(it, "/_pi-roam/sign-in/ownership", session), 200)
}

// upgrade opens a WebSocket-like connection through edge.
func (v *env) upgrade(session string) (net.Conn, *bufio.Reader) {
	v.t.Helper()
	c, err := net.Dial("tcp", strings.TrimPrefix(v.url, "http://"))
	v.must(err)
	v.t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(5 * time.Second))
	_, err = io.WriteString(c, "GET /chord HTTP/1.1\r\nHost: "+it+"\r\nOrigin: https://"+it+
		"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nCookie: "+instanceCookie+"="+session+"\r\n\r\n")
	v.must(err)
	r := bufio.NewReader(c)
	res, err := http.ReadResponse(r, nil)
	v.must(err)
	v.want(res, 101)
	io.WriteString(c, "ping\n")
	if line, err := r.ReadString('\n'); line != "ping\n" {
		v.t.Fatal(line, err)
	}
	return c, r
}

func TestRevocationClosesConnections(t *testing.T) {
	for name, revoke := range map[string]func(*store.Store) error{
		"member removed":   func(db *store.Store) error { _, err := db.RemoveMember("it", "ann", false); return err },
		"user disabled":    func(db *store.Store) error { return db.SetDisabled("ann", true) },
		"password changed": func(db *store.Store) error { return db.SetPassword("ann", "another long password") },
		"instance deleted": func(db *store.Store) error { return db.DeleteInstance("it") },
		"store broken":     func(db *store.Store) error { return db.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			v := setup(t)
			session := v.enter(v.login("ann"), "it")
			c, r := v.upgrade(session)
			v.must(revoke(v.db))
			// Nothing else would close it, so the limit only has to end a failing test.
			c.SetDeadline(time.Now().Add(30 * time.Second))
			if _, err := r.ReadByte(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal("still open:", err)
			}
			if res := v.get(it, "/", session); res.StatusCode != 401 && res.StatusCode != 503 {
				t.Fatal("still allowed:", res.StatusCode)
			}
		})
	}
}

func TestRoleChangeIsExplained(t *testing.T) {
	v := setup(t)
	const why = "Your role in “IT” changed, so it closed."
	v.must(v.db.AddMember("it", "bob", false))
	ann, bob, elsewhere := v.login("ann"), v.login("bob"), v.login("ann")
	says := func(session string, want bool) {
		t.Helper()
		if page := v.page(session); strings.Contains(page, why) != want {
			t.Fatal("says why:", !want, page)
		}
	}
	inside := v.enter(ann, "it")
	v.enter(bob, "it")
	v.must(v.db.AddMember("it", "ann", false)) // the role they have
	says(ann, false)
	v.must(v.db.AddMember("it", "ann", true))
	v.want(v.get(it, "/", inside), 401)
	says(ann, true)
	says(ann, true) // also after a reload
	says(bob, false)
	says(elsewhere, false) // it was not open there
	v.enter(ann, "it")
	says(ann, false)
	v.must(v.db.AddMember("it", "ann", false))
	_, err := v.db.RemoveMember("it", "ann", false)
	v.must(err)
	v.must(v.db.AddMember("it", "ann", false))
	says(ann, false)
}

func TestSync(t *testing.T) {
	v := setup(t)
	ann := v.login("ann")
	v.syncFail = true
	v.want(v.do("POST", host, "/open/it", "", portalOrigin, cookie(portalCookie, ann)), 503)
	v.mu.Lock()
	v.syncFail = false
	v.mu.Unlock()
	session := v.enter(ann, "it")

	syncs := func() int { v.mu.Lock(); defer v.mu.Unlock(); return len(v.syncs) }
	if syncs() != 1 {
		t.Fatal("syncs:", syncs())
	}
	// A changed member list is told to the running instance without anyone asking.
	v.must(v.db.AddMember("it", "bob", true))
	eventually(t, func() bool { return syncs() == 2 })
	v.mu.Lock()
	if len(v.syncs[1]) != 2 {
		t.Fatal(v.syncs[1])
	}
	v.syncFail = true
	v.mu.Unlock()
	_, err := v.db.RemoveMember("it", "bob", false)
	v.must(err)
	v.want(v.get(it, "/", session), 503)
	v.mu.Lock()
	v.syncFail = false
	v.mu.Unlock()
	v.want(v.get(it, "/", session), 200)

	// A restart behind edge's back is noticed on the next page visit.
	before := syncs()
	v.manager.set(func() { v.manager.running["it"] = "restarted" })
	v.want(v.get(it, "/", session, navigate), 200)
	if syncs() != before+1 {
		t.Fatal("no sync after restart")
	}
}

func TestLimitedUsers(t *testing.T) {
	v := setup(t)
	id := func(name string) string {
		all, err := v.db.Users()
		v.must(err)
		return all[slices.IndexFunc(all, func(u store.User) bool { return u.Name == name })].ID
	}
	v.must(v.db.AddMember("it", "ann", true))
	v.must(v.db.AddMember("it", "bob", false))
	told := func(want map[string]string) {
		t.Helper()
		eventually(t, func() bool {
			v.mu.Lock()
			defer v.mu.Unlock()
			return len(v.projects) > 0 && maps.Equal(v.projects[len(v.projects)-1], want) && (v.projects[len(v.projects)-1] == nil) == (want == nil)
		})
	}
	// The note the browser takes to the bridge.
	project := func(name string) any {
		t.Helper()
		ticket := v.ticket(v.login(name), "it")
		res := v.do("POST", it, enterPath, "t="+ticket, portalOrigin)
		v.want(res, 303)
		_, text, _ := strings.Cut(res.Header.Get("Location"), "#")
		payload, _, _ := strings.Cut(text, ".")
		raw, err := base64.RawURLEncoding.DecodeString(payload)
		v.must(err)
		var claims map[string]any
		v.must(json.Unmarshal(raw, &claims))
		return claims["project"]
	}
	if project("bob") != nil {
		t.Fatal("limited by default")
	}
	told(nil)
	// While it runs: switching on, a new name, someone with the same name, another role, switching off.
	v.must(v.db.SetLimitedUsers("it", true))
	told(map[string]string{id("bob"): "bob"})
	if project("bob") != "bob" || project("ann") != nil {
		t.Fatal(project("bob"), project("ann"))
	}
	v.must(v.db.RenameUser("bob", "ann"))
	told(map[string]string{id("bob"): "ann (bob)"})
	v.must(v.db.AddMember("it", "ann", false))
	told(map[string]string{id("bob"): "ann (bob)", id("ann"): "ann (ann)"})
	v.must(v.db.SetLimitedUsers("it", false))
	told(nil)
}

func TestOnlyPageVisitsWake(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.manager.set(func() { delete(v.manager.running, "it") })
	v.e.forget("it")
	ensures := v.manager.count(&v.manager.ensures)
	v.want(v.get(it, "/api", session), 503)
	v.want(v.get(it, "/", session, header("Sec-Fetch-Mode", "cors"), header("Accept", "text/html")), 503)
	v.want(v.do("POST", it, "/", "a=b", cookie(instanceCookie, session), navigate), 503)
	if v.manager.count(&v.manager.ensures) != ensures {
		t.Fatal("background request woke the instance")
	}
	v.want(v.get(it, "/", session, header("Accept", "text/html")), 200)
	if v.manager.count(&v.manager.ensures) != ensures+1 {
		t.Fatal("page visit did not start it")
	}

	// Without the manager nothing starts, but what runs goes on.
	v.manager.set(func() { v.manager.err = errors.New("down") })
	v.want(v.get(it, "/", session, navigate), 200)
	v.e.forget("it")
	v.want(v.get(it, "/", session, navigate), 503)
}

// idle is set before the watcher runs, which reads it.
func idle(d time.Duration) func(*config) { return func(c *config) { c.idle = d } }

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never happened")
		}
	}
}

func TestIdleStop(t *testing.T) {
	v := setup(t, idle(200*time.Millisecond))
	stops := func() int { return v.manager.count(&v.manager.stops) }
	stays := func(why string) {
		t.Helper()
		time.Sleep(600 * time.Millisecond)
		if stops() != 0 {
			t.Fatal("stopped although", why)
		}
	}
	// Left running by an earlier edge, and kept.
	v.must(v.db.SetKeepRunning("legal", true))
	v.manager.set(func() { v.manager.running["legal"] = "earlier" })
	stays("keep_running")

	// Kept while it is opened: a slow machine could take longer than the idle time to connect.
	v.must(v.db.SetKeepRunning("it", true))
	session := v.enter(v.login("ann"), "it")
	c, _ := v.upgrade(session)
	v.must(v.db.SetKeepRunning("it", false))
	stays("a connection is open")

	v.manager.set(func() { v.manager.workers = 1 })
	c.Close()
	stays("a worker is running")
	v.manager.set(func() { v.manager.workers = 0 })
	eventually(t, func() bool { return stops() == 1 })

	v.must(v.db.SetKeepRunning("legal", false))
	eventually(t, func() bool { return stops() == 2 })
}

func TestKeepRunning(t *testing.T) {
	v := setup(t)
	ensures := func() int { return v.manager.count(&v.manager.ensures) }
	v.must(v.db.SetKeepRunning("legal", true))
	eventually(t, func() bool { return ensures() == 1 })
	// It crashed.
	v.manager.set(func() { delete(v.manager.running, "legal") })
	i := v.e.instance("legal")
	i.mu.Lock()
	i.kept = time.Time{}
	i.mu.Unlock()
	eventually(t, func() bool { return ensures() == 2 })
}

func TestDeletedInstanceIsStopped(t *testing.T) {
	v := setup(t)
	v.enter(v.login("ann"), "it")
	v.must(v.db.DeleteInstance("it"))
	v.e.mu.Lock()
	v.e.instances["it"].active = time.Now().Add(-2 * v.e.idle)
	v.e.mu.Unlock()
	eventually(t, func() bool { return v.manager.count(&v.manager.stops) == 1 })
}

func TestRoomForTheNext(t *testing.T) {
	v := setup(t)
	v.must(v.db.CreateInstance("ops", "Ops", false))
	v.must(v.db.CreateInstance("kept", "Kept", false))
	v.must(v.db.SetKeepRunning("kept", true))
	v.must(v.db.CreateInstance("fresh", "Fresh", false))
	unusedFor := func(id string, d time.Duration) {
		i := v.e.instance(id)
		v.e.mu.Lock()
		i.active = time.Now().Add(-d)
		v.e.mu.Unlock()
	}
	reset := func(running ...string) {
		v.manager.set(func() {
			v.manager.running = map[string]string{}
			for _, id := range running {
				v.manager.running[id] = "earlier"
			}
			v.manager.max = len(running)
		})
	}
	running := func(id string) (ok bool) {
		v.manager.set(func() { _, ok = v.manager.running[id] })
		return ok
	}
	open := func() error { return v.e.admit(t.Context(), "it", byPortal) }
	v.stopWatcher() // it holds an instance's lock now and then, and making room skips a locked one

	reset("kept", "legal", "ops", "fresh")
	unusedFor("kept", 40*time.Minute)
	unusedFor("legal", 10*time.Minute)
	unusedFor("ops", 20*time.Minute)
	v.manager.set(func() { v.manager.lacks = managerapi.CodeNetwork })
	if err := open(); err == nil || !running("ops") || !running("legal") {
		t.Error("stopped an instance for want of a network, which that does not free:", err)
	}
	v.manager.set(func() { v.manager.lacks = "" })
	v.must(open())
	if running("ops") || !running("legal") || !running("kept") || !running("fresh") {
		t.Error("not the one unused for longest was stopped")
	}

	refused := func(why string) {
		t.Helper()
		var no *managerapi.Error
		if err := open(); !errors.As(err, &no) || no.Code != managerapi.CodeCapacity {
			t.Errorf("made room although %s: %v", why, err)
		}
	}
	reset("legal")
	unusedFor("legal", 10*time.Second)
	refused("it was just used")
	unusedFor("legal", 10*time.Minute)
	v.manager.set(func() { v.manager.workers = 1 })
	refused("a worker is running")
	v.manager.set(func() { v.manager.workers = -1 })
	refused("its workers can't be read")
	v.manager.set(func() { v.manager.workers = 0 })
	v.manager.set(func() { v.manager.programs = 1 })
	refused("a program is running")
	v.manager.set(func() { v.manager.programs = 0 })
	c := &conn{cancel: func() {}}
	i := v.e.instance("legal")
	v.e.mu.Lock()
	i.conns[c] = struct{}{}
	v.e.mu.Unlock()
	refused("someone is connected")
	v.e.mu.Lock()
	delete(i.conns, c)
	v.e.mu.Unlock()
	i.mu.Lock()
	refused("it is being started or stopped")
	i.mu.Unlock()
	v.must(open())
}

func TestDeletedWhileWaiting(t *testing.T) {
	v := setup(t)
	i := v.e.instance("it")
	i.mu.Lock()
	done := make(chan error)
	go func() { done <- v.e.admit(t.Context(), "it", byPortal) }()
	v.must(v.db.DeleteInstance("it"))
	i.mu.Unlock()
	if err := <-done; err == nil || v.manager.count(&v.manager.ensures) != 0 {
		t.Errorf("a deleted instance was started: %v", err)
	}
}

func TestDeletedWhileStarting(t *testing.T) {
	v := setup(t)
	hold := make(chan struct{})
	v.manager.set(func() { v.manager.startHold = hold })
	done := make(chan error)
	go func() { done <- v.e.admit(t.Context(), "it", byPortal) }()
	eventually(t, func() bool { return v.manager.count(&v.manager.asked) > 0 })
	v.must(v.db.DeleteInstance("it"))
	close(hold)
	if err := <-done; err == nil || v.manager.count(&v.manager.removes) != 1 {
		t.Errorf("a deleted instance was left running: %v", err)
	}
}

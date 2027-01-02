package edge

import (
	"context"
	"errors"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

type fakeKeys struct {
	mu       sync.Mutex
	assigned map[string]string
	err      error
}

func (k *fakeKeys) List(context.Context) (aikeys.Listing, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	team := aikeys.Entry{Name: "team", Provider: aikeys.Anthropic}
	for id, name := range k.assigned {
		if name == team.Name {
			team.Instances = append(team.Instances, id)
		}
	}
	return aikeys.Listing{DefaultProvider: aikeys.OpenCode, Keys: []aikeys.Entry{team}}, k.err
}

func (k *fakeKeys) Assign(_ context.Context, instance, key string) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key != "team" && key != aikeys.Default && key != aikeys.None {
		return false, errors.New(`no key "` + key + `"`)
	}
	k.assigned[instance] = key
	return false, k.err
}

func (k *fakeKeys) Save(context.Context, string, aikeys.Key, bool) error { return k.err }

func (k *fakeKeys) Remove(context.Context, string, []string) error { return k.err }

// boss is ann, made a platform admin.
func (v *env) boss() string {
	v.t.Helper()
	v.must(v.db.SetPlatformAdmin("ann", true))
	return v.login("ann")
}

func (v *env) view(session, path string, status int) string {
	v.t.Helper()
	res := v.want(v.do("GET", host, path, "", cookie(portalCookie, session)), status)
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

// post sends a form and returns the status and the page or the address redirected to.
func (v *env) post(session, path string, form ...string) (int, string) {
	v.t.Helper()
	values := url.Values{}
	for i := 0; i < len(form); i += 2 {
		values.Set(form[i], form[i+1])
	}
	res := v.do("POST", host, path, values.Encode(), portalOrigin, cookie(portalCookie, session))
	b, _ := io.ReadAll(res.Body)
	if at := res.Header.Get("Location"); at != "" {
		return res.StatusCode, at
	}
	return res.StatusCode, string(b)
}

func (v *env) done(session, path string, form ...string) string {
	v.t.Helper()
	status, out := v.post(session, path, form...)
	if status != 303 {
		v.t.Fatalf("POST %s: %d %s", path, status, out)
	}
	return out
}

func (v *env) log() (out []string) {
	v.t.Helper()
	entries, err := v.db.AuditEntries("", "", 0, 1000)
	v.must(err)
	for _, e := range slices.Backward(entries) {
		out = append(out, e.Actor+": "+e.Action+" "+e.Target)
	}
	return out
}

func (v *env) logged(want ...string) {
	v.t.Helper()
	got := v.log()
	for _, w := range want {
		if !slices.Contains(got, w) {
			v.t.Errorf("not in the audit log: %q\n%s", w, strings.Join(got, "\n"))
		}
	}
}

// settled waits until no job is waiting or running.
func (v *env) settled() {
	v.t.Helper()
	eventually(v.t, func() bool {
		left, err := v.db.UnfinishedJobs()
		return err == nil && len(left) == 0
	})
}

func (v *env) job(id string) store.Job {
	v.t.Helper()
	jobs, err := v.db.Jobs(id)
	v.must(err)
	if len(jobs) == 0 {
		v.t.Fatal("no job for", id)
	}
	return jobs[0]
}

var adminPages = []string{
	"/admin", "/admin/people", "/admin/people?q=a", "/admin/new-person", "/admin/people/bob", "/admin/people/bob/disable", "/admin/people/bob/delete",
	"/admin/instances", "/admin/new-instance", "/admin/instances/it", "/admin/instances/it/members/ann/remove",
	"/admin/instances/it/delete", "/admin/instances/it/stop", "/admin/instances/it/backup", "/admin/help", "/admin/keys", "/admin/keys/team", "/admin/new-key", "/admin/keys/team/replace", "/admin/keys/team/delete", "/admin/audit", "/admin/audit?person=ann&instance=it&page=2",
}

var adminPosts = []string{
	"/admin/people", "/admin/people/bob/disable", "/admin/people/bob/enable", "/admin/people/bob/password",
	"/admin/people/bob/instances", "/admin/people/bob/rename", "/admin/people/bob/delete", "/admin/instances", "/admin/instances/it/rename", "/admin/instances/it/members",
	"/admin/instances/it/members/ann/remove", "/admin/instances/it/stop", "/admin/instances/it/backup",
	"/admin/instances/it/keep-running", "/admin/instances/it/limited-users", "/admin/instances/it/delete", "/admin/instances/it/key", "/admin/keys",
	"/admin/new-key", "/admin/keys/team/replace", "/admin/keys/team/delete", "/admin/keys/team/instances", "/admin/check",
}

// A form that would do something at every one of the addresses above.
var anything = []string{"name", "eve", "display", "Eve", "password", password, "again", password, "instance", "it", "user", "bob",
	"role", "admin", "id", "new", "on", "on", "confirm", "it", "key", "team"}

func TestAdminOnly(t *testing.T) {
	v := setup(t)
	ann, bob := v.boss(), v.login("bob")
	for _, p := range adminPages {
		v.view(ann, p, 200)
	}
	if !strings.Contains(v.view(ann, "/", 200), `href="/admin"`) || strings.Contains(v.view(bob, "/", 200), `href="/admin"`) {
		t.Fatal("the Admin link")
	}

	before := v.log()
	refused := func(who, session string) {
		t.Helper()
		unknown := v.view(session, "/nothing-here", 404)
		for _, p := range append(slices.Clone(adminPages), "/admin/nothing", "/admin/") {
			if got := v.view(session, p, 404); got != unknown {
				t.Fatalf("%s: GET %s differs from an unknown page: %s", who, p, got)
			}
		}
		for _, p := range adminPosts {
			if status, out := v.post(session, p, anything...); status != 404 || out != unknown {
				t.Fatalf("%s: POST %s: %d %s", who, p, status, out)
			}
		}
	}
	refused("a member", bob)
	loggedOut := func(session string) {
		t.Helper()
		for _, p := range append(slices.Clone(adminPages), "/admin/nothing", "/admin/") {
			if got := v.view(session, p, 401); !strings.Contains(got, `action="/login"`) || strings.Contains(got, "not saved") {
				t.Fatalf("GET %s: %s", p, got)
			}
		}
		for _, p := range adminPosts {
			if status, out := v.post(session, p, anything...); status != 401 || !strings.Contains(out, `action="/login"`) || !strings.Contains(out, "so this was not saved") {
				t.Fatalf("POST %s: %d %s", p, status, out)
			}
		}
	}
	loggedOut("")
	v.must(v.db.SetPlatformAdmin("ann", false))
	refused("an admin no longer", ann)
	if got := v.log(); len(got) != len(before)+1 {
		t.Fatal("something was done:", got)
	}
	v.must(v.db.SetPlatformAdmin("ann", true))
	v.view(ann, "/admin", 200)
	v.must(v.db.SetDisabled("ann", true))
	loggedOut(ann)
	if v.manager.count(&v.manager.stops)+v.manager.count(&v.manager.backups)+v.manager.count(&v.manager.removes) != 0 {
		t.Fatal("the manager was asked")
	}
}

func TestAdminOrigin(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	before := v.log()
	body := url.Values{}
	for i := 0; i < len(anything); i += 2 {
		body.Set(anything[i], anything[i+1])
	}
	for _, p := range adminPosts {
		for _, origin := range []string{"", "null", "https://" + it, "https://evil.test", "http://" + host} {
			opts := []opt{cookie(portalCookie, ann)}
			if origin != "" {
				opts = append(opts, header("Origin", origin))
			}
			v.want(v.do("POST", host, p, body.Encode(), opts...), 403)
		}
	}
	if !slices.Equal(before, v.log()) {
		t.Fatal(v.log())
	}
}

func TestAdminGetChangesNothing(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	snapshot := func() string {
		users, err := v.db.Users()
		v.must(err)
		instances, err := v.db.Instances()
		v.must(err)
		members, err := v.db.Memberships()
		v.must(err)
		jobs, err := v.db.Jobs("it")
		v.must(err)
		return strings.Join(v.log(), "\n") + strconv.Itoa(len(users)+10*len(instances)+100*len(members)+1000*len(jobs))
	}
	before := snapshot()
	query := "?" + url.Values{"name": {"eve"}, "id": {"new"}, "confirm": {"it"}, "key": {"team"}, "on": {"on"}, "user": {"bob"}}.Encode()
	for _, p := range append(slices.Clone(adminPages), adminPosts...) {
		if !strings.Contains(p, "?") {
			p += query
		}
		v.do("GET", host, p, "", cookie(portalCookie, ann))
	}
	if after := snapshot(); after != before {
		t.Fatal(after)
	}
	if v.manager.count(&v.manager.stops)+v.manager.count(&v.manager.ensures)+v.manager.count(&v.manager.removes) != 0 {
		t.Fatal("the manager was told to do something")
	}
}

func TestAdminActions(t *testing.T) {
	v := setup(t)
	ann := v.boss()

	// People.
	v.done(ann, "/admin/people", "name", "Cat", "display", "Cat C", "password", password, "again", password)
	cat := v.login("cat")
	v.done(ann, "/admin/people/cat/password", "password", "another long password", "again", "another long password")
	v.view(cat, "/admin", 404)
	if _, ok, _ := v.db.Login("cat", "another long password"); !ok {
		t.Fatal("password")
	}
	v.done(ann, "/admin/people/cat/instances", "instance", "legal", "role", "admin")
	v.done(ann, "/admin/instances/legal/members", "user", "bob", "role", "member")
	v.done(ann, "/admin/instances/legal/members", "user", "bob", "role", "admin")
	v.done(ann, "/admin/instances/legal/members", "user", "bob", "role", "member")
	v.manager.set(func() { v.manager.running["legal"] = "1" })
	v.done(ann, "/admin/instances/legal/members/bob/remove")
	v.settled()
	if j := v.job("legal"); j.Action != "restart" || j.State != store.JobDone || j.Message != "Restarted." || j.Actor != "ann" {
		t.Fatal(j)
	}
	stops := v.manager.count(&v.manager.stops)
	if at := v.done(ann, "/admin/people/cat/disable", "no-restart", "1"); at != "/admin/people/cat?done=disabled" {
		t.Fatal(at)
	}
	v.settled()
	if v.manager.count(&v.manager.stops) != stops {
		t.Fatal("restarted although told not to")
	}
	v.done(ann, "/admin/people/cat/enable")
	if at := v.done(ann, "/admin/people/cat/disable"); at != "/admin/people/cat?done=restarts" {
		t.Fatal(at)
	}
	v.settled()
	// Nobody is left in legal, so it stays stopped.
	if j := v.job("legal"); !strings.HasPrefix(j.Message, "Stopped.") {
		t.Fatal(j)
	}

	// Instances.
	v.done(ann, "/admin/instances", "id", "ops", "name", "Operations")
	v.done(ann, "/admin/instances/ops/rename", "name", "Ops team")
	v.done(ann, "/admin/instances/ops/keep-running", "on", "on")
	v.done(ann, "/admin/instances/ops/keep-running", "on", "off")
	v.done(ann, "/admin/instances/ops/limited-users", "on", "on")
	if !strings.Contains(v.view(ann, "/admin/instances/ops", 200), `checked>Limited rights for users<`) {
		t.Fatal("limited rights are not shown")
	}
	v.done(ann, "/admin/instances/ops/limited-users", "on", "off")
	v.done(ann, "/admin/instances/ops/stop")
	v.settled()
	v.done(ann, "/admin/instances/ops/backup")
	v.settled()
	if j := v.job("ops"); j.Message != "Saved as ops-x.tar.gz" || !strings.Contains(v.view(ann, "/admin/instances/ops", 200), "ops-x.tar.gz") {
		t.Fatal(j)
	}
	v.done(ann, "/admin/instances/ops/key", "key", "team")
	if !strings.Contains(v.view(ann, "/admin/instances/ops", 200), `value="team" selected`) {
		t.Fatal("key")
	}
	v.done(ann, "/admin/keys", "instance", "it", "key", "none")

	if status, _ := v.post(ann, "/admin/instances/ops/delete", "confirm", "op"); status != 400 || v.db.HasInstance("ops") != nil {
		t.Fatal("deleted without the right confirmation")
	}
	v.done(ann, "/admin/instances/ops/delete", "confirm", "ops")
	v.settled()
	if v.db.HasInstance("ops") == nil || v.manager.count(&v.manager.removes) != 1 {
		t.Fatal("not deleted")
	}
	if !strings.Contains(v.view(ann, "/admin/instances/ops", 200), "ar-v-ops") {
		t.Fatal("does not say the data stays")
	}
	if status, out := v.post(ann, "/admin/instances", "id", "ops", "name", "Again"); status != 400 || !strings.Contains(out, "A deleted instance had the ID") || !strings.Contains(out, "Use the old data") || !strings.Contains(out, `value="Again"`) {
		t.Fatal(status, out)
	}
	v.done(ann, "/admin/instances", "id", "ops", "reuse", "1")

	v.logged("ann: user add cat", "ann: user passwd cat", "ann: member add admin=true legal cat",
		"ann: member add admin=false legal bob", "ann: member remove legal bob", "ann: instance restart legal",
		"ann: user disable cat", "ann: user enable cat", "ann: instance create ops", "ann: instance rename ops",
		"ann: instance keep-running true ops", "ann: instance keep-running false ops",
		"ann: instance limited-users true ops", "ann: instance limited-users false ops", "ann: instance stop ops",
		"ann: instance backup ops", "ann: key assign team ops", "ann: key assign none it", "ann: instance delete ops")

	// Refusals keep what was typed, but never a password.
	status, out := v.post(ann, "/admin/people", "name", "bad name", "display", "Dee", "password", "s3cret-s3cret", "again", "s3cret-s3cret")
	if status != 400 || !strings.Contains(out, `value="bad name"`) || !strings.Contains(out, `value="Dee"`) || strings.Contains(out, "s3cret") {
		t.Fatal(status, out)
	}
	for _, c := range [][]string{
		{"/admin/people", "name", "dee", "password", password, "again", password + "x"},
		{"/admin/people", "name", "bob", "password", password, "again", password},
		{"/admin/people/bob/password", "password", "short", "again", "short"},
		{"/admin/people/bob/instances", "instance", "nope"},
		{"/admin/instances", "id", "Bad"},
		{"/admin/instances/it/rename", "name", " "},
		{"/admin/instances/it/members", "user", "nobody"},
		{"/admin/instances/it/members/bob/remove"},
		{"/admin/instances/it/key", "key", "nope"},
		{"/admin/keys", "instance", "nope", "key", "team"},
		{"/admin/instances/it/keep-running", "on", "maybe"},
		{"/admin/instances/it/limited-users", "on", "maybe"},
	} {
		if status, out := v.post(ann, c[0], c[1:]...); status != 400 || !strings.Contains(out, `class="error"`) && !strings.Contains(out, `aria-invalid="true"`) {
			t.Errorf("%v: %d %s", c, status, out)
		}
	}
	for _, p := range []string{"/admin/people/nobody", "/admin/instances/nope", "/admin/instances/it/members/bob/remove"} {
		v.view(ann, p, 404)
	}
}

// A form that was sent twice, without the script or faster than it.
func TestCreatedTwiceAtOnce(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	pages := make(chan string, 2)
	for range cap(pages) {
		go func() {
			_, out := v.post(ann, "/admin/people", "name", "eve", "password", password, "again", password)
			pages <- out
		}()
	}
	a, b := <-pages, <-pages
	if a != "/admin/people/eve?done=created" {
		a, b = b, a
	}
	if a != "/admin/people/eve?done=created" || !regexp.MustCompile(`id="r-name"[^>]*>“eve” is taken\.<`).MatchString(b) {
		t.Fatal(a, b)
	}
}

func TestAdminGuards(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	if status, out := v.post(ann, "/admin/people/ann/disable"); status != 400 || !strings.Contains(out, "disable yourself") {
		t.Fatal(status, out)
	}
	v.view(ann, "/admin", 200) // still in

	// Another platform admin may be disabled, with a warning, but not be given a new login.
	v.must(v.db.SetPlatformAdmin("bob", true))
	v.must(v.db.AddMember("legal", "bob", true))
	page := v.view(ann, "/admin/people/bob/disable", 200)
	if !strings.Contains(page, "is a platform admin") || !strings.Contains(page, "Nobody else can open the instance legal") {
		t.Fatal(page)
	}
	if status, _ := v.post(ann, "/admin/people/bob/password", "password", "taken over, forever", "again", "taken over, forever"); status != 403 {
		t.Fatal("password of a platform admin:", status)
	}
	v.done(ann, "/admin/people/bob/disable", "no-restart", "1")
	if status, _ := v.post(ann, "/admin/people/bob/enable"); status != 403 {
		t.Fatal("enabled a platform admin:", status)
	}

	// Taking the role from the last instance admin asks first.
	v.must(v.db.AddMember("it", "ann", true))
	status, out := v.post(ann, "/admin/instances/it/members", "user", "ann", "role", "member")
	if status != 200 || !strings.Contains(out, "no Admin") {
		t.Fatal(status, out)
	}
	if m, _ := v.db.Members("it"); !m[0].Admin {
		t.Fatal("changed without asking")
	}
	v.done(ann, "/admin/instances/it/members", "user", "ann", "role", "member", "confirm", "yes")
}

func TestAdminEscaping(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	const evil = `"><script>alert(1)</script>'`
	v.done(ann, "/admin/people", "name", "eve", "display", evil, "password", password, "again", password)
	v.done(ann, "/admin/instances", "id", "evil", "name", evil)
	v.done(ann, "/admin/instances/evil/members", "user", "eve", "role", "member")
	var pages []string
	for _, p := range []string{"/", "/admin", "/admin/audit", "/admin/people", "/admin/people/eve", "/admin/people/eve/disable", "/admin/instances",
		"/admin/instances/evil", "/admin/keys", "/admin/people?q=" + url.QueryEscape(evil), "/admin/audit?person=" + url.QueryEscape(evil) + "&instance=" + url.QueryEscape(evil)} {
		pages = append(pages, v.view(ann, p, 200))
	}
	_, refused := v.post(ann, "/admin/people", "name", evil, "display", evil, "password", password, "again", password)
	_, unknown := v.post(ann, "/admin/instances/it/key", "key", evil)
	for _, out := range append(pages, refused, unknown) {
		out = strings.Replace(out, `<script src="/_agentruntime/admin.js"></script>`, "", 1)
		if strings.Contains(out, "<script") || strings.Contains(out, `"><`+"script") {
			t.Fatal("not escaped:", out)
		}
	}
	// A link can't put its own words on the page.
	if strings.Contains(v.view(ann, "/admin/people/eve?done=Send+money", 200), "Send money") {
		t.Fatal("done")
	}
	res := v.want(v.do("GET", host, "/admin", "", cookie(portalCookie, ann)), 200)
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'; connect-src 'self'; form-action") || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(csp)
	}
	// Only there.
	for _, p := range []string{"/", "/admin/nothing", "/admin/people/nobody"} {
		res := v.do("GET", host, p, "", cookie(portalCookie, ann))
		b, _ := io.ReadAll(res.Body)
		if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'none'") || strings.Contains(csp, "connect-src") || strings.Contains(string(b), "<script") {
			t.Fatal(p, csp)
		}
	}
}

func TestOverviewNotices(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.manager.set(func() { v.manager.limits = roomNow })
	shows := func(all bool, texts ...string) {
		t.Helper()
		page := v.view(ann, "/admin", 200)
		if strings.Contains(page, "Everything is all right") != all {
			t.Error("everything is all right should be", all)
		}
		for _, text := range texts {
			if !strings.Contains(page, text) {
				t.Errorf("missing %q in %s", text, page)
			}
		}
	}
	// Someone who waits for an instance is not a problem.
	shows(true, "1 person is in no instance yet", `<a href="/admin/people/bob">bob</a>`)

	failed := func(ago time.Duration) {
		v.ahead.Store(int64(-ago))
		defer v.ahead.Store(0)
		job, err := v.db.AddJob("it", "backup", "ann")
		v.must(err)
		v.must(v.db.SetJob(job.ID, store.JobFailed, "x"))
	}
	failed(8 * 24 * time.Hour)
	shows(true)
	failed(time.Hour)
	shows(false, "1 action failed", "IT: backup, 1 h ago")
	// A stop that works says nothing about the backup. The next backup does.
	v.done(ann, "/admin/instances/it/stop")
	v.settled()
	shows(false, "IT: backup, 1 h ago")
	if page := v.view(ann, "/admin/instances/it", 200); !strings.Contains(page, "The last backup failed, <time") {
		t.Error("the instance's page does not say what failed", page)
	}
	v.done(ann, "/admin/instances/it/backup")
	v.settled()
	shows(true)

	// A deletion that failed leads back to where it can be tried again.
	v.manager.set(func() { v.manager.err = errors.New("no answer") })
	v.done(ann, "/admin/instances/legal/delete", "confirm", "legal")
	v.settled()
	v.manager.set(func() { v.manager.err = nil })
	shows(false, `<a href="/admin/instances/legal">legal: delete, just now</a>`)
	if page := v.view(ann, "/admin/instances/legal", 200); !strings.Contains(page, "The last delete failed") {
		t.Error("the deleted instance's page does not say what failed", page)
	}
	v.done(ann, "/admin/instances/legal/delete", "confirm", "legal")
	v.settled()
	shows(true)

	v.manager.set(func() { v.manager.limits = managerapi.Limits{} })
	shows(false, "It is not known how full the server&#39;s disk is")
	v.manager.set(func() { v.manager.limits = roomNow })

	v.manager.set(func() { v.manager.running["other"], v.manager.max, v.manager.lacks = "x", 1, managerapi.CodeDisk })
	v.must(v.db.SetKeepRunning("it", true))
	shows(false, "1 instance is stopped, but set to keep running")
	v.stopWatcher() // it may be starting this one just now
	v.must(v.db.SetKeepRunning("it", false))
	v.manager.set(func() { clear(v.manager.running); v.manager.max = 0 })
	shows(true, "<strong>0 <small>of 7 places")

	v.manager.set(func() {
		for n := range 7 { // as many as may run
			id := "i" + strconv.Itoa(n)
			v.must(v.db.CreateInstance(id, id, false))
			v.manager.running[id] = "x"
		}
	})
	shows(false, "All 7 places")
	v.manager.set(func() { v.manager.err = errors.New("no answer") })
	shows(false, "does not answer", "docker logs agentruntime-manager")
	if strings.Contains(v.view(ann, "/admin", 200), " places</small>") {
		t.Error("says how many places are taken, which nobody knows")
	}
	v.manager.set(func() { v.manager.err = nil; clear(v.manager.running) })
	keys := v.e.keyStore.(*fakeKeys)
	keys.mu.Lock()
	keys.err = errors.New("no answer")
	keys.mu.Unlock()
	shows(false, "The AI keys can&#39;t be read right now")
}

// Nobody is said to be able to log in whose way to log in is turned off.
func TestLoginTurnedOff(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	carl, _, err := v.db.CompanyLogin(store.Identity{Issuer: "x", Subject: "carl", Names: []string{"carl"}}, false)
	v.must(err)
	for _, c := range []struct {
		off  bool
		name string
	}{{false, "bob"}, {true, "bob"}, {true, carl.Name}} { // there is no company login here
		v.e.localOff = c.off
		off := c.off || c.name != "bob"
		if page := v.view(ann, "/admin/people/"+c.name, 200); strings.Contains(page, `<span class="state enabled">`) == off || strings.Contains(page, "login is turned off") != off {
			t.Error(c, page)
		}
		if page := v.view(ann, "/admin/people?q="+c.name, 200); strings.Contains(page, `<td data-label="Access"><span class="state enabled">`) == off || strings.Contains(page, "Can&#39;t log in") != off {
			t.Error(c, page)
		}
		_, notice, _ := strings.Cut(v.view(ann, "/admin", 200), "in no instance yet")
		notice, _, _ = strings.Cut(notice, "</li>")
		if strings.Contains(notice, personHref(c.name)) == off {
			t.Error(c, notice)
		}
	}
}

// The company moved to another provider: who came with the earlier one can't log in.
func TestLoginOfEarlierProvider(t *testing.T) {
	v := setup(t, func(c *config) { c.company.issuer = "https://new.test" })
	ann := v.boss()
	for name, issuer := range map[string]string{"carl": "https://old.test", "dora": "https://new.test"} {
		_, _, err := v.db.CompanyLogin(store.Identity{Issuer: issuer, Subject: name, Names: []string{name}}, false)
		v.must(err)
		off := name == "carl"
		if page := v.view(ann, "/admin/people/"+name, 200); strings.Contains(page, `<span class="state enabled">`) == off || strings.Contains(page, "from another provider") != off {
			t.Error(name, page)
		}
		if page := v.view(ann, "/admin/people?q="+name, 200); strings.Contains(page, `<span class="state enabled">`) == off || strings.Contains(page, "Can&#39;t log in") != off {
			t.Error(name, page)
		}
		_, notice, _ := strings.Cut(v.view(ann, "/admin", 200), "in no instance yet")
		notice, _, _ = strings.Cut(notice, "</li>")
		if strings.Contains(notice, personHref(name)) == off {
			t.Error(name, notice)
		}
	}
}

// overview is the page, and whether it says that everything is all right.
func (v *env) overview(session string) (page string, allRight bool) {
	v.t.Helper()
	page = v.view(session, "/admin", 200)
	return page, strings.Contains(page, "Everything is all right")
}

// What still runs of a deleted instance takes a place, however long ago the deletion failed.
func TestDeletedStillRuns(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.must(v.db.DeleteInstance("legal"))
	v.manager.set(func() {
		v.manager.limits = roomNow
		v.manager.running["legal"], v.manager.running["it"], v.manager.running["never-known"] = "x", "x", "x"
	})
	page, allRight := v.overview(ann)
	for _, want := range []string{"<strong>3 <small>of 7 places", "2 containers run without an instance", "ar-i-never-known", "Deleted, still running"} {
		if !strings.Contains(page, want) {
			t.Error("missing", want)
		}
	}
	if allRight || strings.Contains(page, `href="/admin/instances/never-known"`) {
		t.Error(page)
	}
	v.manager.set(func() { // the four that were free
		for n := range 4 {
			v.manager.running["i"+strconv.Itoa(n)] = "x"
		}
	})
	if page, _ := v.overview(ann); !strings.Contains(page, "All 7 places") {
		t.Error(page)
	}
}

// One created while the overview is put together is not a leftover container.
func TestCreatedWhileLooking(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.stopWatcher() // it lists too
	v.manager.set(func() {
		v.manager.limits, v.manager.running["new"] = roomNow, "x"
		v.manager.onList = func() {
			v.manager.onList = nil
			v.must(v.db.CreateInstance("new", "New", false))
		}
	})
	if page, allRight := v.overview(ann); !allRight || strings.Contains(page, "Unknown, but running") || !strings.Contains(page, `<a href="/admin/instances/new">new</a>`) {
		t.Error(page)
	}
}

// A new instance has nothing to do with the failed deletion of an earlier one with its ID, but may have its programs.
func TestSameIDAfterFailedDeletion(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.manager.set(func() { v.manager.limits, v.manager.err = roomNow, errors.New("no answer") })
	v.done(ann, "/admin/instances/legal/delete", "confirm", "legal")
	v.settled()
	v.manager.set(func() { v.manager.err = nil })
	v.done(ann, "/admin/instances", "id", "legal", "reuse", "1")
	if page := v.view(ann, "/admin/instances/legal", 200); strings.Contains(page, "Delete it again") {
		t.Error("advises to delete the new instance", page)
	}
	if page, allRight := v.overview(ann); allRight || !strings.Contains(page, "the ID of an earlier one whose deletion failed") || strings.Contains(page, "legal: delete") {
		t.Error(page)
	}
	v.done(ann, "/admin/instances/legal/stop") // as the page says
	v.settled()
	if page, allRight := v.overview(ann); !allRight {
		t.Error(page)
	}
}

func TestStatesUnknownWithoutInstances(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.must(v.db.DeleteInstance("it"))
	v.must(v.db.DeleteInstance("legal"))
	v.manager.set(func() { v.manager.limits, v.manager.err = roomNow, errors.New("no answer") }) // Limits still answers
	if page, allRight := v.overview(ann); allRight || !strings.Contains(page, "does not answer") {
		t.Error(page)
	}
}

func TestLongListNamesAll(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	for n := range 7 { // and bob
		v.must(v.db.AddUser("p"+strconv.Itoa(n), "", password))
	}
	page, _ := v.overview(ann)
	shown, more, folded := strings.Cut(page, `<details class="more"><summary>2 more</summary>`)
	more, _, _ = strings.Cut(more, "</details>")
	if !folded || strings.Count(more, "/admin/people/") != 2 {
		t.Fatal(page)
	}
	for _, name := range []string{"bob", "p0", "p1", "p2", "p3", "p4", "p5", "p6"} {
		if !strings.Contains(shown+more, `<a href="/admin/people/`+name+`">`) {
			t.Error("does not name", name)
		}
	}
}

func TestAuditInWords(t *testing.T) {
	users, instances := []store.User{{Name: "bob", Display: "Bob B"}}, []store.Instance{{ID: "it", Name: "IT"}}
	for _, c := range [][4]string{
		{"bob", "enter", "it", "Bob B opened IT"},
		{"edge", "stop idle", "it", "AgentRuntime stopped IT, as nobody used it"},
		{"edge", "stop over its disk limit", "gone", "AgentRuntime stopped gone, as it was over its disk limit"},
		{"command line", "member add admin=true", "it bob", "Someone on the server made Bob B an Admin of IT"},
		{"bob", "member remove", "it eve", "Bob B removed eve from IT"},
		{"bob", "user passwd", "bob", "Bob B set a new password for Bob B"},
		{"bob", "key assign team", "it", "Bob B gave IT the AI key team"},
		{"bob", "key replace team", "", "Bob B replaced the AI key team"},
		{"bob", "key try delete team", "", "Bob B tried to delete the AI key team"},
		{"bob", "instance backup failed", "it", "Bob B could not back up IT"},
		{"bob", "instance restart interrupted", "it", "Bob B was interrupted by a restart while trying to restart IT"},
		{"bob", "instance restore it-1.tar.gz", "it", "Bob B restored IT from it-1.tar.gz"},
		{"bob", "company login failed", "user disabled", "Bob B tried to log in, but is disabled"},
		{"bob", "something new", "it", "Bob B something new"},
	} {
		l := tell([]store.Entry{{Actor: c[0], Action: c[1], Target: c[2]}}, users, instances)[0]
		got := l.Who.Text + " "
		for _, p := range l.What {
			got += p.Text
		}
		if got != c[3] {
			t.Errorf("%q, want %q", got, c[3])
		}
	}
	// People may have names that read like the system.
	users = []store.User{{Name: "edge", Display: "AgentRuntime"}}
	for action, want := range map[string]piece{
		"stop idle":       {Text: "AgentRuntime", Tag: "system"},
		"login":           {Text: "AgentRuntime", Href: "/admin/people/edge"},
		"instance create": {Text: "edge"}, // it could be either
	} {
		if got := tell([]store.Entry{{Actor: "edge", Action: action}}, users, nil)[0].Who; got != want {
			t.Errorf("%s: %v, want %v", action, got, want)
		}
	}
	gone := []store.Entry{{Actor: "edge", Action: "login", ActorGone: true}}
	if got := tell(gone, nil, nil)[0].Who; got != (piece{Text: "edge"}) {
		t.Error("a deleted user edge:", got)
	}
}

func TestAdminJobs(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	hold := make(chan struct{})
	v.manager.set(func() { v.manager.hold = hold; v.manager.running["it"] = "1" })

	v.done(ann, "/admin/instances/it/backup")
	eventually(t, func() bool { return v.job("it").State == store.JobRunning })
	if page := v.view(ann, "/admin/instances/it", 200); !strings.Contains(page, "Backing up</span>") {
		t.Fatal(page)
	}
	// One at a time: another action is refused.
	for _, p := range []string{"/admin/instances/it/backup", "/admin/instances/it/stop", "/admin/instances/it/delete"} {
		if status, out := v.post(ann, p, "confirm", "it"); status != 409 || !strings.Contains(out, "still running") {
			t.Fatal(p, status, out)
		}
	}
	if v.db.HasInstance("it") != nil {
		t.Fatal("deleted while busy")
	}
	// Another instance is not held up.
	v.done(ann, "/admin/instances/legal/stop")
	eventually(t, func() bool { return v.job("legal").State == store.JobDone })
	// Removing someone still works at once, and the restart waits its turn.
	v.done(ann, "/admin/instances/it/members/ann/remove")
	if m, _ := v.db.Members("it"); len(m) != 0 || v.job("it").State != store.JobWaiting {
		t.Fatal(m, v.job("it"))
	}
	stops := v.manager.count(&v.manager.stops)
	v.manager.set(func() { v.manager.backupErr = errors.New("disk full") })
	close(hold)
	v.settled()
	jobs, err := v.db.Jobs("it")
	v.must(err)
	if len(jobs) != 2 || jobs[1].State != store.JobFailed || !strings.Contains(jobs[1].Message, "disk full") || jobs[0].State != store.JobDone {
		t.Fatal(jobs)
	}
	if v.manager.count(&v.manager.stops) != stops+1 {
		t.Fatal("no restart")
	}
	v.logged("ann: instance backup failed it")
}

func TestAdminJobsAfterEdgeRestart(t *testing.T) {
	v := setup(t)
	for _, j := range [][2]string{{"it", "backup"}, {"legal", "restart"}} {
		job, err := v.db.AddJob(j[0], j[1], "ann")
		v.must(err)
		v.must(v.db.SetJob(job.ID, store.JobRunning, ""))
	}
	v.manager.set(func() { v.manager.running["legal"] = "1" })
	v.must(v.e.resumeJobs())
	v.settled()
	if j := v.job("it"); j.State != store.JobFailed || !strings.Contains(j.Message, "restarted") || v.manager.count(&v.manager.backups) != 0 {
		t.Fatal(j)
	}
	// Whoever lost access may have left programs: that restart is done now.
	if j := v.job("legal"); j.State != store.JobDone || v.manager.count(&v.manager.stops) != 1 {
		t.Fatal(j)
	}
	v.logged("ann: instance backup interrupted it", "ann: instance restart legal")

	// Cut short by edge stopping, a job stays unfinished.
	hold := make(chan struct{})
	v.manager.set(func() { v.manager.hold = hold })
	v.must(v.e.startJob("it", "backup", "ann", nil))
	eventually(t, func() bool { return v.job("it").State == store.JobRunning })
	v.e.jobs.stop()
	v.e.jobs.wg.Wait()
	if j := v.job("it"); j.State != store.JobRunning {
		t.Fatal(j)
	}
}

func TestAdminAuditPages(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	for n := range 120 {
		v.must(v.db.Audit("edge", "start", "n"+strconv.Itoa(n)))
	}
	first, second := v.view(ann, "/admin/audit", 200), v.view(ann, "/admin/audit?page=2", 200)
	if !strings.Contains(first, ">n119<") || strings.Contains(first, ">n69<") || !strings.Contains(first, "Older") || strings.Contains(first, "Newer") {
		t.Fatal(first)
	}
	if !strings.Contains(second, ">n69<") || !strings.Contains(second, "Newer") {
		t.Fatal(second)
	}
	for _, p := range []string{"/admin/audit?page=-1", "/admin/audit?page=99999999999999999999"} {
		v.view(ann, p, 200)
	}
	if only := v.view(ann, "/admin/audit?instance=n7", 200); !strings.Contains(only, ">n7<") || strings.Contains(only, ">n70<") {
		t.Fatal(only)
	}
}

func TestAdminRenameAndDeletePerson(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.must(v.db.AddMember("it", "bob", false))
	v.must(v.db.AddMember("legal", "bob", true))

	v.done(ann, "/admin/people/bob/rename", "display", " Bob B ")
	if out := v.view(ann, "/admin/people/bob", 200); !strings.Contains(out, "Bob B") || !strings.Contains(out, `aria-label="Role in Legal"><option value="member">User</option><option value="admin" selected>Admin`) {
		t.Fatal(out)
	}
	if status, _ := v.post(ann, "/admin/people/bob/rename", "display", " "); status != 400 {
		t.Fatal(status)
	}

	// Disabled people's memberships go too, so the warning is there for them as well.
	v.must(v.db.SetDisabled("bob", true))
	if out := v.view(ann, "/admin/people/bob/delete", 200); !strings.Contains(out, "Nobody else can open the instance legal.") {
		t.Fatal(out)
	}
	v.must(v.db.SetDisabled("bob", false))
	bob := v.login("bob")
	inside, ticket := v.enter(bob, "it"), v.ticket(bob, "it")
	old, _, err := v.db.Login("bob", password)
	v.must(err)

	if status, _ := v.post(ann, "/admin/people/bob/delete", "confirm", "bo"); status != 400 {
		t.Fatal("deleted without the right confirmation", status)
	}
	if status, _ := v.post(ann, "/admin/people/ann/delete", "confirm", "ann"); status != 400 {
		t.Fatal("deleted yourself", status)
	}
	v.manager.set(func() { v.manager.running["it"] = "1" })
	if at := v.done(ann, "/admin/people/bob/delete", "confirm", "bob"); at != "/admin/people?done=deleted-restarts" {
		t.Fatal(at)
	}
	v.settled()
	for _, id := range []string{"it", "legal"} {
		if j := v.job(id); j.Action != "restart" || j.State != store.JobDone || j.Actor != "ann" {
			t.Fatal(j)
		}
		v.must(v.db.HasInstance(id))
	}
	if v.manager.count(&v.manager.stops) != 1 || v.manager.count(&v.manager.removes) != 0 {
		t.Fatal("not restarted, or removed")
	}
	v.view(ann, "/admin/people/bob", 404)

	// The same user name is a new person.
	v.done(ann, "/admin/people", "name", "bob", "display", "Robert", "password", password, "again", password)
	new, ok, err := v.db.Login("bob", password)
	v.must(err)
	if !ok || new.ID == old.ID {
		t.Fatal("not a new person", new.ID)
	}
	v.want(v.get(it, "/", inside), 401)
	v.want(v.do("GET", host, "/admin", "", cookie(portalCookie, bob)), 401)
	v.want(v.do("POST", host, "/open/it", "", portalOrigin, cookie(portalCookie, bob)), 303)
	if res := v.want(v.do("POST", it, enterPath, "t="+ticket, portalOrigin), 303); len(res.Cookies()) != 0 {
		t.Fatal("the old ticket let someone in")
	}
	if theirs, err := v.db.InstancesOf(new.ID); err != nil || len(theirs) != 0 {
		t.Fatal(theirs, err)
	}
	// Old entries are readable and are not shown as the new person's.
	log := v.view(ann, "/admin/audit?person=bob", 200)
	if !strings.Contains(log, "deleted the user bob") || !strings.Contains(log, "renamed bob") {
		t.Fatal(log)
	}
	entries, err := v.db.AuditEntries("bob", "", 0, 100)
	v.must(err)
	users, err := v.db.Users()
	v.must(err)
	entered, roles := false, 0
	for _, l := range tell(entries, users, nil) {
		// The new bob has done nothing yet and is in no instance, so all of these are the old one's.
		if l.Actor == "bob" {
			entered = true
			if l.Who != (piece{Text: "bob"}) {
				t.Error("old actor shown as the new person", l.Who)
			}
		}
		if strings.HasPrefix(l.Action, "member ") {
			roles++
			if !slices.Contains(l.What, piece{Text: "bob"}) {
				t.Error("old member entry shown as the new person", l.What)
			}
		}
	}
	if !entered || roles == 0 {
		t.Fatal("nothing checked", entries)
	}

	// A platform admin is not deleted before the role is taken away.
	v.must(v.db.SetPlatformAdmin("bob", true))
	if status, out := v.post(ann, "/admin/people/bob/delete", "confirm", "bob"); status != 400 || !strings.Contains(out, "platform admin") {
		t.Fatal(status, out)
	}
}

// Edge stopping right after the deletion leaves the restarts recorded, and the next one runs them.
func TestDeletePersonResumed(t *testing.T) {
	v := setup(t)
	v.stopWatcher()
	v.manager.set(func() { v.manager.running["it"] = "1" })
	jobs, err := v.db.DeleteUser("ann", true)
	v.must(err)
	if len(jobs) != 1 || v.manager.count(&v.manager.stops) != 0 {
		t.Fatal(jobs)
	}
	v.must(v.e.resumeJobs())
	v.settled()
	if j := v.job("it"); j.State != store.JobDone || v.manager.count(&v.manager.stops) != 1 {
		t.Fatal(j)
	}
}

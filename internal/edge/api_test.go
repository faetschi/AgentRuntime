package edge

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// Who may use the API, the Origin check and that a GET changes nothing: its addresses are in adminPages and adminPosts.

func (v *env) api(session, path string) (out jsonInstance) {
	v.t.Helper()
	if err := json.Unmarshal([]byte(v.view(session, path, 200)), &out); err != nil {
		v.t.Fatal(err)
	}
	return out
}

// change sends a form to the API and returns what became of it.
func (v *env) change(session, path string, form ...string) (int, outcome) {
	v.t.Helper()
	status, body := v.post(session, "/admin/api/instances/"+path, form...)
	var o outcome
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		v.t.Fatal(status, body)
	}
	return status, o
}

func TestAPIChanges(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	ok := func(path string, form ...string) {
		t.Helper()
		if status, o := v.change(ann, path, form...); status != 200 || o.Done == "" || o.Error != "" || o.Ask != nil {
			t.Fatal(path, status, o)
		}
	}
	refused := func(want int, path string, form ...string) {
		t.Helper()
		if status, o := v.change(ann, path, form...); status != want || o.Error == "" || o.Done != "" {
			t.Fatal(path, status, o)
		}
	}
	ok("it/rename", "name", "Platform")
	refused(400, "it/rename", "name", " ")
	ok("it/members", "user", "bob", "role", "admin")
	refused(400, "it/members", "user", "nobody", "role", "admin")

	// The last Admin loses the role only after a yes.
	if status, o := v.change(ann, "it/members", "user", "bob", "role", "member"); status != 200 || len(o.Ask) != 1 || o.Done != "" {
		t.Fatal(status, o)
	}
	if got := v.api(ann, "/admin/api/instances/it"); got.Name != "Platform" || !got.Members[1].Admin || len(got.Members[0].Warnings) != 0 || len(got.Members[1].Warnings) != 1 {
		t.Fatalf("%+v", got)
	}
	ok("it/members", "user", "bob", "role", "member", "confirm", "yes")

	ok("it/key", "key", "team")
	refused(400, "it/key", "key", "nope")
	ok("it/keep-running", "on", "on")
	refused(400, "it/keep-running", "on", "maybe")

	hold := make(chan struct{})
	v.manager.set(func() { v.manager.hold = hold })
	ok("it/backup")
	refused(409, "it/stop")
	if got := v.api(ann, "/admin/api/instances/it"); !got.Busy || got.Lamp != "busy" || got.Key != "team" || !got.KeepRunning || got.Jobs[0].By != "ann" {
		t.Fatalf("%+v", got)
	}
	close(hold)
	v.settled()
	ok("it/members/bob/remove")
	v.settled()
	if j := v.job("it"); j.Action != "restart" {
		t.Fatal("no restart after someone lost access:", j)
	}
	refused(400, "it/delete", "confirm", "i")
	ok("it/delete", "confirm", "it")
	v.settled()
	v.view(ann, "/admin/api/instances/it", 404)
	v.logged("ann: instance rename it", "ann: member add admin=true it bob", "ann: key assign team it", "ann: instance keep-running true it",
		"ann: instance backup it", "ann: member remove it bob", "ann: instance delete it")
}

// What nobody knows must not look like a value.
func TestAPIHealth(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	at := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }
	see := func(h managerapi.Health) jsonInstance {
		t.Helper()
		v.manager.set(func() {
			v.manager.running["it"] = "1"
			v.manager.health = map[string]managerapi.Health{"it": h}
		})
		return v.api(ann, "/admin/api/instances/it")
	}
	if got := see(managerapi.Health{}); got.Measured || got.Memory != nil || got.Word != "Running" {
		t.Fatalf("not measured: %+v", got)
	}
	h := managerapi.Health{CheckedAt: at(0), AnsweredAt: at(0), StartedAt: at(time.Hour), Memory: 89 << 20, MemoryLimit: 100 << 20}
	if got := see(h); got.Word != "Healthy" || got.Memory.Level != "" || got.Memory.Percent != 89 {
		t.Fatalf("healthy: %+v", got)
	}
	h.Memory = 90 << 20
	if got := see(h); got.Word != "Memory nearly full" || got.Memory.Level != "near" {
		t.Fatalf("nearly full: %+v", got)
	}
	h.Memory, h.AnsweredAt = 1<<20, at(35*time.Second)
	if got := see(h); got.Word != "Healthy" {
		t.Fatalf("one missed answer: %+v", got)
	}
	h.AnsweredAt = at(65 * time.Second)
	if got := see(h); got.Word != "Not answering" || got.Lamp != "failed" {
		t.Fatalf("two missed answers: %+v", got)
	}
	v.manager.set(func() { v.manager.err = io.ErrUnexpectedEOF })
	if got := v.api(ann, "/admin/api/instances/it"); got.Word != "Not known" || got.Measured {
		t.Fatalf("no manager: %+v", got)
	}
}

func TestAPIBudget(t *testing.T) {
	for _, c := range []struct {
		key  aikeys.Entry
		want *jsonBudget
	}{
		{aikeys.Entry{}, nil},
		{aikeys.Entry{BudgetError: true}, &jsonBudget{Unknown: true}},
		{aikeys.Entry{Budget: &aikeys.Budget{Spent: 3, Period: "1M"}}, &jsonBudget{Period: "1M"}}, // without a limit nobody knows what was spent
		{aikeys.Entry{Budget: &aikeys.Budget{Limit: 100, Spent: 62.4, Period: "1M", Resets: "2027-01-01T00:00:00Z", ResetsExpected: true, Partial: true}},
			&jsonBudget{Spent: "$62.40", Limit: "$100", Percent: 62, Period: "1M", Resets: "2027-01-01T00:00:00Z", Expected: true, Partial: true}},
		{aikeys.Entry{Budget: &aikeys.Budget{Limit: 80, Spent: 80.12}}, &jsonBudget{Spent: "$80.12", Limit: "$80", Percent: 100, Word: "Used up", Over: true}},
	} {
		if got := jsonBudgetOf(c.key); (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%+v: %+v", c.key.Budget, got)
		}
	}
}

func TestApp(t *testing.T) {
	app, err := loadApp(fstest.MapFS{"app/dist/index.html": {Data: []byte("the page")}, "app/dist/assets/a-1.js": {Data: []byte("the script")}})
	if err != nil {
		t.Fatal(err)
	}
	if none, err := loadApp(fstest.MapFS{"app/.gitkeep": {}}); none != nil || err != nil {
		t.Fatal("not built:", none, err)
	}
	v := setup(t, func(c *config) { c.app = app })
	ann, bob := v.boss(), v.login("bob")

	res := v.want(v.do("GET", host, "/admin/instances/it", "", cookie(portalCookie, ann)), 200)
	csp := res.Header.Get("Content-Security-Policy")
	if b, _ := io.ReadAll(res.Body); string(b) != "the page" || !strings.Contains(csp, "script-src 'self';") || strings.Contains(csp, "unsafe") || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(string(b), csp)
	}
	if v.view(bob, "/admin/instances/it", 404) != v.view(bob, "/nothing-here", 404) {
		t.Fatal("others see that there is a page")
	}
	v.view(ann, "/admin/instances/nope", 404)
	// The rest of the portal still allows no script.
	if csp := v.do("GET", host, "/admin", "", cookie(portalCookie, ann)).Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'none'") {
		t.Fatal(csp)
	}
	res = v.want(v.do("GET", host, appPath+"assets/a-1.js", "", header("Accept-Encoding", "gzip")), 200)
	z, err := gzip.NewReader(res.Body)
	v.must(err)
	if b, _ := io.ReadAll(z); string(b) != "the script" || !strings.Contains(res.Header.Get("Content-Type"), "javascript") || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatal(string(b), res.Header)
	}
	v.want(v.do("GET", host, appPath+"../secret", ""), http.StatusTemporaryRedirect)
	v.want(v.do("GET", host, appPath+"nope.js", ""), 404)
}

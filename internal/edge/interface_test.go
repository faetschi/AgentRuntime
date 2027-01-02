package edge

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// scripted sends a form as the page's script does.
func (v *env) scripted(session, path string, form ...string) (status int, r reply) {
	v.t.Helper()
	values := url.Values{}
	for i := 0; i < len(form); i += 2 {
		values.Add(form[i], form[i+1])
	}
	res := v.do("POST", host, path, values.Encode(), portalOrigin, cookie(portalCookie, session), header("Accept", "application/json"))
	b, _ := io.ReadAll(res.Body)
	if json.Unmarshal(b, &r) != nil {
		r = reply{Message: string(b)} // a page
	}
	return res.StatusCode, r
}

func TestScriptedAnswers(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	if status, r := v.scripted(ann, "/admin/instances/it/rename", "name", "Computers"); status != 200 || r.Done != "saved" || r.Error != "" {
		t.Error(status, r)
	}
	if status, r := v.scripted(ann, "/admin/instances/it/rename", "name", strings.Repeat("ü", 81)); status != 400 || r.Done != "" || r.Error != "A name has at most 80 characters, not 81." {
		t.Error(status, r)
	}
	// The tick box comes before the hidden field that stands for off.
	for _, c := range [][]string{{"on", "on", "on", "off"}, {"on", "off"}} {
		if status, r := v.scripted(ann, "/admin/instances/it/keep-running", c...); status != 200 || r.Done != "saved" {
			t.Error(status, r)
		}
		if all, _ := v.db.Instances(); all[0].KeepRunning != (len(c) == 4) {
			t.Error("keep running after", c)
		}
	}
	keys := v.e.keyStore.(*fakeKeys)
	keys.mu.Lock()
	keys.err = errors.New("egress is down")
	keys.mu.Unlock()
	if status, r := v.scripted(ann, "/admin/instances/it/key", "key", "team"); status != 400 || r.Done != "" || r.Error == "" {
		t.Error(status, r)
	}
	v.must(v.db.AddMember("it", "ann", true))
	if status, r := v.scripted(ann, "/admin/instances/it/members", "user", "ann", "role", "member"); status != 200 || r.Done != "" || !strings.Contains(r.Message, `class="ask"`) {
		t.Error("taking away the last Admin does not ask", status, r)
	}
	if status, r := v.scripted("", "/admin/instances/it/rename", "name", "x"); status != 401 || r.Done != "" || !strings.Contains(r.Error, "not saved") {
		t.Error(status, r)
	}
}

// A field's check and the form it is in say the same, as they are the same.
func TestFieldChecks(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.must(v.db.CreateInstance("gone", "", false))
	v.must(v.db.DeleteInstance("gone"))
	for _, c := range []struct{ kind, value, message, suggest string }{
		{"id", "new", "", ""},
		{"id", "legal", "“legal” is taken.", "legal-2"},
		{"id", "Legal_Köln", "An ID has only a-z, 0-9 and -.", "legal-koeln"},
		{"id", "1st", "An ID starts with a letter.", "u-1st"},
		{"id", "a--b", "An ID does not end with - and has no --.", "a-b"},
		{"id", strings.Repeat("a", 31), "An ID has at most 30 characters, not 31.", strings.Repeat("a", 23)},
		{"id", "gone", "A deleted instance had the ID “gone”, and its data may still be there.", "gone-2"},
		{"name", "Büro @ München", "", "buero-muenchen"},
		{"name", "東京", "", ""},
		{"name", strings.Repeat("x", 81), "A name has at most 80 characters, not 81.", strings.Repeat("x", 23)},
		{"display", " Dee ", "", ""},
		{"user", "dee", "", ""},
		{"user", "Bob", "“bob” is taken.", ""},
		{"user", "dée", "A user name has only letters without accents, digits and . _ @ + -.", ""},
		{"user", ".dee", "A user name starts with a letter or digit.", ""},
		{"key", "team", "“team” is taken.", ""},
		{"key", "none", "The name none is taken: it has a meaning of its own.", ""},
		{"key", "Team 2", "A key name has only a-z, 0-9 and -.", ""},
	} {
		_, out := v.post(ann, "/admin/check", "field", c.kind, "value", c.value)
		var got fieldCheck
		v.must(json.Unmarshal([]byte(out), &got))
		if got.Message != c.message || got.Suggest != c.suggest || got.Old != (c.value == "gone") {
			t.Errorf("%s %q: %+v", c.kind, c.value, got)
		}
		if c.message == "" || c.kind == "key" { // creating a key needs a password first
			continue
		}
		path, form := "/admin/instances", []string{"id", "fine", "name", "Fine"}
		switch c.kind {
		case "id":
			form[1] = c.value
		case "name":
			form[3] = c.value
		case "user":
			path, form = "/admin/people", []string{"name", c.value, "display", "Typed", "password", password, "again", password}
		}
		status, page := v.post(ann, path, form...)
		page = html.UnescapeString(page)
		if status != 400 || !strings.Contains(page, c.message+"</p>") || !strings.Contains(page, `value="`+c.value+`"`) || strings.Contains(page, password) {
			t.Errorf("the form says something else than %q: %d %s", c.message, status, page)
		}
	}
	if status, _ := v.post(ann, "/admin/check", "field", "password", "value", "x"); status != 503 {
		t.Error("a check there isn't:", status)
	}
}

func TestPicking(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	for name, display := range map[string]string{"mia": "Mia Chen", "sam1": "Sam", "sam2": "Sam"} {
		v.must(v.db.AddUser(name, display, password))
	}
	v.done(ann, "/admin/instances/legal/members", "user", "mia chen", "role", "member")
	if status, out := v.post(ann, "/admin/instances/legal/members", "user", "Sam", "role", "member"); status != 400 || !strings.Contains(out, "2 people are called “Sam”") {
		t.Error(status, out)
	}
	v.done(ann, "/admin/people/bob/instances", "instance", "LEGAL", "role", "member")
	if m, _ := v.db.Members("legal"); len(m) != 2 {
		t.Error(m)
	}

	// A key for a person is that of the instance only they are in.
	keys := v.e.keyStore.(*fakeKeys)
	v.done(ann, "/admin/keys/team/instances", "instance", "ann")
	assigned := func(id string) string { keys.mu.Lock(); defer keys.mu.Unlock(); return keys.assigned[id] }
	if assigned("it") != "team" {
		t.Error(assigned("it"))
	}
	if status, out := v.post(ann, "/admin/keys/team/instances", "instance", "Mia Chen"); status != 400 || !strings.Contains(out, "0 instances where nobody else is a member") {
		t.Error(status, out)
	}
	// Releasing takes only an ID: a name could be that of another instance.
	v.must(v.db.CreateInstance("other", "vanished", false))
	v.done(ann, "/admin/instances/other/key", "key", "team")
	v.done(ann, "/admin/keys", "instance", "vanished", "key", "default")
	if assigned("other") != "team" {
		t.Error("released the key of an instance with that name")
	}
}

func TestHealthOf(t *testing.T) {
	at := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }
	good := managerapi.Health{CheckedAt: at(0), AnsweredAt: at(0), AnswerMS: 20, Memory: 1 << 30, MemoryLimit: 4 << 30, StartedAt: at(time.Hour)}
	with := func(f func(*managerapi.Health)) managerapi.Health { h := good; f(&h); return h }
	full := diskRow{Home: size{Percent: 90}}
	for _, c := range []struct {
		name, state, job string
		m                managerapi.Health
		disk             diskRow
		kind, word       string
	}{
		{"well", "running", "", good, diskRow{}, "running", "Healthy"},
		{"stopped, whatever was measured", "stopped", "", good, diskRow{}, "stopped", "Stopped"},
		{"ended by memory", "stopped", "", managerapi.Health{Ended: true, OutOfMemory: at(0)}, diskRow{}, "stopped", "Stopped: memory ran out"},
		{"ended by memory, started again", "running", "", managerapi.Health{Ended: true, OutOfMemory: at(0)}, diskRow{}, "unchecked", "Running, health not known"},
		{"stopped and full", "stopped", "", managerapi.Health{}, full, "stopped", "Stopped"},
		{"the manager does not answer", "unknown", "", managerapi.Health{}, diskRow{}, "unknown", "Not known"},
		{"never asked", "running", "", managerapi.Health{}, diskRow{}, "unchecked", "Running, health not known"},
		{"asked too long ago", "running", "", with(func(h *managerapi.Health) { h.CheckedAt, h.AnsweredAt = at(10*time.Minute), at(10*time.Minute) }), diskRow{}, "unchecked", "Running, health not known"},
		{"one answer missing", "running", "", with(func(h *managerapi.Health) { h.AnsweredAt = at(35 * time.Second) }), diskRow{}, "running", "Healthy"},
		{"two missing", "running", "", with(func(h *managerapi.Health) { h.AnsweredAt = at(time.Minute) }), diskRow{}, "failed", "Not answering"},
		{"never answered", "running", "", with(func(h *managerapi.Health) { h.AnsweredAt = "" }), diskRow{}, "failed", "Not answering"},
		{"just started", "running", "", with(func(h *managerapi.Health) { h.AnsweredAt, h.StartedAt = "", at(5*time.Second) }), diskRow{}, "unchecked", "Just started"},
		{"slow", "running", "", with(func(h *managerapi.Health) { h.AnswerMS = 1000 }), diskRow{}, "warn", "Answers slowly"},
		{"not slow", "running", "", with(func(h *managerapi.Health) { h.AnswerMS = 999 }), diskRow{}, "running", "Healthy"},
		{"memory at 90%", "running", "", with(func(h *managerapi.Health) { h.Memory = h.MemoryLimit/10*9 + 10 }), diskRow{}, "warn", "Memory nearly full"},
		{"memory not measured", "running", "", with(func(h *managerapi.Health) { h.Memory, h.MemoryLimit = 0, 0 }), diskRow{}, "running", "Healthy"},
		{"disk at 90%", "running", "", good, full, "warn", "Disk nearly full"},
		{"over the disk limit", "running", "", good, diskRow{Tmp: size{Percent: 100, Over: true}}, "warn", "Over the disk limit"},
		{"at work", "running", "Backing up", good, full, "busy", "Backing up"},
	} {
		if h := healthOf(c.state, c.job, c.m, c.disk); h.Kind != c.kind || h.Word != c.word {
			t.Errorf("%s: %s %q, want %s %q", c.name, h.Kind, h.Word, c.kind, c.word)
		}
	}
}

func TestHealthOnPages(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	now := time.Now().UTC()
	v.manager.set(func() {
		v.manager.limits, v.manager.running["it"] = roomNow, "x"
		v.manager.health = map[string]managerapi.Health{"it": {CheckedAt: now.Format(time.RFC3339), AnsweredAt: now.Add(-4 * time.Minute).Format(time.RFC3339), Memory: 39 << 28, MemoryLimit: 10 << 30}}
	})
	if page := v.view(ann, "/admin", 200); !strings.Contains(page, "1 instance does not answer") || !strings.Contains(page, "IT: 9.8 GB of 10 GB") {
		t.Error(page)
	}
	for _, p := range []string{"/admin/instances", "/admin/instances/it"} {
		if page := v.view(ann, p, 200); !strings.Contains(page, "Not answering") || !strings.Contains(page, "4 min ago") || !strings.Contains(page, "9.8 GB") {
			t.Error(p, page)
		}
	}
	v.manager.set(func() {
		v.manager.health["legal"] = managerapi.Health{Ended: true, OutOfMemory: now.Add(-6 * time.Minute).Format(time.RFC3339)}
	})
	for _, p := range []string{"/admin/instances", "/admin/instances/legal"} {
		if page := v.view(ann, p, 200); !strings.Contains(page, "Stopped: memory ran out") || !strings.Contains(page, "6 min ago") {
			t.Error(p, page)
		}
	}
	// A restore replaces what ran out of memory.
	v.must(v.db.Record("instance restore legal-x.tar.gz", "legal"))
	for _, p := range []string{"/admin/instances", "/admin/instances/legal"} {
		if page := v.view(ann, p, 200); strings.Contains(strings.ToLower(page), "memory ran out") {
			t.Error(p, page)
		}
	}
	v.manager.set(func() {
		v.manager.health["legal"] = managerapi.Health{Ended: true, OutOfMemory: now.Add(time.Minute).Format(time.RFC3339Nano)}
	})
	if page := v.view(ann, "/admin/instances/legal", 200); !strings.Contains(page, "Stopped: memory ran out") {
		t.Error("ran out again after the restore", page)
	}
	v.manager.set(func() { v.manager.healthErr = errors.New("no answer") })
	if page := v.view(ann, "/admin", 200); !strings.Contains(page, "Whether they answer is not known right now") || strings.Contains(page, "Healthy") {
		t.Error(page)
	}
	if page := v.view(ann, "/admin/instances/it", 200); !strings.Contains(page, "not known now") || strings.Contains(page, "Healthy") {
		t.Error(page)
	}
}

// The number, the bar and what is free say the same.
func TestDiskTile(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	for _, c := range []struct {
		free, total int64
		want        string
	}{
		{212 << 30, 500 << 30, `212 GB free</span></span><strong>288 GB</strong><small>of 500 GB used</small><svg class="bar" aria-hidden="true"><rect width="58%"`},
		{212<<30 + 600<<20, 500 << 30, "212 GB free</span></span><strong>288 GB</strong>"},
		{9 << 30, 100 << 30, `9 GB free</span></span><strong>91 GB</strong><small>of 100 GB used</small><svg class="bar over" aria-hidden="true"><rect width="91%"`},
	} {
		v.manager.set(func() { v.manager.limits = managerapi.Limits{DiskFree: c.free, DiskTotal: c.total} })
		if page := v.view(ann, "/admin", 200); !strings.Contains(page, c.want) {
			t.Errorf("no %s in %s", c.want, page)
		}
	}
}

func TestAuditLink(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.must(v.db.AddUser("a+b@example.com", "", password))
	link := regexp.MustCompile(`/admin/audit\?person=[^"]+`).FindString(v.view(ann, "/admin/people/a+b@example.com", 200))
	if page := v.view(ann, html.UnescapeString(link), 200); !strings.Contains(page, "created the user") {
		t.Error(link, page)
	}
}

func TestBudgetsOf(t *testing.T) {
	const at = "2027-02-01T00:00:00Z"
	for name, c := range map[string]struct {
		k     aikeys.Entry
		euros float64
		want  []budget
		words string
	}{
		"not the gateway's": {k: aikeys.Entry{Provider: aikeys.Anthropic}},
		"no answer":         {k: aikeys.Entry{BudgetError: true}, want: []budget{{Unknown: true}}},
		"no limit, and then nobody says what was spent": {k: aikeys.Entry{Budget: &aikeys.Budget{Spent: 3}}, want: []budget{{}}},
		"money": {k: aikeys.Entry{Budget: &aikeys.Budget{Limit: 100, Spent: 89.9, Resets: at}},
			want: []budget{{Limit: "$100", Spent: "$89.90", Share: size{Percent: 89}, Resets: at}}},
		"money, nearly": {k: aikeys.Entry{Budget: &aikeys.Budget{Limit: 100, Spent: 90, Resets: at, ResetsExpected: true, Partial: true}},
			want: []budget{{Limit: "$100", Spent: "$90", Share: size{Percent: 90}, Resets: at, Expected: true, Partial: true}}, words: "Nearly used up"},
		"money, used up": {k: aikeys.Entry{Budget: &aikeys.Budget{Limit: 80, Spent: 80.12}}, want: []budget{{Limit: "$80", Spent: "$80.12", Share: size{Percent: 100, Over: true}}}, words: "Used up"},
		"only tokens": {k: aikeys.Entry{Budget: &aikeys.Budget{}, Tokens: &aikeys.Budget{Limit: 5e6, Spent: 4999999, Resets: at}},
			want: []budget{{Limit: "5 million tokens", Spent: "4.99 million", Share: size{Percent: 99}, Resets: at}}, words: "Nearly used up"},
		"both": {k: aikeys.Entry{Budget: &aikeys.Budget{Limit: 100, Spent: 1}, Tokens: &aikeys.Budget{Limit: 400, Spent: 1442}},
			want: []budget{{Limit: "$100", Spent: "$1", Share: size{Percent: 1}}, {Limit: "400 tokens", Spent: "1,442", Share: size{Percent: 100, Over: true}}}, words: "Used up"},
		"euros, for money only": {k: aikeys.Entry{Budget: &aikeys.Budget{Limit: 100, Spent: 0.001}, Tokens: &aikeys.Budget{Limit: 400}}, euros: 0.92,
			want: []budget{{Limit: "€92", Spent: "less than €0.01", Rate: "$1 = €0.92"}, {Limit: "400 tokens", Spent: "0"}}},
		"a model without a price": {k: aikeys.Entry{Budget: &aikeys.Budget{Limit: 100}, NoPrice: []string{"office/a"}},
			want: []budget{{Limit: "$100", Spent: "$0", Note: "office/a may have no price. Then only a token limit stops it, not money."}}},
		"more of them": {k: aikeys.Entry{Budget: &aikeys.Budget{Limit: 100}, NoPrice: []string{"office/a"}, PriceUnknown: []string{"office/b", "office/c"}},
			want: []budget{{Limit: "$100", Spent: "$0", Note: "office/a and 2 more may have no price. Then only a token limit stops them, not money."}}},
	} {
		got := budgetsOf(c.k, c.euros)
		words := ""
		for _, b := range got {
			words += b.Word()
		}
		if !slices.Equal(got, c.want) || words != c.words {
			t.Errorf("%s: %+v %s", name, got, words)
		}
	}
}

func TestEurosPerDollar(t *testing.T) {
	for s, want := range map[string]float64{"": 0, "0.92": 0.92, "1": 1, ".85": 0.85, "0,92": 0.92} {
		if got, err := eurosPerDollar(s); err != nil || got != want {
			t.Error(s, got, err)
		}
	}
	for _, s := range []string{"0", "-1", "92", "0,9,2", "NaN", "inf", "€0.92", "on"} {
		if got, err := eurosPerDollar(s); err == nil || !strings.Contains(err.Error(), "AGENTRUNTIME_EUR_PER_USD") {
			t.Error(s, got, err)
		}
	}
}

// The gateway does not enforce a monthly token limit on the 31st, so the overview must not say that it does.
func TestRefuses(t *testing.T) {
	last, before := time.Date(2027, 1, 31, 12, 0, 0, 0, time.UTC), time.Date(2027, 1, 30, 12, 0, 0, 0, time.UTC)
	month := aikeys.Budget{Limit: 10, Spent: 10, Period: "1M", Resets: "2027-02-01T00:00:00Z"}
	week, rolling, left := month, month, month
	week.Period, rolling.ResetsExpected, left.Spent = "1w", true, 9
	for name, c := range map[string]struct {
		tokens *aikeys.Budget
		now    time.Time
		passes bool
	}{"on the 31st": {&month, last, true}, "the day before": {&month, before, false}, "by week": {&week, last, false},
		"not on the calendar": {&rolling, last, false}, "not used up": {&left, last, false}, "only money": {nil, last, false}} {
		if got := strings.Contains(refuses([]aikeys.Entry{{Tokens: c.tokens}}, c.now), "not today"); got != c.passes {
			t.Error(name, got)
		}
	}
}

// Every admin page with a key's budget shows its token limit too, and what its money does not stop.
func TestTokenLimitOnPages(t *testing.T) {
	keys := &demoKeys{uses: map[string]string{"it": "office", "legal": "team"}, names: []string{"office", "team", "trial"}}
	v := setup(t, func(c *config) { c.keyStore, c.euros = keys, 0.5 })
	ann := v.boss()
	const note, converted = "office/local-model may have no price", "$1 = €0.5"
	for path, want := range map[string][]string{
		"/admin/keys":            {"5.12 million", "5 million tokens", "Used up", "€20", note, converted},
		"/admin/keys/team":       {"5.12 million", "5 million tokens", "Used up", "€20", "Starts again on", converted},
		"/admin/keys/office":     {"€20", note, converted, gatewayGuide},
		"/admin/instances/legal": {"5.12 million", "5 million tokens", "Used up", "€20", converted},
		"/admin": {"1 AI key has used up the budget", "team: €6.20 of €20 until 1 Feb, 5.12 million of 5 million tokens until about 1 Feb", converted,
			"1 AI key has a budget that may not stop it", "office: office/local-model"},
	} {
		page := v.view(ann, path, 200)
		for _, w := range want {
			if !strings.Contains(page, w) {
				t.Errorf("%s: no %q", path, w)
			}
		}
	}
	for _, path := range []string{"/admin/keys/team", "/admin/keys/trial"} {
		if page := v.view(ann, path, 200); strings.Contains(page, "may have no price") {
			t.Error(path, "a false alarm")
		}
	}
}

func TestTimes(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	long := time.Now().Add(-30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	hour := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	for _, c := range []struct{ got, want moment }{
		{agoMoment(hour), moment{hour, "1 h ago", ""}},
		{agoMoment(long), moment{long, long[:10], "date"}},
		{lasting(hour), moment{hour, "1 h", ""}},
		{day("2027-02-01T00:00:00Z"), moment{"2027-02-01T00:00:00Z", "1 Feb", "day"}},
	} {
		if c.got != c.want {
			t.Error(c.got, c.want)
		}
	}
	if u := agoMoment("2027-02-01T10:20:30Z").UTC(); u != "2027-02-01 10:20:30 UTC" {
		t.Error(u)
	}
	// Without the script a time is in UTC and says so.
	if page := v.view(ann, "/admin/audit", 200); !regexp.MustCompile(`<time datetime="[^"]+Z" title="[^"]+ UTC" data-show="clock">20\d\d-\d\d-\d\d \d\d:\d\d:\d\d</time>`).MatchString(page) || !strings.Contains(page, `<span class="nojs"> (UTC)</span>`) {
		t.Error(page)
	}
}

// Refreshing measures no disk, and is no use of an instance.
func TestRefreshing(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	v.stopWatcher()
	for _, p := range []string{"/admin", "/admin/instances", "/admin/instances/it", "/admin/keys"} {
		res := v.want(v.do("GET", host, p, "", cookie(portalCookie, ann), header("X-Refresh", "1")), 200)
		if b, _ := io.ReadAll(res.Body); !strings.Contains(string(b), `<main id="content" data-live>`) {
			t.Error(p, "does not refresh itself")
		}
	}
	v.e.jobs.wg.Wait()
	if n := v.manager.count(&v.manager.measured) + v.manager.count(&v.manager.ensures); n != 0 {
		t.Error("measured or started", n)
	}
	v.view(ann, "/admin/instances", 200)
	v.e.jobs.wg.Wait()
	if n := v.manager.count(&v.manager.measured); n != 1 {
		t.Error("the first look measured", n)
	}
	for _, p := range []string{"/admin/new-instance", "/admin/people/bob", "/admin/instances/it/stop"} {
		if strings.Contains(v.view(ann, p, 200), "data-live>") {
			t.Error(p, "refreshes itself")
		}
	}
}

func TestLimitedSwitch(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	const label = "Limited rights for users<"
	if strings.Contains(v.view(ann, "/admin/instances/it", 200), label) {
		t.Error("shown for one person")
	}
	v.must(v.db.SetLimitedUsers("it", true))
	if !strings.Contains(v.view(ann, "/admin/instances/it", 200), "checked>"+label) {
		t.Error("hidden though it is on")
	}
	v.must(v.db.SetLimitedUsers("it", false))
	v.must(v.db.AddMember("it", "bob", false))
	if !strings.Contains(v.view(ann, "/admin/instances/it", 200), ">"+label) {
		t.Error("not shown for two")
	}
}

// Nobody says that all is well about something nobody knows.
func TestNotAllKnown(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	const unsure = "Not everything is known right now"
	well := map[string]managerapi.Health{"it": {CheckedAt: time.Now().UTC().Format(time.RFC3339), AnsweredAt: time.Now().UTC().Format(time.RFC3339)}}
	v.manager.set(func() { v.manager.limits, v.manager.running["it"], v.manager.health = roomNow, "x", well })
	if page, right := v.overview(ann); !right || strings.Contains(page, unsure) {
		t.Error(page)
	}
	at := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339Nano) }
	v.manager.set(func() { v.manager.health, v.manager.running["it"] = nil, at(5*time.Second) }) // just started
	if page, right := v.overview(ann); !right {
		t.Error(page)
	}
	everywhere := func(word string) {
		t.Helper()
		for _, p := range []string{"/admin", "/admin/instances", "/admin/instances/it"} {
			if page := v.view(ann, p, 200); !strings.Contains(page, `<span class="state unchecked">`+word+"</span>") || regexp.MustCompile(`state running">(Running|Healthy)<`).MatchString(page) {
				t.Errorf("%s does not say %q: %s", p, word, page)
			}
		}
	}
	everywhere("Just started")
	v.manager.set(func() { v.manager.running["it"] = at(5 * time.Minute) }) // never asked
	everywhere("Running, health not known")
	if page, right := v.overview(ann); right || !strings.Contains(page, unsure) || !strings.Contains(page, "Not known how 1 instance does") || !strings.Contains(page, `<a href="/admin/instances/it">IT</a>`) {
		t.Error(page)
	}
	hold := make(chan struct{})
	v.manager.set(func() { v.manager.hold = hold })
	v.done(ann, "/admin/instances/it/backup")
	if page, right := v.overview(ann); !right {
		t.Error("while a backup runs", page)
	}
	close(hold)
	v.settled()
	v.manager.set(func() { v.manager.health, v.manager.healthErr = well, errors.New("no answer") })
	if page, right := v.overview(ann); right || !strings.Contains(page, unsure) {
		t.Error(page)
	}
	everywhere("Running, health not known")
	v.manager.set(func() { v.manager.healthErr = nil })
	v.e.keyStore = &demoKeys{uses: map[string]string{}, names: []string{"unreached"}}
	if page, right := v.overview(ann); right || !strings.Contains(page, unsure) || !strings.Contains(page, `<a href="/admin/keys/unreached">unreached</a>`) {
		t.Error(page)
	}
}

// What is little is not nothing, and nothing is not little.
func TestSmallNumbers(t *testing.T) {
	for _, c := range [][2]string{
		{money(0, 0), "$0"}, {money(0.0031, 0), "less than $0.01"}, {money(0.005, 0), "$0.01"}, {money(20, 0), "$20"}, {money(62.4, 0), "$62.40"},
		{money(62.4, 0.92), "€57.41"}, {money(0, 0.92), "€0"}, {tokens(0), "0"}, {tokens(999), "999"}, {tokens(999999), "999,999"}, {tokens(1e6), "1 million"}, {tokens(4999999), "4.99 million"}, {tokens(25e6), "25 million"},
		{gb(0), "0.0 GB"}, {gb(1), "less than 0.1 GB"}, {gb(51 << 20), "less than 0.1 GB"}, {gb(52 << 20), "0.1 GB"}, {gb(3 << 30), "3.0 GB"},
		{room(350 << 30), "350 GB"}, {room(999 << 30), "999 GB"}, {room(1006 << 30), "1 TB"}, {room(1843 << 30), "1.8 TB"},
	} {
		if c[0] != c[1] {
			t.Errorf("%q, want %q", c[0], c[1])
		}
	}
}

type noDefault struct {
	*fakeKeys
	uses []string
}

func (k noDefault) List(context.Context) (aikeys.Listing, error) {
	return aikeys.Listing{Keys: []aikeys.Entry{{Name: "company", Provider: aikeys.Anthropic, Instances: k.uses}}}, nil
}

// A default key that is missing is a problem only for whoever uses it.
func TestMissingDefaultKey(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	for _, c := range []struct {
		uses []string
		bad  bool
	}{{[]string{"it", "legal"}, false}, {[]string{"it"}, true}} {
		v.e.keyStore = noDefault{uses: c.uses}
		page := v.view(ann, "/admin/keys", 200)
		if strings.Contains(page, "Not set</span>") != c.bad || strings.Contains(page, "<small>not set</small>") == c.bad {
			t.Error(c, page)
		}
	}
}

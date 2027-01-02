package edge

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// demoKeys are AI keys with budgets, in every state the pages can show.
type demoKeys struct {
	mu    sync.Mutex
	uses  map[string]string
	names []string
}

func (k *demoKeys) List(context.Context) (aikeys.Listing, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	entries := map[string]*aikeys.Entry{
		"legal-team": {Name: "legal-team", Provider: aikeys.Gateway, Use: []string{"anthropic"}, Budget: &aikeys.Budget{Limit: 100, Spent: 62.4, Resets: "2027-02-01T00:00:00Z"}},
		"marketing":  {Name: "marketing", Provider: aikeys.Anthropic},
		"research":   {Name: "research", Provider: aikeys.Gateway, Use: []string{"anthropic", "openai"}, Budget: &aikeys.Budget{Limit: 200, Spent: 191.1, Resets: "2027-02-01T00:00:00Z", ResetsExpected: true, Partial: true}},
		"office": {Name: "office", Provider: aikeys.Gateway, Use: []string{"anthropic", "office/local-model"}, NoPrice: []string{"office/local-model"},
			Budget: &aikeys.Budget{Limit: 40, Spent: 3.1, Resets: "2027-02-01T00:00:00Z"}},
		"team": {Name: "team", Provider: aikeys.Gateway, Use: []string{"anthropic", "office/local-model"},
			Budget: &aikeys.Budget{Limit: 40, Spent: 12.4, Resets: "2027-02-01T00:00:00Z"}, Tokens: &aikeys.Budget{Limit: 5e6, Spent: 5123456, Resets: "2027-02-01T00:00:00Z", ResetsExpected: true}},
		"sales":     {Name: "sales", Provider: aikeys.Gateway, Use: []string{"openai"}, Budget: &aikeys.Budget{Limit: 80, Spent: 80.12}},
		"trial":     {Name: "trial", Provider: aikeys.Gateway, Use: []string{"google"}, Budget: &aikeys.Budget{}},
		"unreached": {Name: "unreached", Provider: aikeys.Gateway, Use: []string{"google"}, BudgetError: true},
		"none":      {Name: "none"},
	}
	for id, name := range k.uses {
		if e := entries[name]; e != nil {
			e.Instances = append(e.Instances, id)
		}
	}
	l := aikeys.Listing{DefaultProvider: aikeys.Anthropic}
	for _, name := range k.names {
		l.Keys = append(l.Keys, *entries[name])
	}
	return l, nil
}

func (k *demoKeys) Assign(_ context.Context, instance, key string) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key != aikeys.Default && !slices.Contains(k.names, key) {
		return false, errors.New("no such key")
	}
	k.uses[instance] = key
	return key == "trial", nil
}

func (k *demoKeys) Save(context.Context, string, aikeys.Key, bool) error { return nil }

func (k *demoKeys) Remove(context.Context, string, []string) error { return nil }

// TestInBrowser uses the pages in a real Chrome, with and without the script. It needs CHROME, the path of Chrome, and
// Node.js 22 or later. With SHOTS, a folder, it also takes a picture of every page there.
func TestInBrowser(t *testing.T) {
	chrome := os.Getenv("CHROME")
	if chrome == "" {
		t.Skip("CHROME is not set")
	}
	v := setup(t, func(c *config) {
		c.keyStore = &demoKeys{uses: map[string]string{"legal": "legal-team", "research": "research", "sales": "sales", "jo-berg": "none", "finance": "team", "product": "office"},
			names: []string{"legal-team", "marketing", "office", "research", "sales", "team", "trial", "unreached", "none"}}
	})
	v.boss()
	v.must(v.db.RenameUser("ann", "Ann Admin"))
	v.must(v.db.RenameUser("bob", "Bob Brandt"))
	v.must(v.db.RenameInstance("legal", "Legal department"))
	for name, display := range map[string]string{"alex": "Alex Weber", "jo": "Jo Berg", "kim": "Kim Roth", "lena": "Lena Vogt", "mia": "Mia Chen", "sam1": "Sam Sand", "sam2": "Sam Sand", "priya": "Priya Nair", "tom": "Tom Becker"} {
		v.must(v.db.AddUser(name, display, password))
	}
	for id, name := range map[string]string{"support": "Support", "product": "Product team", "research": "Research", "finance": "Finance", "sales": "Sales", "alex-weber": "Alex Weber", "jo-berg": "Jo Berg", "old": "Old"} {
		v.must(v.db.CreateInstance(id, name, false))
	}
	v.must(v.db.DeleteInstance("old"))
	for _, m := range []struct {
		in, who string
		admin   bool
	}{{"legal", "alex", true}, {"legal", "kim", false}, {"legal", "mia", false}, {"legal", "priya", false}, {"support", "mia", true}, {"support", "tom", false}, {"product", "ann", true},
		{"product", "alex", false}, {"product", "jo", false}, {"product", "tom", false}, {"research", "priya", true}, {"research", "jo", false}, {"finance", "lena", true}, {"finance", "priya", false},
		{"sales", "tom", true}, {"sales", "lena", false}, {"alex-weber", "alex", true}, {"jo-berg", "jo", true}} {
		v.must(v.db.AddMember(m.in, m.who, m.admin))
	}
	v.must(v.db.SetDisabled("kim", true))
	v.must(v.db.SetKeepRunning("research", true))
	for _, j := range [][3]string{{"research", store.JobFailed, "The server's disk is nearly full."}, {"legal", store.JobDone, "Saved as legal-20261230.tar.gz"}} {
		job, err := v.db.AddJob(j[0], "backup", "ann")
		v.must(err)
		v.must(v.db.SetJob(job.ID, j[1], j[2]))
	}
	at := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }
	well := func(memory float64) managerapi.Health {
		return managerapi.Health{CheckedAt: at(0), AnsweredAt: at(0), AnswerMS: 12, Memory: int64(memory * (1 << 30)), MemoryLimit: 4 << 30, StartedAt: at(3 * time.Hour)}
	}
	silent, slow := well(3.9), well(0.9)
	silent.AnsweredAt, silent.OutOfMemory = at(4*time.Minute), at(5*time.Minute)
	slow.AnswerMS = 2300
	disk := func(home float64) managerapi.Usage {
		return managerapi.Usage{Home: managerapi.VolumeUsage{Used: int64(home * (1 << 30)), Files: 9, Limit: 10 << 30, Enforced: true}}
	}
	v.manager.set(func() {
		v.manager.limits = managerapi.Limits{MaxRunning: 8, DiskFree: 212 << 30, DiskTotal: 500 << 30}
		v.manager.usage = map[string]managerapi.Usage{"legal": disk(3.1), "support": disk(2.6), "product": disk(5.9), "research": disk(9.4), "finance": disk(0.8), "sales": disk(1.2), "alex-weber": disk(0.4), "jo-berg": disk(2.2), "it": disk(0.1)}
		for _, id := range []string{"legal", "support", "product", "research", "finance", "it"} {
			v.manager.running[id] = "x"
		}
		v.manager.health = map[string]managerapi.Health{"legal": well(1.6), "support": silent, "product": well(3.7), "research": well(1.9), "finance": slow}
	})
	v.stopWatcher()

	// The browser says when a backup may end.
	hold := make(chan struct{})
	v.manager.set(func() { v.manager.hold = hold })
	front := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/test/end-backups" {
			v.manager.set(func() { v.manager.hold = nil })
			close(hold)
			return
		}
		v.e.ServeHTTP(w, r)
	}))
	defer front.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	run := exec.CommandContext(ctx, "node", "testdata/browser.mjs")
	run.Env = append(os.Environ(), "PORT="+portOf(t, front.Listener.Addr()), "HOST="+host, "PASSWORD="+password)
	out, err := run.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := v.db.Members("legal"); err != nil || len(m) != 5 {
		t.Fatal(m, errors.Join(err))
	}
}

func portOf(t *testing.T, a net.Addr) string {
	t.Helper()
	_, port, err := net.SplitHostPort(a.String())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

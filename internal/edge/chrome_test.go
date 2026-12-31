package edge

import (
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// pageKeys are AI keys with budgets.
type pageKeys struct {
	fakeKeys
	uses map[string]string
}

func (k *pageKeys) List(context.Context) (aikeys.Listing, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	l := aikeys.Listing{DefaultProvider: aikeys.OpenCode, Keys: []aikeys.Entry{
		{Name: "legal-team", Provider: aikeys.Gateway, Budget: &aikeys.Budget{Limit: 100, Spent: 62.4, Period: "1M", Resets: "2027-01-01T00:00:00Z"}},
		{Name: "research", Provider: aikeys.Gateway, Budget: &aikeys.Budget{Limit: 200, Spent: 191.1, Period: "1M", Resets: "2027-01-01T00:00:00Z", ResetsExpected: true, Partial: true}},
		{Name: "sales", Provider: aikeys.Anthropic},
	}}
	for id, name := range k.uses {
		for n := range l.Keys {
			if l.Keys[n].Name == name {
				l.Keys[n].Instances = append(l.Keys[n].Instances, id)
			}
		}
	}
	return l, nil
}

func (k *pageKeys) Assign(_ context.Context, instance, key string) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.uses[instance] = key
	return true, nil
}

// TestPageInChrome runs web/admin/test against a real edge, in a real Chrome, if CHROME_TEST is set. It needs what
// `npm ci` and `npm run build` in web/admin leave behind.
func TestPageInChrome(t *testing.T) {
	if os.Getenv("CHROME_TEST") == "" {
		t.Skip("set CHROME_TEST=1")
	}
	app, err := loadApp(appFiles)
	if err != nil || app == nil {
		t.Fatal("build web/admin first:", err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := fmt.Sprintf("localhost:%d", l.Addr().(*net.TCPAddr).Port)
	v := setup(t, func(c *config) {
		c.app, c.host, c.idle = app, at, 15*time.Minute
		c.keyStore = &pageKeys{uses: map[string]string{"legal": "legal-team"}}
	})

	v.must(v.db.SetPlatformAdmin("ann", true))
	v.must(v.db.RenameUser("ann", "Sam Admin"))
	v.must(v.db.RenameUser("bob", "Jo Berg"))
	v.must(v.db.RenameInstance("legal", "Legal department"))
	for _, p := range [][2]string{{"alex", "Alex Weber"}, {"kim", "Kim Roth"}, {"mia", "Mia Chen"}, {"priya", "Priya Nair"}} {
		v.must(v.db.AddUser(p[0], p[1], password))
		v.must(v.db.AddMember("legal", p[0], p[0] == "alex"))
	}
	v.must(v.db.SetDisabled("kim", true))
	job := func(ago time.Duration, action, actor, message string) {
		v.ahead.Store(-int64(ago))
		defer v.ahead.Store(0)
		j, err := v.db.AddJob("legal", action, actor)
		v.must(err)
		v.must(v.db.SetJob(j.ID, store.JobDone, message))
	}
	job(50*time.Hour, "stop", "mia", "Stopped.")
	job(24*time.Hour, "backup", "ann", "Saved as legal-"+time.Now().Add(-24*time.Hour).UTC().Format("20060102-150405")+".tar.gz")

	stamp := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }
	v.manager.set(func() {
		v.manager.running["legal"] = "1"
		v.manager.usage = map[string]managerapi.Usage{"legal": {Home: managerapi.VolumeUsage{Used: 31 << 30 / 10, Files: 9, Limit: 10 << 30, Enforced: true}, Tmp: managerapi.VolumeUsage{Used: 2 << 30 / 10, Files: 9, Limit: 10 << 30, Enforced: true}}}
		v.manager.health = map[string]managerapi.Health{"legal": {CheckedAt: stamp(0), AnsweredAt: stamp(0), AnswerMS: 4, Memory: 16 << 30 / 10, MemoryLimit: 4 << 30, StartedAt: stamp(3 * time.Hour)}}
	})
	instances, err := v.db.Instances()
	v.must(err)
	v.e.sizes(instances)
	eventually(t, func() bool { _, at := v.e.sizes(instances); return !at.IsZero() })
	users, err := v.db.Users()
	v.must(err)
	var session string
	for _, u := range users {
		if u.Name == "ann" {
			session, err = v.db.NewSession(u.ID)
			v.must(err)
		}
	}

	front := httptest.NewUnstartedServer(v.e)
	front.Listener.Close()
	front.Listener = l
	front.StartTLS()
	defer front.Close()

	cmd := exec.Command("node", "--test", "--test-concurrency=1", "test/instance.test.ts")
	cmd.Dir = "../../web/admin"
	cmd.Env = append(os.Environ(), "PAGE_URL=https://"+at, "PAGE_SESSION="+session)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
	v.logged("ann: member add admin=true legal mia", "ann: instance stop legal")
}

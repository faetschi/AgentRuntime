package edge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// stuckManager can't stop an instance while stuck is set. Lost means that it does, but its answer does not arrive, and
// that someone opens the instance again at once.
type stuckManager struct {
	*fakeManager
	stuck, lost bool
	tries       int
}

func (m *stuckManager) Stop(ctx context.Context, id string) (managerapi.Status, error) {
	m.mu.Lock()
	stuck, lost := m.stuck, m.lost
	m.tries++
	m.mu.Unlock()
	if stuck {
		return managerapi.Status{}, errors.New("no answer")
	}
	status, err := m.fakeManager.Stop(ctx, id)
	if lost {
		m.set(func() { m.running[id] = "opened again" })
		return managerapi.Status{}, errors.New("no answer")
	}
	return status, err
}

// stuck is a runtime whose instance it runs, has ann and bob in it, and can't be stopped.
func stuck(t *testing.T) (*env, *stuckManager, string) {
	m := &stuckManager{stuck: true}
	v := setup(t, func(c *config) { m.fakeManager = c.manager.(*fakeManager); c.manager = m })
	v.stopWatcher()
	v.e.retry = 10 * time.Millisecond
	v.must(v.db.AddMember("it", "bob", false))
	m.set(func() { m.running["it"] = "old run" })
	return v, m, v.boss()
}

func TestRestartIsTriedAgain(t *testing.T) {
	for what, path := range map[string]string{
		"removed": "/admin/instances/it/members/bob/remove", "disabled": "/admin/people/bob/disable", "deleted": "/admin/people/bob/delete",
	} {
		t.Run(what, func(t *testing.T) {
			v, m, ann := stuck(t)
			v.done(ann, path, "confirm", "bob")
			time.Sleep(300 * time.Millisecond)
			if n := m.count(&m.tries); n < 3 || n > 7 {
				t.Fatal("tries in 300 ms:", n)
			}
			eventually(t, func() bool { return v.job("it").State == store.JobRetrying })
			if page := v.view(ann, "/admin/instances/it", 200); !strings.Contains(page, "The last restart failed") || !strings.Contains(page, "tried again until it works") || strings.Contains(page, "Restarting") {
				t.Fatal(page)
			}
			if page := v.view(ann, "/admin", 200); !strings.Contains(page, "1 action failed") {
				t.Fatal(page)
			}

			// Edge itself restarts, and the next one goes on.
			v.e.jobs.stop()
			v.e.jobs.wg.Wait()
			m.set(func() { m.stuck = false })
			next := newEdge(v.e.config)
			v.must(next.resumeJobs())
			next.jobs.wg.Wait()
			if j := v.job("it"); j.State != store.JobDone || j.Message != "Restarted." || m.count(&m.stops) != 1 {
				t.Fatal(j, m.count(&m.stops))
			}
			failed := slices.DeleteFunc(v.log(), func(l string) bool { return l != "ann: instance restart failed it" })
			if len(failed) != 1 {
				t.Fatal("in the audit log:", failed)
			}
		})
	}
}

// What the person left running ended, so the run after that is left alone.
func TestRestartNotTwice(t *testing.T) {
	v, m, ann := stuck(t)
	m.set(func() { m.stuck, m.lost = false, true })
	v.done(ann, "/admin/instances/it/members/bob/remove")
	v.settled()
	m.set(func() {
		if m.tries != 1 || m.running["it"] != "opened again" {
			t.Error(m.tries, m.running)
		}
	})
}

func TestStopWhileRestartFails(t *testing.T) {
	v, m, ann := stuck(t)
	v.done(ann, "/admin/instances/it/members/bob/remove")
	eventually(t, func() bool { return v.job("it").State == store.JobRetrying })
	m.set(func() { m.stuck = false })
	eventually(t, func() bool { status, _ := v.post(ann, "/admin/instances/it/stop"); return status == 303 })
	v.e.jobs.wg.Wait()
	v.settled()
	if out := v.view(ann, "/admin", 200); strings.Contains(out, "action failed") {
		t.Fatal(out)
	}
}

func TestRestartOfDeletedInstance(t *testing.T) {
	v, m, ann := stuck(t)
	m.set(func() { m.err = errors.New("no answer") }) // so nobody knows which run it was
	v.done(ann, "/admin/instances/it/members/bob/remove")
	eventually(t, func() bool { return v.job("it").State == store.JobRetrying })
	eventually(t, func() bool {
		status, _ := v.post(ann, "/admin/instances/it/delete", "confirm", "it")
		return status == 303
	})
	v.must(v.db.CreateInstance("it", "", true))
	m.set(func() { m.err, m.stuck, m.running["it"] = nil, false, "new instance" })
	v.e.jobs.wg.Wait()
	if m.count(&m.tries) != 0 {
		t.Fatal("restarted the new instance")
	}
}

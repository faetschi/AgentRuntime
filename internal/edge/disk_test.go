package edge

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

var (
	lowDiskNow = managerapi.Limits{DiskFree: 9 << 30, DiskTotal: 100 << 30}
	roomNow    = managerapi.Limits{DiskFree: 50 << 30, DiskTotal: 100 << 30}
)

// home is the use of a home with a 20 GB limit the server does not enforce.
func home(gigabytes int64) managerapi.Usage {
	return managerapi.Usage{Home: managerapi.VolumeUsage{Used: gigabytes << 30, Limit: 20 << 30}}
}

// stoppedOverLimit reads which instances were stopped for their disk use, in order.
func (v *env) stoppedOverLimit() (ids []string) {
	for _, line := range v.log() {
		if id, ok := strings.CutPrefix(line, "edge: stop over its disk limit "); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestStopOverLimit(t *testing.T) {
	v := setup(t)
	for _, id := range []string{"small", "big", "bigger", "tmp", "backup", "enforced", "asleep"} {
		v.must(v.db.CreateInstance(id, id, false))
	}
	m := v.manager
	enforced := home(100)
	enforced.Home.Enforced = true
	busy := home(90)
	busy.Busy = true
	inTmp := home(1)
	inTmp.Tmp = managerapi.VolumeUsage{Used: 30 << 30, Limit: 20 << 30}
	m.set(func() {
		for _, id := range []string{"small", "big", "bigger", "tmp", "backup", "enforced"} {
			m.running[id] = "x"
		}
		m.usage = map[string]managerapi.Usage{"small": home(20), "big": home(25), "bigger": home(40), "tmp": inTmp,
			"backup": busy, "enforced": enforced, "asleep": home(500)}
		m.limits = roomNow
	})

	v.e.stopOverLimit(t.Context())
	if n := m.count(&m.measured); n != 0 || len(v.stoppedOverLimit()) != 0 {
		t.Fatal("measured or stopped with room on the disk:", n, v.stoppedOverLimit())
	}

	// Room again after the second stop.
	m.set(func() {
		m.limits = lowDiskNow
		m.onStop = func() {
			if m.stops == 2 {
				m.limits = roomNow
			}
		}
	})
	v.e.stopOverLimit(t.Context())
	if got := v.stoppedOverLimit(); !slices.Equal(got, []string{"bigger", "tmp"}) {
		t.Fatal("not the largest first, one at a time:", got)
	}

	// The disk stays low: all that are over, and nothing else.
	m.set(func() { m.limits, m.onStop = lowDiskNow, nil })
	v.e.stopOverLimit(t.Context())
	if got := v.stoppedOverLimit(); !slices.Equal(got, []string{"bigger", "tmp", "big"}) {
		t.Fatal(got)
	}
	for _, id := range []string{"small", "backup", "enforced"} {
		if _, ok := m.running[id]; !ok {
			t.Error("stopped:", id)
		}
	}
}

func TestStartOverLimit(t *testing.T) {
	v := setup(t)
	ann := v.login("ann")
	m := v.manager
	open := func() (int, string) {
		res := v.do("POST", host, "/open/it", "", portalOrigin, cookie(portalCookie, ann))
		page, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(page)
	}
	m.set(func() { m.limits, m.usage = lowDiskNow, map[string]managerapi.Usage{"it": home(21)} })
	if code, page := open(); code != 503 || !strings.Contains(page, "21.0 GB of its 20.0 GB") || !strings.Contains(page, "administrator") {
		t.Fatal(code, page)
	}
	if m.count(&m.ensures) != 0 {
		t.Fatal("started over its limit")
	}
	// With room on the disk it starts, and is not even measured.
	m.set(func() { m.limits, m.measured = roomNow, 0 })
	if code, page := open(); code != 200 || m.count(&m.ensures) != 1 || m.count(&m.measured) != 0 {
		t.Fatal(code, page)
	}
	// Running already: opening it asks nothing.
	m.set(func() { m.limits = lowDiskNow })
	if code, _ := open(); code != 200 || m.count(&m.measured) != 0 {
		t.Fatal(code, m.count(&m.measured))
	}
	// Under its limit it starts also with a low disk.
	m.set(func() { delete(m.running, "it"); m.usage["it"] = home(19) })
	if code, page := open(); code != 200 || m.count(&m.measured) != 1 {
		t.Fatal(code, page)
	}
}

// One that is kept running is not measured again at every try.
func TestKeepRunningOverLimit(t *testing.T) {
	v := setup(t)
	m := v.manager
	m.set(func() { m.limits, m.usage = lowDiskNow, map[string]managerapi.Usage{"it": home(21)} })
	v.must(v.db.SetKeepRunning("it", true))
	eventually(t, func() bool { return m.count(&m.measured) == 1 })
	i := v.e.instance("it")
	i.mu.Lock()
	later := i.kept
	i.mu.Unlock()
	if time.Until(later) < 4*time.Minute {
		t.Fatal("tries again at", later)
	}
}

func TestDiskOnAdminPages(t *testing.T) {
	v := setup(t)
	ann := v.boss()
	old := home(3)
	old.Tmp = managerapi.VolumeUsage{Used: -1, Limit: 20 << 30}
	v.manager.set(func() { v.manager.usage = map[string]managerapi.Usage{"it": old} })
	v.view(ann, "/admin/instances", 200) // starts measuring and does not wait
	eventually(t, func() bool { return strings.Contains(v.view(ann, "/admin/instances", 200), "3.0 GB") })
	for _, page := range []string{v.view(ann, "/admin/instances", 200), v.view(ann, "/admin/instances/it", 200)} {
		for _, want := range []string{"3.0 GB, /tmp unknown", "20.0 GB each", "not enforced", "measured just now"} {
			if !strings.Contains(page, want) {
				t.Error("missing", want, page)
			}
		}
	}
	if n := v.manager.count(&v.manager.measured); n != 1 {
		t.Error("measured", n, "times")
	}
}

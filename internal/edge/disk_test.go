package edge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

func TestDiskLow(t *testing.T) {
	for name, c := range map[string]struct {
		managerapi.Limits
		low bool
	}{
		"unknown":                 {managerapi.Limits{}, false},
		"few bytes":               {managerapi.Limits{DiskFree: 9 << 30, DiskTotal: 100 << 30, FilesFree: 5e6, FilesTotal: 6e6}, true},
		"few files":               {managerapi.Limits{DiskFree: 90 << 30, DiskTotal: 100 << 30, FilesFree: 6e5, FilesTotal: 65e5}, true},
		"few files, a big disk":   {managerapi.Limits{DiskFree: 9 << 40, DiskTotal: 10 << 40, FilesFree: 13e5, FilesTotal: 6e8}, true},
		"enough on a big disk":    {managerapi.Limits{DiskFree: 9 << 40, DiskTotal: 10 << 40, FilesFree: 14e5, FilesTotal: 6e8}, false},
		"btrfs has no such total": {managerapi.Limits{DiskFree: 50 << 30, DiskTotal: 100 << 30}, false},
		// 100 GB with 1 million files, filled with data to just above the level: XFS then has room for 21 million more.
		"XFS": {managerapi.Limits{DiskFree: 10 << 30, DiskTotal: 100 << 30, FilesFree: 10 << 30 / 512, FilesTotal: 1e6 + 10<<30/512}, false},
	} {
		if diskLow(c.Limits) != c.low {
			t.Error(name)
		}
	}
}

func TestStopOverLimit(t *testing.T) {
	v := setup(t)
	for _, id := range []string{"small", "big", "bigger", "tmp", "backup", "moved", "files", "unknown", "asleep"} {
		v.must(v.db.CreateInstance(id, id, false))
	}
	m := v.manager
	// The filesystem says its limit holds, but it counts less for the instance than there is.
	moved := home(100)
	moved.Home.Enforced = true
	files := home(1)
	files.Tmp = managerapi.VolumeUsage{Files: 8e6, Limit: 20 << 30, Enforced: true}
	unknown := home(1)
	unknown.Tmp = managerapi.VolumeUsage{Used: -1, Files: -1, Limit: 20 << 30}
	busy := home(90)
	busy.Busy = true
	inTmp := home(1)
	inTmp.Tmp = managerapi.VolumeUsage{Used: 30 << 30, Limit: 20 << 30}
	m.set(func() {
		for _, id := range []string{"small", "big", "bigger", "tmp", "backup", "moved", "files", "unknown"} {
			m.running[id] = "x"
		}
		m.usage = map[string]managerapi.Usage{"small": home(20), "big": home(25), "bigger": home(40), "tmp": inTmp,
			"backup": busy, "moved": moved, "files": files, "unknown": unknown, "asleep": home(500)}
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
	if got := v.stoppedOverLimit(); !slices.Equal(got, []string{"moved", "files"}) {
		t.Fatal("not the one furthest over first, one at a time:", got)
	}

	// The disk stays low: all that are over, and nothing else.
	m.set(func() { m.limits, m.onStop = lowDiskNow, nil })
	v.e.stopOverLimit(t.Context())
	if got := v.stoppedOverLimit(); !slices.Equal(got, []string{"moved", "files", "bigger", "tmp", "big"}) {
		t.Fatal(got)
	}
	for _, id := range []string{"small", "backup", "unknown"} {
		if _, ok := m.running[id]; !ok {
			t.Error("stopped:", id)
		}
	}
}

// While the disk is low, the overview names those that may be over their limit without anyone knowing.
func TestUnmeasuredOnOverview(t *testing.T) {
	v := setup(t)
	ann, m := v.boss(), v.manager
	unknown := home(1)
	unknown.Home.Used = -1
	m.set(func() {
		m.running["it"], m.running["legal"] = "x", "x"
		m.usage = map[string]managerapi.Usage{"it": unknown, "legal": home(1)}
	})
	names := func(limits managerapi.Limits, err error) (it, legal bool) {
		m.set(func() { m.limits, m.usageErr = limits, err })
		v.e.stopOverLimit(t.Context())
		_, notice, _ := strings.Cut(v.view(ann, "/admin", 200), "could not be measured")
		notice, _, _ = strings.Cut(notice, "</li>")
		return strings.Contains(notice, "/admin/instances/it"), strings.Contains(notice, "/admin/instances/legal")
	}
	if it, legal := names(lowDiskNow, nil); !it || legal {
		t.Error("one of two not measured:", it, legal)
	}
	if !strings.Contains(v.view(ann, "/admin", 200), `href="`+diskGuide+`"`) {
		t.Error("no link to the guide about the disk")
	}
	if it, legal := names(lowDiskNow, errors.New("no answer")); !it || !legal {
		t.Error("none measured:", it, legal)
	}
	if it, legal := names(roomNow, nil); it || legal {
		t.Error("with room on the disk:", it, legal)
	}
}

// One that could not be measured several times is counted while its programs are held, and only stopped for what
// that shows. Honest work goes on.
func TestUncountable(t *testing.T) {
	v := setup(t)
	m := v.manager
	unknown := home(1)
	unknown.Home.Used, unknown.Home.Files = -1, -1
	noLimit := unknown
	noLimit.Home.Limit = 0
	ids := []string{"busy", "hides", "nests", "silent", "free"}
	m.set(func() {
		m.limits = lowDiskNow
		m.usage = map[string]managerapi.Usage{"free": noLimit}
		m.still = map[string]managerapi.Usage{"busy": home(19), "hides": home(21), "nests": unknown} // no answer for "silent"
		for _, id := range ids {
			v.must(v.db.CreateInstance(id, id, false))
			m.running[id] = "x"
			if id != "free" {
				m.usage[id] = unknown
			}
		}
	})
	stopped := func() (lines []string) {
		for _, line := range v.log() {
			if strings.HasPrefix(line, "edge: stop ") {
				lines = append(lines, line)
			}
		}
		return lines
	}
	v.e.stopOverLimit(t.Context())
	m.set(func() { m.usage["hides"] = home(1) }) // the folder was missed
	v.e.stopOverLimit(t.Context())
	m.set(func() { m.usage["hides"] = unknown })
	if len(m.held) != 0 || len(stopped()) != 0 {
		t.Fatal("after two looks:", m.held, stopped())
	}
	v.e.stopOverLimit(t.Context())
	v.e.stopOverLimit(t.Context())
	slices.Sort(m.held)
	if !slices.Equal(m.held, []string{"busy", "hides", "nests", "silent", "silent"}) {
		t.Error("held:", m.held)
	}
	got := stopped()
	slices.Sort(got)
	if !slices.Equal(got, []string{"edge: stop over its disk limit hides", "edge: stop with files that can't be counted nests"}) {
		t.Error(got)
	}
	// Each look holds the one that is still not known, and the others only after three more.
	m.set(func() { m.held = nil })
	v.e.stopOverLimit(t.Context())
	if !slices.Equal(m.held, []string{"silent"}) {
		t.Error("held:", m.held)
	}

	// It does not start again meanwhile, also when counting takes longer than a start waits.
	m.set(func() { m.usageErr = context.DeadlineExceeded })
	if err := v.e.mayStart(t.Context(), "nests"); err == nil || !strings.Contains(unavailableMessage(err), "files that can't be counted") {
		t.Error("started:", err)
	}
	if err := v.e.mayStart(t.Context(), "silent"); err != nil {
		t.Error("not started:", err)
	}
	m.set(func() { m.usageErr = nil })
	if v.e.mayStart(t.Context(), "nests") == nil || v.e.mayStart(t.Context(), "free") != nil {
		t.Error("wrong start of one that can't be counted")
	}
	m.set(func() { m.usage["nests"] = home(1) }) // cleaned up
	if err := v.e.mayStart(t.Context(), "nests"); err != nil {
		t.Error(err)
	}
	// With room on the disk everything is forgotten.
	m.set(func() { m.limits = roomNow })
	v.e.stopOverLimit(t.Context())
	m.set(func() { m.limits, m.usageErr = lowDiskNow, context.DeadlineExceeded })
	if err := v.e.mayStart(t.Context(), "nests"); err != nil {
		t.Error(err)
	}
}

// Measuring may take minutes. A start does not wait for that, and many starts at once measure one after the other.
func TestStartDoesNotWaitForMeasuring(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &fakeManager{limits: lowDiskNow, slow: 15 * time.Second, usage: map[string]managerapi.Usage{"it": home(21)}}
		e := &edge{config: config{manager: m}}
		e.disk.start = make(chan struct{}, 1)
		began := time.Now()
		var wg sync.WaitGroup
		var refused atomic.Int32
		for range 5 {
			wg.Go(func() {
				if e.mayStart(t.Context(), "it") != nil {
					refused.Add(1)
				}
				if waited := time.Since(began); waited > 20*time.Second {
					t.Error("waited", waited)
				}
			})
		}
		wg.Wait()
		if m.most != 1 || refused.Load() != 1 {
			t.Errorf("%d measured at once, %d refused", m.most, refused.Load())
		}
	})
}

// The next look comes a minute after the last one ended, however long that took.
func TestLooksAreApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &fakeManager{limits: lowDiskNow, slow: 100 * time.Second, running: map[string]string{"it": "x"}}
		e := &edge{config: config{manager: m}}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		e.watchDisk(ctx)
		if n := m.count(&m.measured); n != 4 { // every 160 seconds
			t.Error("measured", n, "times in 10 minutes")
		}
	})
}

// With 100 instances and time for 10 a look, each gets its turn, the one known to be over its limit first, and nobody is
// held or stopped only because the turn did not come.
func TestHundredSlowInstances(t *testing.T) {
	v := setup(t)
	m := v.manager
	var ids []string
	m.set(func() {
		m.usage = map[string]managerapi.Usage{}
		for n := range 100 {
			id := fmt.Sprintf("i%02d", n)
			ids = append(ids, id)
			v.must(v.db.CreateInstance(id, id, false))
			m.running[id], m.usage[id] = "x", home(1)
		}
		m.usage["i70"] = home(21)
	})
	// The admin page measured them with room on the disk.
	if _, err := v.e.measure(t.Context(), slices.Clone(ids), false); err != nil {
		t.Fatal(err)
	}
	m.set(func() { m.limits, m.reach = lowDiskNow, 10 })
	turns := map[string]int{}
	for look := range 20 {
		time.Sleep(20 * time.Millisecond) // looks are a minute apart, and Windows's clock is coarse
		v.e.stopOverLimit(t.Context())
		if got := v.stoppedOverLimit(); !slices.Equal(got, []string{"i70"}) {
			t.Fatal("stopped after look", look+1, got)
		}
		for _, id := range m.reached {
			turns[id]++
		}
		if n := len(v.e.unmeasured()); n < 89 {
			t.Error("the overview names only", n)
		}
	}
	for _, id := range ids {
		if id != "i70" && turns[id] < 2 {
			t.Error(id, "was measured", turns[id], "times in 20 looks")
		}
	}
	if len(m.held) != 0 || len(m.running) != 99 {
		t.Error("held", m.held, "running", len(m.running))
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
	// Too many files are over the limit too.
	m.set(func() {
		delete(m.running, "it")
		m.limits = lowDiskNow
		m.usage["it"] = managerapi.Usage{Home: managerapi.VolumeUsage{Used: 1, Files: 2621441, Limit: 20 << 30}}
	})
	if code, page := open(); code != 503 || !strings.Contains(page, "more files than its disk limit allows (2621440)") {
		t.Fatal(code, page)
	}
	m.set(func() { m.running["it"], m.measured = "xx", 0 })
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
	old.Tmp = managerapi.VolumeUsage{Used: -1, Files: -1, Limit: 20 << 30}
	old.Home.Files = 3e6
	v.manager.set(func() { v.manager.usage = map[string]managerapi.Usage{"it": old} })
	v.view(ann, "/admin/instances", 200) // starts measuring and does not wait
	eventually(t, func() bool { return strings.Contains(v.view(ann, "/admin/instances", 200), "3.0 GB") })
	for _, page := range []string{v.view(ann, "/admin/instances", 200), v.view(ann, "/admin/instances/it", 200)} {
		for _, want := range []string{"3.0 GB in too many files (limit 2621440)", "of 20 GB", "not enforced", "measured just now"} {
			if !strings.Contains(page, want) {
				t.Error("missing", want, page)
			}
		}
		if !regexp.MustCompile(`Temporary files</span><span class="num"><strong>unknown|\+ unknown temporary`).MatchString(page) {
			t.Error("does not say that /tmp is unknown", page)
		}
		if strings.Contains(page, "unknown (") {
			t.Error("a reason nobody knows", page)
		}
	}
	if n := v.manager.count(&v.manager.measured); n != 1 {
		t.Error("measured", n, "times")
	}
	if got := diskText(map[string]managerapi.Usage{"it": {Skipped: true}}, time.Now(), "it"); got.Home.Text != "unknown" {
		t.Error("one whose turn did not come:", got)
	}
}

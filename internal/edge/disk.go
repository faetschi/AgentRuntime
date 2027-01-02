package edge

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// How the disk limit holds where the server can't enforce it, which it can never for the number of files: while the disk
// is low, edge stops running instances that are over it, and does not start them. The manager measures, which looks at
// every file, so only then and for the admin page.

const (
	measureWait  = 6 * time.Minute  // longer than the manager takes at most
	measureStart = 20 * time.Second // how long a start waits for it, its turn included
	measureEvery = time.Minute      // how old the admin page's sizes get before they are measured again

	// Folders that come and go make a count fail, in honest work as well as on purpose. So after this many looks that
	// could not measure an instance, its programs are held for one more. A look that could, in between, changes nothing:
	// a folder that is moved at the right moment is missed without a sign.
	missedLooks = 3
	uncountable = 1 << 30 // in place of the looks: the one with its programs held failed too
)

// diskLow is the level at which the admin overview warns and the manager refuses backups. It refuses starts and restores
// at half of it.
func diskLow(l managerapi.Limits) bool { return l.Low(managerapi.BackupLevel) }

func (e *edge) lowDisk(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	l, err := e.manager.Limits(ctx)
	if err != nil {
		slog.Warn("reading the manager's limits", "error", err)
		return false
	}
	return diskLow(l)
}

func gb(bytes int64) string {
	size := float64(bytes) / (1 << 30)
	if size > 0 && size < 0.05 {
		return "less than 0.1 GB"
	}
	return fmt.Sprintf("%.1f GB", size)
}

// room is the size of a whole disk, or what is free of it.
func room(bytes int64) string {
	if whole := bytes >> 30; whole < 1000 {
		return fmt.Sprintf("%d GB", whole)
	}
	return strings.Replace(fmt.Sprintf("%.1f TB", float64(bytes)/(1<<40)), ".0 TB", " TB", 1)
}

// overLimit is why an instance is not started while the disk is low.
type overLimit managerapi.VolumeUsage

// holds says how much there is, as in "it holds ...".
func (o overLimit) holds() string {
	if o.Used < 0 {
		return "files that can't be counted"
	}
	if o.Used > o.Limit {
		return gb(o.Used) + " of its " + gb(o.Limit) + " disk limit"
	}
	return fmt.Sprintf("more files than its disk limit allows (%d)", managerapi.VolumeUsage(o).FileLimit())
}

func (o overLimit) Error() string { return "holds " + o.holds() }

// mayStart is nil unless the disk is low and the instance is known to be over its limit, or can't be counted.
func (e *edge) mayStart(ctx context.Context, id string) error {
	if !e.lowDisk(ctx) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, measureStart)
	defer cancel()
	// One at a time: after a reboot many start at once.
	var all map[string]managerapi.Usage
	var err error
	select {
	case e.disk.start <- struct{}{}:
		all, err = e.manager.Usage(ctx, id)
		<-e.disk.start
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		if e.missed(id) >= uncountable {
			return overLimit{Used: -1}
		}
		// It starts: the next look at all that run has more time, and the manager refuses starts on a nearly full disk.
		slog.Warn("starting an instance without knowing whether it is over its disk limit", "instance", id, "error", err)
		return nil
	}
	v, over := all[id].Over()
	switch {
	case all[id].Busy:
		return nil
	case over:
		return overLimit(v)
	case all[id].Unmeasured(): // though nothing runs in it
		return overLimit{Used: -1}
	}
	return nil
}

// watchDisk calls stopOverLimit, a minute after the last one ended: one can take longer than that.
func (e *edge) watchDisk(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
			e.stopOverLimit(ctx)
		}
	}
}

// stopOverLimit stops, while the disk is low, running instances that are over their limit: the one furthest over it
// first, one at a time, until there is room again. Then those that can't even be counted while their programs are held.
// Their data stays.
func (e *edge) stopOverLimit(ctx context.Context) {
	if !e.lowDisk(ctx) {
		e.setUnmeasured(nil)
		e.disk.mu.Lock()
		defer e.disk.mu.Unlock()
		clear(e.disk.missed)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	states, err := e.manager.List(ctx)
	if err != nil {
		slog.Error("listing instance states", "error", err)
		return
	}
	var running []string
	for id, s := range states {
		if s.State == managerapi.Running {
			running = append(running, id)
		}
	}
	if len(running) == 0 {
		e.setUnmeasured(nil)
		return
	}
	all, err := e.measure(ctx, running, true)
	if err != nil {
		slog.Error("measuring the instances", "error", err)
		e.setUnmeasured(running)
		return
	}
	var unmeasured []string
	for _, id := range running {
		switch {
		case all[id].Skipped:
			unmeasured = append(unmeasured, id)
		case all[id].Unmeasured():
			unmeasured = append(unmeasured, id)
			e.setMissed(id, e.missed(id)+1)
		case e.missed(id) >= uncountable:
			e.setMissed(id, 0)
		}
	}
	e.setUnmeasured(slices.Clone(unmeasured))
	over := slices.DeleteFunc(running, func(id string) bool {
		_, over := all[id].Over()
		return !over || all[id].Busy // a backup or restore is left alone
	})
	share := func(id string) float64 { v, _ := all[id].Over(); return v.Share() }
	slices.SortFunc(over, func(a, b string) int { return cmp.Or(cmp.Compare(share(b), share(a)), cmp.Compare(a, b)) })
	for _, id := range over {
		e.stopOne(ctx, id, "over its disk limit")
		if !e.lowDisk(ctx) {
			return
		}
	}
	for _, id := range unmeasured {
		if e.missed(id) < missedLooks || all[id].Busy || slices.Contains(over, id) {
			continue
		}
		u, err := e.usageStill(ctx, id)
		_, isOver := u.Over()
		switch {
		case err != nil: // that says nothing about the instance
			slog.Warn("measuring an instance while its programs are held", "instance", id, "error", err)
			continue
		case isOver:
			e.stopOne(ctx, id, "over its disk limit")
		case u.Unmeasured():
			e.setMissed(id, uncountable)
			e.stopOne(ctx, id, "with files that can't be counted")
		default:
			slog.Info("measured with its programs held: under its disk limit", "instance", id)
			e.setMissed(id, 0)
			continue
		}
		if !e.lowDisk(ctx) {
			return
		}
	}
}

// turn is what decides when an instance is measured, if there is not time for all.
type turn struct {
	at    time.Time // of its last one
	share float64   // of its disk limit, then
}

// measure asks the manager for the sizes of these instances. The one whose last turn is longest ago comes first, so each
// gets one; among equals the one that took most of its limit. With overFirst, those that were over it come before all.
func (e *edge) measure(ctx context.Context, ids []string, overFirst bool) (map[string]managerapi.Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, measureWait)
	defer cancel()
	e.disk.mu.Lock()
	turns := maps.Clone(e.disk.turns)
	e.disk.mu.Unlock()
	slices.SortFunc(ids, func(a, b string) int {
		x, y := turns[a], turns[b]
		if overFirst && (x.share > 1) != (y.share > 1) {
			return cmp.Compare(y.share, x.share)
		}
		return cmp.Or(x.at.Compare(y.at), cmp.Compare(y.share, x.share))
	})
	all, err := e.manager.Usage(ctx, ids...)
	if err != nil {
		return nil, err
	}
	e.disk.mu.Lock()
	defer e.disk.mu.Unlock()
	if e.disk.turns == nil {
		e.disk.turns = map[string]turn{}
	}
	now := time.Now()
	for id, u := range all {
		if !u.Skipped {
			v, _ := u.Over()
			e.disk.turns[id] = turn{now, v.Share()}
		}
	}
	return all, nil
}

// missed is how many looks could not measure the instance since its programs were last held for one, or uncountable.
func (e *edge) missed(id string) int {
	e.disk.mu.Lock()
	defer e.disk.mu.Unlock()
	return e.disk.missed[id]
}

func (e *edge) setMissed(id string, looks int) {
	e.disk.mu.Lock()
	defer e.disk.mu.Unlock()
	if e.disk.missed == nil {
		e.disk.missed = map[string]int{}
	}
	e.disk.missed[id] = looks
}

func (e *edge) usageStill(ctx context.Context, id string) (managerapi.Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, measureWait)
	defer cancel()
	return e.manager.UsageStill(ctx, id)
}

// setUnmeasured keeps, for the admin overview, which running instances may be over their limit without anyone knowing.
func (e *edge) setUnmeasured(ids []string) {
	slices.Sort(ids)
	if len(ids) > 0 {
		slog.Warn("the disk is low and these instances could not be measured, so they may be over their disk limit", "instances", ids)
	}
	e.disk.mu.Lock()
	defer e.disk.mu.Unlock()
	e.disk.unmeasured = ids
}

func (e *edge) unmeasured() []string {
	e.disk.mu.Lock()
	defer e.disk.mu.Unlock()
	return e.disk.unmeasured
}

func (e *edge) stopOne(ctx context.Context, id, why string) {
	i := e.instance(id)
	i.mu.Lock()
	defer i.mu.Unlock()
	// A call still waiting for its turn at the manager, behind a backup, is dropped when this ends.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	status, err := e.manager.Status(ctx, id)
	if err != nil {
		slog.Error("reading instance state", "instance", id, "error", err)
		return
	}
	if status.State == managerapi.Running {
		e.stopAndRecord(ctx, i, id, why)
	}
}

// diskSizes is the admin page's last measurement, and what the others share.
type diskSizes struct {
	start chan struct{} // held while an instance is measured before its start

	mu         sync.Mutex // guards the rest
	of         map[string]managerapi.Usage
	at, tried  time.Time // of the last successful measurement, and of the last one
	measuring  bool
	unmeasured []string
	missed     map[string]int
	turns      map[string]turn
}

// sizes returns the last measurement and when it was made, the zero time if never. An old one is made anew in the
// background, so no page waits for it.
func (e *edge) sizes(instances []store.Instance) (map[string]managerapi.Usage, time.Time) {
	e.disk.mu.Lock()
	defer e.disk.mu.Unlock()
	if !e.disk.measuring && time.Since(e.disk.tried) >= measureEvery && len(instances) > 0 {
		e.disk.measuring = true
		ids := make([]string, len(instances))
		for n, i := range instances {
			ids[n] = i.ID
		}
		e.jobs.wg.Go(func() {
			all, err := e.measure(e.jobs.ctx, ids, false)
			e.disk.mu.Lock()
			defer e.disk.mu.Unlock()
			e.disk.measuring, e.disk.tried = false, time.Now()
			if err != nil {
				slog.Warn("measuring the instances", "error", err)
				return
			}
			e.disk.of, e.disk.at = all, e.disk.tried
		})
	}
	return e.disk.of, e.disk.at
}

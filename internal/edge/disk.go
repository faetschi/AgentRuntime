package edge

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// How the disk limit holds where the server can't enforce it: while the disk is low, edge stops running instances that
// are over it, and does not start them. The manager measures, which reads every file, so only then and for the admin page.

const (
	measureWait  = 3 * time.Minute // longer than the manager takes at most
	measureEvery = time.Minute     // how old the admin page's sizes get before they are measured again
)

// diskLow is the level at which the admin overview warns. The manager refuses starts and backups at half of it.
func diskLow(l managerapi.Limits) bool {
	return l.DiskTotal > 0 && l.DiskFree < min(l.DiskTotal/10, 10<<30)
}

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

func gb(bytes int64) string { return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30)) }

// overLimit is why an instance is not started while the disk is low.
type overLimit managerapi.VolumeUsage

func (o overLimit) Error() string {
	return "over its disk limit: " + gb(o.Used) + " of " + gb(o.Limit)
}

// mayStart is nil unless the disk is low and the instance is over its limit.
func (e *edge) mayStart(ctx context.Context, id string) error {
	if !e.lowDisk(ctx) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, measureWait)
	defer cancel()
	all, err := e.manager.Usage(ctx, true, id)
	if err != nil {
		slog.Error("measuring an instance", "instance", id, "error", err)
		return nil // the manager still refuses starts when the disk is nearly full
	}
	if v, over := all[id].Over(); over && !all[id].Busy {
		return overLimit(v)
	}
	return nil
}

// stopOverLimit stops, while the disk is low, running instances that are over their limit: the largest first, one at a
// time, until there is room again. Their data stays.
func (e *edge) stopOverLimit(ctx context.Context) {
	if !e.lowDisk(ctx) {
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
		return
	}
	measure, done := context.WithTimeout(ctx, measureWait)
	defer done()
	all, err := e.manager.Usage(measure, true, running...)
	if err != nil {
		slog.Error("measuring the instances", "error", err)
		return
	}
	over := slices.DeleteFunc(running, func(id string) bool {
		_, over := all[id].Over()
		return !over || all[id].Busy // a backup or restore is left alone
	})
	slices.SortFunc(over, func(a, b string) int { return cmp.Or(cmp.Compare(all[b].Size(), all[a].Size()), cmp.Compare(a, b)) })
	for _, id := range over {
		e.stopOne(ctx, id)
		if !e.lowDisk(ctx) {
			return
		}
	}
}

func (e *edge) stopOne(ctx context.Context, id string) {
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
		e.stopAndRecord(ctx, i, id, "over its disk limit")
	}
}

// diskSizes is the admin page's last measurement.
type diskSizes struct {
	mu        sync.Mutex
	of        map[string]managerapi.Usage
	at, tried time.Time // of the last successful measurement, and of the last one
	measuring bool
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
			ctx, cancel := context.WithTimeout(e.jobs.ctx, measureWait)
			defer cancel()
			all, err := e.manager.Usage(ctx, false, ids...)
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

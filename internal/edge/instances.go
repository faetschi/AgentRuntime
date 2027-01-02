package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/note"
	"github.com/faetschi/agentruntime/internal/store"
)

var (
	errStopped     = errors.New("the instance is stopped")
	errUnconfirmed = errors.New("the manager must be asked first")
	errOnPurpose   = errors.New("the instance was stopped on purpose")
)

// wake is who wants an instance, which decides what may be done for them. Each may do what those before it may.
type wake int

const (
	byNobody    wake = iota // a request like any other: starts nothing
	byReconnect             // a page that was left open: starts it, if it was not stopped on purpose and there is a place
	byVisit                 // someone loads a page: may also stop an unused instance to make room
	byPortal                // someone opens it in the portal, or it is set to keep running: also after a stop on purpose
)

// programsFor is how long after the last use programs keep an instance running, so that a forgotten one ends some day.
const programsFor = 12 * time.Hour

// After this many idle checks in a row that can't count the workers or programs, an instance nobody is connected to is stopped.
const unreadChecks int32 = 3

type instance struct {
	// mu serialises start, sync and stop, and guards the next four. Requests to a confirmed run don't wait for it, so
	// whoever starts, syncs or stops the instance calls forget or claim first.
	mu      sync.Mutex
	retryAt time.Time
	kept    time.Time // when a keep-running instance is next checked
	began   time.Time // when edge last started it
	silent  time.Time // until when a confirmed run is not asked about again, as the manager did not answer

	unread atomic.Int32 // idle checks in a row that could not count the workers or programs

	// guarded by edge.mu
	started string // StartedAt of the run that was last synced, "" when not known to be synced
	synced  string // the member list that run was told
	run     int64  // the store's Run when started was last confirmed
	conns   map[*conn]struct{}
	active  time.Time // when it was last used
	looked  time.Time // when the idle check last looked at it
}

// askManager is how long the question whether a confirmed run is still the same may take, and noAnswerFor how long it is
// not asked again after no answer. Shorter than the 15 s between checks of a keep-running instance, so none is left out.
const askManager, noAnswerFor = 3 * time.Second, 10 * time.Second

// roomAfter is how long an instance must be unused before it is stopped early to make room for another. Shorter could
// hit someone who is just reloading the page.
const roomAfter = time.Minute

// conn is one request or upgraded connection being proxied.
type conn struct {
	token  string
	cancel context.CancelFunc
}

func (e *edge) instance(id string) *instance {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.instances[id]
	if i == nil {
		i = &instance{conns: map[*conn]struct{}{}, active: time.Now()}
		e.instances[id] = i
	}
	return i
}

func (e *edge) touch(i *instance) {
	e.mu.Lock()
	i.active = time.Now()
	e.mu.Unlock()
}

// look makes the idle check leave the instance alone for another idle period, which is no use of it.
func (e *edge) look(i *instance) {
	e.mu.Lock()
	i.looked = time.Now()
	e.mu.Unlock()
}

// idleFor reports whether nothing has used the instance for the idle timeout.
func (e *edge) idleFor(i *instance) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(i.conns) == 0 && time.Since(i.active) >= e.idle
}

// due reports whether the idle check should look at the instance.
func (e *edge) due(i *instance) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(i.conns) == 0 && time.Since(i.active) >= e.idle && time.Since(i.looked) >= e.idle
}

// unusedSince is when the instance was last used.
func (e *edge) unusedSince(i *instance) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return i.active
}

// admit returns nil once the instance runs and has been told the current members.
func (e *edge) admit(ctx context.Context, id string, by wake) error {
	i := e.instance(id)
	err := errUnconfirmed
	if by == byNobody {
		// Without i.mu: whoever has it may be waiting for the manager.
		_, err = e.confirmed(i, id)
	}
	if errors.Is(err, errUnconfirmed) {
		i.mu.Lock()
		defer i.mu.Unlock()
		err = e.admitLocked(ctx, i, id, by)
	}
	if err == nil {
		i.unread.Store(0)
		e.touch(i)
	}
	return err
}

// rights is what the store says about an instance.
type rights struct {
	members, admins []string
	projects        map[string]string
	list            string // all of these, to compare
	run             int64
}

// confirmed returns errUnconfirmed unless the instance is known to run and was told the current rights. Nothing here
// waits for the manager.
func (e *edge) confirmed(i *instance, id string) (now rights, err error) {
	// It may have been deleted while this waited for its turn, and must not come back then.
	if err := e.store.HasInstance(id); err != nil {
		e.forget(id)
		return now, err
	}
	if now.members, now.admins, now.projects, err = e.store.Allowed(id); err != nil {
		return now, err
	}
	names, err := json.Marshal(now.projects)
	if err != nil {
		return now, err
	}
	now.list = strings.Join(now.members, ",") + "|" + strings.Join(now.admins, ",") + "|" + string(names)
	if now.run, err = e.store.Run(id); err != nil {
		return now, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// A restart by the admin page or a command, another process, shows in run, which is odd while it goes on.
	if i.started == "" || i.synced != now.list || now.run != i.run || now.run%2 != 0 {
		return now, errUnconfirmed
	}
	return now, nil
}

func (e *edge) confirm(i *instance, started string, now rights) {
	e.mu.Lock()
	defer e.mu.Unlock()
	i.started, i.synced, i.run = started, now.list, now.run
}

// startedAt is the run that was last confirmed, "" if none is.
func (e *edge) startedAt(i *instance) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return i.started
}

func (e *edge) admitLocked(ctx context.Context, i *instance, id string, by wake) error {
	// Read before asking the manager, so a restart that begins meanwhile is noticed next time.
	now, err := e.confirmed(i, id)
	known := err == nil
	if err != nil && !errors.Is(err, errUnconfirmed) {
		return err
	}
	// Waking asks the manager every time, so a restart behind our back is noticed.
	if known && (by == byNobody || time.Now().Before(i.silent)) {
		return nil
	}
	asking, cancel := ctx, context.CancelFunc(func() {})
	if known {
		asking, cancel = context.WithTimeout(ctx, askManager)
	}
	status, err := e.manager.Status(asking, id)
	cancel()
	if err != nil {
		// Only without any answer: a refusal says that something is wrong with the instance. And only if it is still
		// confirmed: a request may have failed or the rights changed meanwhile.
		if known && ctx.Err() == nil && !errors.As(err, new(*managerapi.Error)) {
			if _, changed := e.confirmed(i, id); changed == nil {
				i.silent = time.Now().Add(noAnswerFor)
				slog.Warn("the manager does not answer, going on with the run known before", "instance", id, "error", err)
				return nil
			}
		}
		return err
	}
	wasRunning := status.State == managerapi.Running
	if !wasRunning {
		e.forget(id)
		if err := e.mayWake(i, id, by); err != nil {
			return err
		}
	}
	var unready error
	if !wasRunning || status.StartedAt != e.startedAt(i) {
		e.forget(id)
		before := status
		if !wasRunning {
			if err := e.mayStart(ctx, id); err != nil {
				return err
			}
		}
		// Also when it runs: someone else may have only just started it, and both wait until it is ready.
		if wasRunning && by != byPortal {
			status, err = e.manager.Ready(ctx, id)
			if err == nil && status.State != managerapi.Running { // stopped meanwhile, maybe on purpose
				return e.admitLocked(ctx, i, id, by)
			}
		} else {
			status, err = e.manager.Ensure(ctx, id)
		}
		var no *managerapi.Error
		if errors.As(err, &no) && no.Code == managerapi.CodeCapacity && by >= byVisit && e.makeRoom(ctx) {
			status, err = e.manager.Ensure(ctx, id)
		}
		if err != nil {
			if !wasRunning || errors.As(err, &no) && no.Code != managerapi.CodeInternal {
				return err
			}
			// The manager's check runs a program in the instance, which fails when those there use up all its processes.
			// Pi Roam may still work, and the sync below tells.
			status, unready = before, err
		}
		// Deleted while it started: the deletion found nothing to remove then.
		var gone store.NoInstance
		if err := e.store.HasInstance(id); errors.As(err, &gone) {
			return errors.Join(err, e.manager.Remove(ctx, id))
		} else if err != nil {
			return err
		}
		started := !wasRunning
		if wasRunning {
			// One that took longer than edge waited for it was not recorded. The same run: it is not just being stopped.
			purpose, err := e.store.StoppedOnPurpose(id)
			if err != nil {
				return err
			}
			started = purpose && e.sameRun(ctx, id, status.StartedAt, now.run) == nil
		}
		if started {
			i.began = time.Now()
			slog.Info("instance started", "instance", id)
			if err := e.store.Audit("edge", "start", id); err != nil {
				return err
			}
		}
	} else if now.list == i.synced {
		e.confirm(i, status.StartedAt, now)
		return nil
	}
	e.forget(id)
	if err := e.sync(ctx, id, now.members, now.admins, now.projects); err != nil {
		return errors.Join(unready, fmt.Errorf("sync: %w", err))
	}
	if unready != nil {
		if err := e.sameRun(ctx, id, status.StartedAt, now.run); err != nil {
			return errors.Join(unready, err)
		}
		slog.Warn("the manager's check of a running instance failed, but it answers, so it goes on", "instance", id, "error", unready)
	}
	e.confirm(i, status.StartedAt, now)
	return nil
}

// mayWake returns nil if a stopped instance may be started. Called once the manager said that it is stopped, so a stop
// that is going on or done shows here. i.mu is held.
func (e *edge) mayWake(i *instance, id string, by wake) error {
	switch by {
	case byNobody:
		return errStopped
	case byPortal:
		return nil
	}
	// The run first: a stop is recorded before its mark goes.
	run, err := e.store.Run(id)
	if err != nil {
		return err
	}
	if by == byReconnect && run%2 != 0 { // being stopped, backed up or restored
		return errStopped
	}
	if purpose, err := e.store.StoppedOnPurpose(id); err != nil {
		return err
	} else if purpose {
		return errOnPurpose
	}
	if by == byReconnect && time.Since(i.began) < reconnectEvery {
		return errStopped
	}
	return nil
}

// sameRun returns an error unless the instance still is in the run that started at startedAt, and no restart was begun
// since the store's Run was read.
func (e *edge) sameRun(ctx context.Context, id, startedAt string, run int64) error {
	ctx, cancel := context.WithTimeout(ctx, askManager)
	defer cancel()
	status, err := e.manager.Status(ctx, id)
	if err != nil {
		return err
	}
	now, err := e.store.Run(id)
	if err != nil {
		return err
	}
	if status.State != managerapi.Running || status.StartedAt != startedAt || now != run || run%2 != 0 {
		return errors.New("it was stopped or restarted meanwhile")
	}
	return nil
}

// workers asks for the state with the workers. The manager's own limit for counting them is 15 s, and meanwhile the
// instance is locked.
func (e *edge) workers(ctx context.Context, id string) (managerapi.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return e.manager.StatusWithWorkers(ctx, id)
}

func (e *edge) sync(ctx context.Context, id string, members, admins []string, projects map[string]string) error {
	body, err := json.Marshal(map[string]string{"note": note.Sync(e.secret.Bridge(id), id, members, admins, projects)})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.backend(id)+bridgePath+"sync", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Host = internalHost
	req.Header.Set("Origin", "https://"+internalHost)
	req.Header.Set("Content-Type", "application/json")
	res, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the bridge answered %s", res.Status)
	}
	var answer struct{ Limited *int }
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&answer); len(projects) > 0 && (err != nil || answer.Limited == nil) {
		slog.Warn("the rights of users are not limited yet: the instance runs since before an update. Stop it once", "instance", id)
	}
	return nil
}

// forget makes the next request wait for i.mu and ask the manager again.
func (e *edge) forget(id string) {
	i := e.instance(id)
	e.mu.Lock()
	defer e.mu.Unlock()
	i.started = ""
}

// claim is forget for an instance nobody has used for so long, and false for another. Both in one step: a request is in
// conns before it looks whether the run is confirmed, so either it is seen here or it waits for i.mu.
func (e *edge) claim(i *instance, unused time.Duration) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(i.conns) != 0 || time.Since(i.active) < unused {
		return false
	}
	i.started = ""
	return true
}

// watch closes connections that are no longer allowed, syncs changed member lists and stops idle instances.
func (e *edge) watch(ctx context.Context, every time.Duration) {
	// Separate loops: a slow manager or bridge must not delay closing connections.
	go tick(ctx, every, e.recheck)
	var wg sync.WaitGroup
	defer wg.Wait()
	if e.sso != nil {
		// Its own loop: a slow provider delays nothing else.
		often := max(min(e.recheckEvery/10, 15*time.Second), 10*time.Millisecond)
		wg.Go(func() { tick(ctx, often, func() { e.checkCompany(ctx) }) })
	}
	// Its own loop: measuring takes long.
	wg.Go(func() { e.watchDisk(ctx) })
	tick(ctx, every, func() { e.maintain(ctx) })
}

func tick(ctx context.Context, every time.Duration, f func()) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}

func (e *edge) connections() map[[2]string][]*conn {
	e.mu.Lock()
	defer e.mu.Unlock()
	all := map[[2]string][]*conn{}
	for id, i := range e.instances {
		for c := range i.conns {
			key := [2]string{c.token, id}
			all[key] = append(all[key], c)
		}
	}
	return all
}

func (e *edge) recheck() {
	for key, conns := range e.connections() {
		ok, err := e.store.InstanceSession(key[0], key[1])
		if err != nil {
			slog.Error("checking open connections", "instance", key[1], "error", err)
		}
		if ok && err == nil {
			continue
		}
		for _, c := range conns {
			c.cancel()
		}
	}
}

func (e *edge) closeAll() {
	for _, conns := range e.connections() {
		for _, c := range conns {
			c.cancel()
		}
	}
}

func (e *edge) maintain(ctx context.Context) {
	all, err := e.store.Instances()
	if err != nil {
		slog.Error("listing instances", "error", err)
		return
	}
	// One started while it was being deleted has nobody left to stop it.
	known := map[string]bool{}
	for _, in := range all {
		known[in.ID] = true
	}
	e.mu.Lock()
	for id := range e.instances {
		if !known[id] {
			all = append(all, store.Instance{ID: id})
		}
	}
	e.mu.Unlock()
	// One question for all that are due, so those known to be stopped are not asked about one by one.
	var states map[string]managerapi.Status
	var listErr error
	asked := slices.ContainsFunc(all, func(in store.Instance) bool { return !in.KeepRunning && e.due(e.instance(in.ID)) })
	if asked {
		listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		states, listErr = e.manager.List(listCtx)
		cancel()
		if listErr != nil {
			slog.Error("listing instance states", "error", listErr)
		}
	}
	for _, in := range all {
		// Every instance gets an entry, so ones left running by an earlier edge are stopped too.
		i := e.instance(in.ID)
		if !i.mu.TryLock() {
			continue
		}
		// One that became due only after the question waits for the next tick.
		idle := asked && !in.KeepRunning && e.due(i)
		if idle && (listErr != nil || states[in.ID].State != managerapi.Running) {
			if listErr == nil {
				e.forget(in.ID)
				i.unread.Store(0)
			}
			e.look(i)
			i.mu.Unlock()
			continue
		}
		go func() {
			defer i.mu.Unlock()
			// A hung manager must not keep the instance locked. A clean stop takes up to 90 s.
			ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if idle {
				e.stopIdle(ctx, i, in.ID)
				return
			}
			// Kept running through crashes, restores and reboots of the host.
			start := in.KeepRunning && time.Now().After(i.kept)
			if start {
				i.kept = time.Now().Add(15 * time.Second)
			}
			if start || e.startedAt(i) != "" && time.Now().After(i.retryAt) {
				by := byNobody
				if start {
					by = byPortal
				}
				if err := e.admitLocked(ctx, i, in.ID, by); err != nil && !errors.Is(err, errStopped) {
					i.retryAt = time.Now().Add(5 * time.Second)
					// Each try would measure the instance again.
					if errors.As(err, new(overLimit)) {
						i.kept = time.Now().Add(5 * time.Minute)
					}
					slog.Error("bringing the instance up to date", "instance", in.ID, "error", err)
				}
			}
		}()
	}
}

// stopIdle is called with i.mu held.
func (e *edge) stopIdle(ctx context.Context, i *instance, id string) {
	// Whatever comes of it, look again only after another idle period.
	defer e.look(i)
	status, err := e.workers(ctx, id)
	if err != nil {
		slog.Error("reading instance state", "instance", id, "error", err)
		return
	}
	if status.State != managerapi.Running {
		e.forget(id)
		return
	}
	unused := time.Since(e.unusedSince(i))
	switch {
	case !e.idleFor(i): // used while the manager was asked
		i.unread.Store(0)
		return
	case status.Workers > 0, status.Workers == 0 && status.Programs > 0 && unused < programsFor:
		i.unread.Store(0)
		slog.Info("instance kept running: busy", "instance", id, "workers", status.Workers, "programs", status.Programs, "unused", unused.Round(time.Second))
		return
	case status.Workers < 0, status.Programs < 0:
		// Unknown counts as busy, but not for ever: that would hold a place among the running ones.
		if i.unread.Add(1) < unreadChecks {
			return
		}
		slog.Warn("stopping an instance nobody is connected to, as its workers or programs can't be read", "instance", id)
	case status.Programs > 0:
		slog.Info("stopping an instance although programs run in it, as nobody used it for long", "instance", id, "programs", status.Programs, "unused", unused.Round(time.Second))
	}
	if e.claim(i, e.idle) {
		e.stopAndRecord(ctx, i, id, "idle")
	}
}

// stopAndRecord is called with i.mu held.
func (e *edge) stopAndRecord(ctx context.Context, i *instance, id, why string) bool {
	e.forget(id)
	i.unread.Store(0)
	if _, err := e.manager.Stop(ctx, id); err != nil {
		slog.Error("stopping instance", "instance", id, "error", err)
		return false
	}
	slog.Info("instance stopped: "+why, "instance", id)
	if err := e.store.Audit("edge", "stop "+why, id); err != nil {
		slog.Error("audit", "error", err)
	}
	return true
}

// unusedLocked is called with e.mu held.
func (e *edge) unusedLocked(i *instance) bool {
	return len(i.conns) == 0 && time.Since(i.active) >= min(e.idle, roomAfter)
}

// makeRoom stops the instance that was unused for longest, before its idle timeout: someone is waiting for its place.
// Nobody is connected to it and nothing runs in it.
func (e *edge) makeRoom(ctx context.Context) bool {
	all, err := e.store.Instances()
	if err != nil {
		slog.Error("listing instances", "error", err)
		return false
	}
	states, err := e.manager.List(ctx)
	if err != nil {
		slog.Error("listing instance states", "error", err)
		return false
	}
	type candidate struct {
		id     string
		i      *instance
		active time.Time
	}
	var unused []candidate
	for _, in := range all {
		if in.KeepRunning || states[in.ID].State != managerapi.Running {
			continue
		}
		i := e.instance(in.ID)
		e.mu.Lock()
		if e.unusedLocked(i) {
			unused = append(unused, candidate{in.ID, i, i.active})
		}
		e.mu.Unlock()
	}
	slices.SortFunc(unused, func(a, b candidate) int { return a.active.Compare(b.active) })
	for _, c := range unused {
		// Never waiting for another instance's lock while holding one. Whoever has it is using that instance.
		if !c.i.mu.TryLock() {
			continue
		}
		status, err := e.workers(ctx, c.id)
		stopped := err == nil && status.State == managerapi.Running && status.Workers == 0 && status.Programs == 0 && e.claim(c.i, min(e.idle, roomAfter)) &&
			e.stopAndRecord(ctx, c.i, c.id, "to make room")
		c.i.mu.Unlock()
		if stopped {
			return true
		}
	}
	return false
}

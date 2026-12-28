package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/note"
)

var errStopped = errors.New("the instance is stopped")

type instance struct {
	// mu serialises start, sync and stop, and guards the next three.
	mu      sync.Mutex
	started string // StartedAt of the run that was last synced, "" when not known to be synced
	synced  string // the member list that run was told
	retryAt time.Time

	// guarded by edge.mu
	conns  map[*conn]struct{}
	active time.Time
}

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

func (e *edge) open(i *instance) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(i.conns)
}

// idleFor reports whether nothing has used the instance for the idle timeout.
func (e *edge) idleFor(i *instance) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(i.conns) == 0 && time.Since(i.active) >= e.idle
}

// admit returns nil once the instance runs and has been told the current members. Only wake may start it.
func (e *edge) admit(ctx context.Context, id string, wake bool) error {
	i := e.instance(id)
	i.mu.Lock()
	defer i.mu.Unlock()
	err := e.admitLocked(ctx, i, id, wake)
	if err == nil {
		e.touch(i)
	}
	return err
}

func (e *edge) admitLocked(ctx context.Context, i *instance, id string, wake bool) error {
	members, err := e.store.AllowedIDs(id)
	if err != nil {
		return err
	}
	list := strings.Join(members, ",")
	// A page visit asks the manager every time, so a restart behind our back is noticed.
	if !wake && i.started != "" && i.synced == list {
		return nil
	}
	status, err := e.manager.Status(ctx, id)
	if err != nil {
		return err
	}
	if status.State != managerapi.Running {
		i.started = ""
		if !wake {
			return errStopped
		}
		if status, err = e.manager.Ensure(ctx, id); err != nil {
			return err
		}
		slog.Info("instance started", "instance", id)
		if err := e.store.Audit("edge", "start", id); err != nil {
			return err
		}
	}
	if status.StartedAt != "" && status.StartedAt == i.started && list == i.synced {
		return nil
	}
	i.started = ""
	if err := e.sync(ctx, id, members); err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	i.started, i.synced = status.StartedAt, list
	return nil
}

func (e *edge) sync(ctx context.Context, id string, members []string) error {
	body, err := json.Marshal(map[string]string{"note": note.Sync(e.secret.Bridge(id), id, members)})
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
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the bridge answered %s", res.Status)
	}
	return nil
}

// forget makes the next request ask the manager again.
func (e *edge) forget(id string) {
	i := e.instance(id)
	// A start or stop in progress sets the state itself.
	if i.mu.TryLock() {
		i.started = ""
		i.mu.Unlock()
	}
}

// watch closes connections that are no longer allowed, syncs changed member lists and stops idle instances.
func (e *edge) watch(ctx context.Context, every time.Duration) {
	go e.startKept(ctx)
	// Separate loops: a slow manager or bridge must not delay closing connections.
	go tick(ctx, every, e.recheck)
	tick(ctx, every, func() { e.maintain(ctx) })
}

// startKept starts the keep-running instances once, as a reboot of the host leaves them stopped.
func (e *edge) startKept(ctx context.Context) {
	all, err := e.store.Instances()
	if err != nil {
		slog.Error("listing instances", "error", err)
		return
	}
	for _, in := range all {
		if !in.KeepRunning {
			continue
		}
		go func() {
			for range 20 { // the manager may still be starting
				err := e.admit(ctx, in.ID, true)
				if err == nil || ctx.Err() != nil {
					return
				}
				slog.Error("starting keep-running instance", "instance", in.ID, "error", err)
				select {
				case <-ctx.Done():
				case <-time.After(15 * time.Second):
				}
			}
		}()
	}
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
	for _, in := range all {
		// Every instance gets an entry, so ones left running by an earlier edge are stopped too.
		i := e.instance(in.ID)
		if !i.mu.TryLock() {
			continue
		}
		go func() {
			defer i.mu.Unlock()
			// A hung manager must not keep the instance locked. A clean stop takes up to 90 s.
			ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if !in.KeepRunning && e.idleFor(i) {
				e.stopIdle(ctx, i, in.ID)
			} else if i.started != "" && time.Now().After(i.retryAt) {
				if err := e.admitLocked(ctx, i, in.ID, false); err != nil && !errors.Is(err, errStopped) {
					i.retryAt = time.Now().Add(5 * time.Second)
					slog.Error("syncing members", "instance", in.ID, "error", err)
				}
			}
		}()
	}
}

// stopIdle is called with i.mu held, so nobody is being let in meanwhile.
func (e *edge) stopIdle(ctx context.Context, i *instance, id string) {
	// Whatever comes of it, look again only after another idle period.
	defer e.touch(i)
	status, err := e.manager.Status(ctx, id)
	if err != nil {
		slog.Error("reading instance state", "instance", id, "error", err)
		return
	}
	if status.State != managerapi.Running {
		i.started = ""
		return
	}
	// -1 means unknown, which counts as busy. A request may have arrived and be waiting for i.mu.
	if status.Workers != 0 || e.open(i) != 0 {
		return
	}
	i.started = ""
	if _, err := e.manager.Stop(ctx, id); err != nil {
		slog.Error("stopping idle instance", "instance", id, "error", err)
		return
	}
	slog.Info("instance stopped: idle", "instance", id)
	if err := e.store.Audit("edge", "stop idle", id); err != nil {
		slog.Error("audit", "error", err)
	}
}

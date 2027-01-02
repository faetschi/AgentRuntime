package edge

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/actions"
	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// Long actions of the admin page run here, so they go on when the browser is closed. The store says how they went.
type jobs struct {
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu    sync.Mutex
	busy  map[string]int // instance -> jobs waiting or running
	locks map[string]*sync.Mutex
}

// restartPause is the longest time between two tries of a restart.
const restartPause = 5 * time.Minute

var errBusy = errors.New("something else is still running on this instance. Try again when it is done")

// startJob runs action on an instance in the background, one at a time per instance: it is refused while another runs.
// prepare, if given, is the part that happens at once.
func (e *edge) startJob(instance, action, actor string, prepare func() error) error {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	if e.jobs.busy[instance] > 0 {
		return errBusy
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return err
		}
	}
	job, err := e.store.AddJob(instance, action, actor)
	if err != nil {
		return err
	}
	e.launch(job, false)
	return nil
}

// endAccess runs the restarts that end records in the same transaction as the end of someone's access. They wait their
// turn. If edge stops here, the next one runs them.
func (e *edge) endAccess(end func() ([]store.Job, error)) (restarts int, err error) {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	all, err := end()
	for _, job := range all {
		e.launch(job, false)
	}
	return len(all), err
}

// launch is called with jobs.mu held. A job to be tried again lets others have their turn in between.
func (e *edge) launch(job store.Job, resumed bool) {
	lock := e.jobs.locks[job.Instance]
	if lock == nil {
		lock = &sync.Mutex{}
		e.jobs.locks[job.Instance] = lock
	}
	e.jobs.busy[job.Instance]++
	turn := func() (again bool) {
		lock.Lock()
		defer lock.Unlock()
		defer func() {
			e.jobs.mu.Lock()
			e.jobs.busy[job.Instance]--
			e.jobs.mu.Unlock()
		}()
		if resumed {
			e.awaitManager(e.jobs.ctx)
		}
		return e.runJob(e.jobs.ctx, &job)
	}
	e.jobs.wg.Go(func() {
		for pause := e.retry; turn(); pause = min(2*pause, restartPause) {
			select {
			case <-e.jobs.ctx.Done():
				return
			case <-time.After(pause):
			}
			resumed = false
			e.jobs.mu.Lock()
			e.jobs.busy[job.Instance]++
			e.jobs.mu.Unlock()
		}
	})
}

// awaitManager waits for the manager, which may be starting along with edge or be down for longer: a restart or
// deletion an earlier edge did not finish is still needed then.
func (e *edge) awaitManager(ctx context.Context) {
	for {
		_, err := e.manager.Limits(ctx)
		var answered *managerapi.Error
		if err == nil || errors.As(err, &answered) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(e.retry):
		}
	}
}

// runJob reports whether the job is to be tried again: a restart that did not end what someone left running.
func (e *edge) runJob(ctx context.Context, job *store.Job) (again bool) {
	// Cut short by edge stopping, it stays unfinished and the next edge sees to it.
	if ctx.Err() != nil {
		return false
	}
	if ok, err := e.store.StartJob(job.ID); err != nil {
		slog.Error("recording a job", "instance", job.Instance, "action", job.Action, "error", err)
	} else if !ok {
		return false
	}
	set := func(state, message string) {
		if err := e.store.SetJob(job.ID, state, message); err != nil {
			slog.Error("recording a job", "instance", job.Instance, "action", job.Action, "error", err)
		}
	}
	db := e.store.As(job.Actor)
	var message, failed string
	var err error
	switch job.Action {
	case "restart":
		var did int
		did, err = actions.Restart(ctx, db, e.manager, job)
		message = [...]string{"It was not running.", "Restarted.", "Stopped. Nobody may use it, so it stays stopped, unless it is set to keep running."}[did]
		failed = "Access has ended, but the restart failed, so programs left there may still run. It is tried again until it works. Use Stop to end them now. "
		again = err != nil && did != actions.LeftStopped
		if did == actions.LeftStopped {
			failed = "Access has ended and the instance was stopped, but starting it again failed. "
		}
	case "stop":
		message, err = "Stopped.", actions.Stop(ctx, db, e.manager, job.Instance)
	case "backup":
		var file string
		file, err = actions.Backup(ctx, db, e.manager, job.Instance)
		message = "Saved as " + file
	case "delete":
		message = "Deleted. Its data is still on the server."
		err = e.manager.Remove(ctx, job.Instance)
		failed = "Its container is still there. Delete it again to finish. "
		if err == nil {
			// A key that stays assigned would apply to a new instance with this ID. It must not stop the deletion.
			if _, keyErr := e.keyStore.Assign(ctx, job.Instance, aikeys.Default); keyErr != nil {
				slog.Warn("releasing the AI key of a deleted instance", "instance", job.Instance, "error", keyErr)
				message += " Its AI key assignment could not be released: assign default to it on the AI keys page."
			} else {
				err, failed = db.Record("key assign "+aikeys.Default, job.Instance), ""
			}
		}
	}
	if err == nil {
		set(store.JobDone, message)
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	slog.Error("admin action failed", "instance", job.Instance, "action", job.Action, "actor", job.Actor, "error", err)
	state, before := store.JobFailed, job.State
	if again {
		state = store.JobRetrying
	}
	job.State = state
	set(state, failed+"Cause: "+err.Error())
	if before == store.JobRetrying && again { // the audit log has it from the first time
		return again
	}
	if err := db.Record("instance "+job.Action+" failed", job.Instance); err != nil {
		slog.Error("audit", "error", err)
	}
	return again
}

// resumeJobs deals with what an earlier edge did not finish. Restarting and removing are safe to do again, and
// still needed. A stop or backup goes on in the manager, so only the outcome is unknown.
func (e *edge) resumeJobs() error {
	unfinished, err := e.store.UnfinishedJobs()
	if err != nil {
		return err
	}
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	for _, job := range unfinished {
		if job.Action == "restart" || job.Action == "delete" {
			e.launch(job, true)
			continue
		}
		if err := e.store.SetJob(job.ID, store.JobFailed, "AgentRuntime restarted while this ran. It may still have finished. Check, and try again if not."); err != nil {
			return err
		}
		if err := e.store.As(job.Actor).Record("instance "+job.Action+" interrupted", job.Instance); err != nil {
			return err
		}
	}
	return nil
}

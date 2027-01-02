// Package actions is what the admin commands and the admin page both do when it takes more than one step.
// The store logs who did it: see store.As.
package actions

import (
	"context"
	"errors"

	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// Manager is the part of managerapi.Client these need.
type Manager interface {
	Ensure(ctx context.Context, id string) (managerapi.Status, error)
	Status(ctx context.Context, id string) (managerapi.Status, error)
	Stop(ctx context.Context, id string) (managerapi.Status, error)
	Backup(ctx context.Context, id string) (managerapi.BackupFile, error)
	Remove(ctx context.Context, id string) error
}

// What Restart did.
const (
	NotRunning = iota
	Restarted
	LeftStopped // nobody may use it, or with an error: starting it again failed
)

// settle ends what Changing began once the manager has answered. Without an answer (cancelled, or the connection broke)
// the manager may still be at it, so the mark stays, as when this process is killed: edge then asks before each request.
func settle(done func(), err *error) {
	if *err == nil || errors.As(*err, new(*managerapi.Error)) {
		done()
	}
}

// Restart ends every program in a running instance: someone who just lost access may have left some. Tried again for the
// same job, it leaves a later run alone.
func Restart(ctx context.Context, db *store.Store, m Manager, job *store.Job) (did int, err error) {
	id := job.Instance
	status, err := m.Status(ctx, id)
	if err != nil {
		return NotRunning, err
	}
	if status.State != managerapi.Running {
		return NotRunning, db.Ended(job)
	}
	if job.Run == "" {
		if err := db.SetJobRun(job.ID, status.StartedAt); err != nil {
			return NotRunning, err
		}
		job.Run = status.StartedAt
	} else if job.Run != status.StartedAt {
		return Restarted, db.Ended(job)
	}
	done, err := db.ChangingFor(job)
	if err != nil {
		return NotRunning, err
	}
	defer settle(done, &err)
	if _, err := m.Stop(ctx, id); err != nil {
		return NotRunning, err
	}
	if err := db.Record("instance restart", id); err != nil {
		return LeftStopped, err
	}
	if members, _, _, err := db.Allowed(id); err != nil || len(members) == 0 {
		return LeftStopped, err
	}
	if _, err := m.Ensure(ctx, id); err != nil {
		return LeftStopped, err
	}
	return Restarted, nil
}

// Stop stops an instance.
func Stop(ctx context.Context, db *store.Store, m Manager, id string) (err error) {
	done, err := db.Changing(id)
	if err != nil {
		return err
	}
	defer settle(done, &err)
	if _, err := m.Stop(ctx, id); err != nil {
		return err
	}
	return db.Record("instance stop", id)
}

// Backup saves an instance and returns the file's name.
func Backup(ctx context.Context, db *store.Store, m Manager, id string) (file string, err error) {
	done, err := db.Changing(id)
	if err != nil {
		return "", err
	}
	defer settle(done, &err)
	backup, err := m.Backup(ctx, id)
	if err != nil {
		return "", err
	}
	return backup.File, db.Record("instance backup", id)
}

// Restore replaces an instance's data with a backup. It stays stopped.
func Restore(ctx context.Context, db *store.Store, m *managerapi.Client, id, file string) (err error) {
	done, err := db.Changing(id)
	if err != nil {
		return err
	}
	defer settle(done, &err)
	if err := m.Restore(ctx, id, file); err != nil {
		return err
	}
	return db.Record("instance restore "+file, id)
}

// Forget is the first half of deleting, the database: someone opening the instance meanwhile would start it again.
// The manager's Remove is the second. One already forgotten is fine, as that half may have failed.
func Forget(db *store.Store, id string) error {
	err := db.HasInstance(id)
	if err == nil {
		return db.DeleteInstance(id)
	}
	if deleted, _ := db.WasDeleted(id); deleted {
		return nil
	}
	return err
}

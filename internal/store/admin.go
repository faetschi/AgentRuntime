package store

import (
	"database/sql"
	"time"
)

// Membership is one person in one instance.
type Membership struct {
	Instance, User string // instance ID and user name
	Admin          bool
	Disabled       bool
}

// Memberships lists every instance's members, by instance and name.
func (s *Store) Memberships() ([]Membership, error) {
	return query(s.db, func(r *sql.Rows, m *Membership) error {
		return r.Scan(&m.Instance, &m.User, &m.Admin, &m.Disabled)
	}, `SELECT m.instance, u.name, m.admin, u.disabled FROM members m JOIN users u ON u.id = m.user ORDER BY m.instance, u.name`)
}

// Entry is one line of the audit log. ActorGone and UserGone say that the user of that name was deleted since, so
// whoever has the name now is someone else.
type Entry struct {
	At, Actor, Action, Target string
	ActorGone, UserGone       bool
}

// RestoredSince reports whether an instance's data was replaced with a backup since a time in RFC 3339, in UTC.
func (s *Store) RestoredSince(id, at string) (bool, error) {
	return exists(s.db, `SELECT 1 FROM audit WHERE target = ? AND action LIKE 'instance restore %' AND at >= ?`, id, at)
}

// StoppedOnPurpose reports whether the last stop of an instance was meant to last, so that only someone who opens it
// starts it again: by an admin, for a restore, or over its disk limit. After any other it may come back by itself, and
// one that is set to keep running after each.
func (s *Store) StoppedOnPurpose(id string) (bool, error) {
	return exists(s.db, `SELECT 1 FROM (SELECT action FROM audit WHERE target = ?1
		AND (action IN ('start', 'instance stop') OR action LIKE 'stop %' OR action LIKE 'instance restore %')
		ORDER BY rowid DESC LIMIT 1) WHERE action NOT IN ('start', 'stop idle', 'stop to make room')
		AND NOT EXISTS (SELECT 1 FROM instances WHERE id = ?1 AND keep_running)`, id)
}

// AuditEntries lists the log newest first. A person or instance, if given, keeps only the lines about them.
func (s *Store) AuditEntries(person, instance string, offset, limit int) ([]Entry, error) {
	// Targets are a user name, an instance ID, "instance user" or "", which the action tells apart.
	return query(s.db, func(r *sql.Rows, e *Entry) error {
		return r.Scan(&e.At, &e.Actor, &e.Action, &e.Target, &e.ActorGone, &e.UserGone)
	}, `SELECT at, actor, action, target,
		EXISTS (SELECT 1 FROM audit d WHERE d.target = a.actor AND d.action = 'user delete' AND d.rowid >= a.rowid),
		EXISTS (SELECT 1 FROM audit d WHERE d.action = 'user delete' AND d.rowid >= a.rowid AND d.target =
			CASE WHEN a.action LIKE 'member %' THEN substr(a.target, instr(a.target, ' ') + 1) ELSE a.target END)
		FROM audit a WHERE
		(?1 = '' OR actor = ?1
			OR (action LIKE 'user %' OR action = 'sessions ended by provider') AND target = ?1
			OR action LIKE 'member %' AND substr(target, instr(target, ' ') + 1) = ?1)
		AND (?2 = '' OR action NOT LIKE 'user %' AND action != 'sessions ended by provider'
			AND (target = ?2 OR substr(target, 1, length(?2) + 1) = ?2 || ' '))
		ORDER BY rowid DESC LIMIT ?3 OFFSET ?4`, person, instance, limit, offset)
}

// Job states. A job that is neither done nor failed was waiting or running when last heard of, or is a restart that
// failed and is tried again.
const (
	JobWaiting  = "waiting"
	JobRunning  = "running"
	JobRetrying = "retrying"
	JobDone     = "done"
	JobFailed   = "failed"
)

// Job is a long action on an instance that the admin page started.
type Job struct {
	ID                                          int64
	Instance, Action, Actor, State, Message, At string
	Run                                         string // when the run that a restart is to end began; "" if not known yet
	mark                                        int64  // what ChangingFor left, 0 if something else may be changing the instance
}

const jobColumns = `SELECT id, instance, action, actor, state, message, at, run FROM jobs`

func scanJob(r *sql.Rows, j *Job) error {
	return r.Scan(&j.ID, &j.Instance, &j.Action, &j.Actor, &j.State, &j.Message, &j.At, &j.Run)
}

// AddJob records a waiting job.
func (s *Store) AddJob(instance, action, actor string) (Job, error) {
	return s.addJob(s.db, instance, action, actor)
}

func (s *Store) addJob(x execer, instance, action, actor string) (Job, error) {
	j := Job{Instance: instance, Action: action, Actor: actor, State: JobWaiting, At: s.Now().UTC().Format(time.RFC3339)}
	res, err := x.Exec(`INSERT INTO jobs (instance, action, actor, state, message, at) VALUES (?, ?, ?, ?, '', ?)`,
		j.Instance, j.Action, j.Actor, j.State, j.At)
	if err == nil {
		j.ID, err = res.LastInsertId()
	}
	return j, err
}

// SetJob changes a job's state and what it says.
func (s *Store) SetJob(id int64, state, message string) error {
	_, err := s.db.Exec(`UPDATE jobs SET state = ?, message = ?, at = ? WHERE id = ?`, state, message, s.Now().UTC().Format(time.RFC3339), id)
	return err
}

// StartJob marks a job as running, or reports that it is over: see DeleteInstance. One being tried again stays so.
func (s *Store) StartJob(id int64) (ok bool, err error) {
	res, err := s.db.Exec(`UPDATE jobs SET state = iif(state = ?1, ?1, ?2), at = ?3 WHERE id = ?4 AND state NOT IN (?5, ?6)`,
		JobRetrying, JobRunning, s.Now().UTC().Format(time.RFC3339), id, JobDone, JobFailed)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetJobRun records which run a restart is about to end.
func (s *Store) SetJobRun(id int64, run string) error {
	_, err := s.db.Exec(`UPDATE jobs SET run = ? WHERE id = ?`, run, id)
	return err
}

// Jobs are the latest jobs of an instance, newest first.
func (s *Store) Jobs(instance string) ([]Job, error) {
	return query(s.db, scanJob, jobColumns+` WHERE instance = ? ORDER BY id DESC LIMIT 5`, instance)
}

// FailedJobs are the actions that failed after since and did not work since then, newest first, also those of deleted
// instances. A backup and any other action are apart: a stop that worked says nothing about the backup.
func (s *Store) FailedJobs(since time.Time) ([]Job, error) {
	return query(s.db, scanJob, jobColumns+` WHERE state IN (?1, ?4) AND id IN (SELECT max(id) FROM jobs
		WHERE state IN (?1, ?2, ?4) AND at > ?3 GROUP BY instance, action = 'backup') ORDER BY id DESC`, JobFailed, JobDone, since.UTC().Format(time.RFC3339), JobRetrying)
}

// UnfinishedJobs are those an earlier edge did not see to the end, oldest first.
func (s *Store) UnfinishedJobs() ([]Job, error) {
	return query(s.db, scanJob, jobColumns+` WHERE state IN (?, ?, ?) ORDER BY id`, JobWaiting, JobRunning, JobRetrying)
}

// Package store is the SQLite database of users, instances, members, sessions, tickets and the audit log.
// The edge service and the admin commands open the same file from separate processes.
package store

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"

	"github.com/faetschi/agentruntime/internal/keys"
)

const (
	SessionLifetime = 12 * time.Hour
	TicketLifetime  = 60 * time.Second
	passwordCost    = 12
)

const schema = `
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, display TEXT NOT NULL,
	hash BLOB NOT NULL, disabled INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS instances (
	id TEXT PRIMARY KEY, name TEXT NOT NULL, keep_running INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS members (
	instance TEXT NOT NULL REFERENCES instances ON DELETE CASCADE,
	user TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
	admin INTEGER NOT NULL, PRIMARY KEY (instance, user));
-- Portal sessions have instance '' and no parent; instance sessions end with their portal session.
CREATE TABLE IF NOT EXISTS sessions (
	hash TEXT PRIMARY KEY, user TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
	instance TEXT NOT NULL, parent TEXT REFERENCES sessions ON DELETE CASCADE, expires INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS sessions_parent ON sessions (parent);
CREATE TABLE IF NOT EXISTS tickets (
	hash TEXT PRIMARY KEY, session TEXT NOT NULL REFERENCES sessions ON DELETE CASCADE,
	instance TEXT NOT NULL, expires INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS audit (
	at TEXT NOT NULL, actor TEXT NOT NULL, action TEXT NOT NULL, target TEXT NOT NULL);
CREATE TRIGGER IF NOT EXISTS audit_no_update BEFORE UPDATE ON audit BEGIN SELECT RAISE(ABORT, 'audit log is append only'); END;
CREATE TRIGGER IF NOT EXISTS audit_no_delete BEFORE DELETE ON audit BEGIN SELECT RAISE(ABORT, 'audit log is append only'); END;
`

var userName = regexp.MustCompile(`^[a-z0-9][a-z0-9._@+-]{0,63}$`)

// Compared against when a name is unknown, so that takes as long as a wrong password.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("no such user"), passwordCost)

type Store struct {
	db    *sql.DB
	Now   func() time.Time // replaced in tests
	actor string           // who changes are logged as; "" is the command line
}

// Who the admin commands are in the audit log. No user can have a name with a space.
const commandLine = "command line"

// As is the same database, logging changes as actor.
func (s *Store) As(actor string) *Store {
	c := *s
	c.actor = actor
	return &c
}

type User struct {
	ID, Name, Display string
	Disabled          bool
	Company           bool   // logs in through the identity provider; set by Users, PortalSession and CompanyLogin
	Admin             bool   // platform admin; set by Users and PortalSession
	Issuer            string // the provider of a company user; set by Users
}

type Instance struct {
	ID, Name     string
	KeepRunning  bool
	LimitedUsers bool // users who are not its admins work in a project of their own, see Allowed
}

type Member struct {
	User
	Admin bool
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	// edge looks at every running instance twice a second, all at once. Opening a connection costs more than that look.
	db.SetMaxIdleConns(32)
	_, err = db.Exec(schema)
	if err == nil {
		err = migrate(db)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, Now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func (s *Store) audit(x execer, actor, action, target string) error {
	_, err := x.Exec(`INSERT INTO audit VALUES (?, ?, ?, ?)`, s.Now().UTC().Format(time.RFC3339), actor, action, target)
	return err
}

// Audit appends one line to the audit log.
func (s *Store) Audit(actor, action, target string) error {
	return s.audit(s.db, actor, action, target)
}

// Record appends an admin action to the audit log.
func (s *Store) Record(action, target string) error {
	return s.Audit(cmp.Or(s.actor, commandLine), action, target)
}

// change runs an admin change and its audit line in one transaction.
func (s *Store) change(action, target string, f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	if err := s.audit(tx, cmp.Or(s.actor, commandLine), action, target); err != nil {
		return err
	}
	return tx.Commit()
}

// one fails with missing when the statement changed nothing.
func one(res sql.Result, err error, missing string) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(errors.New(missing), err)
	}
	return nil
}

const (
	MinPassword = 12 // characters
	MaxPassword = 72 // bytes, all that bcrypt looks at
)

func hashPassword(password string) ([]byte, error) {
	if utf8.RuneCountInString(password) < MinPassword {
		return nil, fmt.Errorf("the password needs at least %d characters", MinPassword)
	}
	if len(password) > MaxPassword {
		return nil, fmt.Errorf("the password may have at most %d bytes", MaxPassword)
	}
	return bcrypt.GenerateFromPassword([]byte(password), passwordCost)
}

func userID(tx *sql.Tx, name string) (id string, err error) {
	err = tx.QueryRow(`SELECT id FROM users WHERE name = ?`, strings.ToLower(name)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("no user %q", name)
	}
	return id, err
}

// CheckUserName says what is wrong with a user name.
func CheckUserName(name string) error {
	name = strings.ToLower(name)
	switch {
	case userName.MatchString(name):
		return nil
	case name == "":
		return errors.New("a user name is missing")
	case strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789._@+-") != "":
		return errors.New("a user name has only letters without accents, digits and . _ @ + -")
	case len(name) > 64:
		return fmt.Errorf("a user name has at most 64 characters, not %d", len(name))
	}
	return errors.New("a user name starts with a letter or digit")
}

// CheckName is the name people see of an instance or a person, tidied, or what is wrong with it. Empty is fine here.
func CheckName(name string) (string, error) {
	name = tidy(name)
	if n := utf8.RuneCountInString(name); n > maxName {
		return "", fmt.Errorf("a name has at most %d characters, not %d", maxName, n)
	}
	return name, nil
}

func (s *Store) AddUser(name, display, password string) error {
	name = strings.ToLower(name)
	if err := CheckUserName(name); err != nil {
		return err
	}
	display, err := CheckName(display)
	if err != nil {
		return err
	}
	display = cmp.Or(display, name)
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.change("user add", name, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT OR IGNORE INTO users (id, name, display, hash) VALUES (?, ?, ?, ?)`, "u_"+rand.Text(), name, display, hash)
		return one(res, err, fmt.Sprintf("user %q already exists", name))
	})
}

// SetPassword changes the password and ends the user's sessions.
func (s *Store) SetPassword(name, password string) error {
	name = strings.ToLower(name) // the audit log has names as they are stored
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.change("user passwd", name, func(tx *sql.Tx) error {
		id, err := userID(tx, name)
		if err != nil {
			return err
		}
		if company, err := exists(tx, `SELECT 1 FROM identities WHERE user = ?`, id); err != nil {
			return err
		} else if company {
			return fmt.Errorf("%q logs in with the company account and has no password here", name)
		}
		if _, err := tx.Exec(`UPDATE users SET hash = ? WHERE id = ?`, hash, id); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM sessions WHERE user = ?`, id)
		return err
	})
}

// SetDisabled disables or enables a user.
func (s *Store) SetDisabled(name string, disabled bool) error {
	if disabled {
		_, err := s.Disable(name, false)
		return err
	}
	name = strings.ToLower(name) // the audit log has names as they are stored
	return s.change("user enable", name, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE users SET disabled = 0 WHERE name = ?`, name)
		return one(res, err, fmt.Sprintf("no user %q", name))
	})
}

// Disable disables a user and ends their sessions. With restart, it records restarts as DeleteUser does.
func (s *Store) Disable(name string, restart bool) (jobs []Job, err error) {
	name = strings.ToLower(name)
	err = s.change("user disable", name, func(tx *sql.Tx) error {
		id, err := userID(tx, name)
		if err != nil {
			return err
		}
		if restart {
			if jobs, err = s.addRestarts(tx, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE users SET disabled = 1 WHERE id = ?`, id); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM sessions WHERE user = ?`, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

// RenameUser changes the name people see. The user name stays.
func (s *Store) RenameUser(name, display string) error {
	name = strings.ToLower(name) // the audit log has names as they are stored
	display, err := CheckName(display)
	if err != nil {
		return err
	}
	if display == "" {
		return errors.New("give the person a display name")
	}
	return s.change("user rename", name, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE users SET display = ? WHERE name = ?`, display, name)
		return one(res, err, fmt.Sprintf("no user %q", name))
	})
}

// DeleteUser removes the account and, by cascade, its password, company identity, sessions, tickets, refresh tokens
// and memberships. Instances and files stay. With restart, a waiting restart of each of their instances is recorded in
// the same transaction, for the caller to run: once the memberships are gone, nothing else says which those were.
func (s *Store) DeleteUser(name string, restart bool) (jobs []Job, err error) {
	name = strings.ToLower(name)
	err = s.change("user delete", name, func(tx *sql.Tx) error {
		id, err := userID(tx, name)
		if err != nil {
			return err
		}
		if admin, err := exists(tx, `SELECT 1 FROM users WHERE id = ? AND admin != 0`, id); err != nil {
			return err
		} else if admin {
			return fmt.Errorf("%q is a platform admin. First take the role away: docker exec -it agentruntime-edge agentruntime user admin %[1]s off", name)
		}
		if restart {
			if jobs, err = s.addRestarts(tx, id); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`DELETE FROM users WHERE id = ?`, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

// addRestarts records a waiting restart of each instance of a user.
func (s *Store) addRestarts(tx *sql.Tx, user string) (jobs []Job, err error) {
	rows, err := tx.Query(`SELECT instance FROM members WHERE user = ? ORDER BY instance`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var theirs []string
	for rows.Next() {
		var instance string
		if err := rows.Scan(&instance); err != nil {
			return nil, err
		}
		theirs = append(theirs, instance)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, instance := range theirs {
		job, err := s.addJob(tx, instance, "restart", cmp.Or(s.actor, commandLine))
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func query[T any](db *sql.DB, scan func(*sql.Rows, *T) error, q string, args ...any) ([]T, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) Users() ([]User, error) {
	return query(s.db, func(r *sql.Rows, u *User) error {
		return r.Scan(&u.ID, &u.Name, &u.Display, &u.Disabled, &u.Issuer, &u.Company, &u.Admin)
	}, `SELECT id, name, display, disabled, coalesce(issuer, ''), issuer IS NOT NULL, admin
		FROM users LEFT JOIN identities ON user = id ORDER BY name`)
}

// SetPlatformAdmin makes a user a platform admin, or no longer one. Only the command line does this.
func (s *Store) SetPlatformAdmin(name string, on bool) error {
	name = strings.ToLower(name) // the audit log has names as they are stored
	action := "user admin off"
	if on {
		action = "user admin on"
	}
	return s.change(action, name, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE users SET admin = ? WHERE name = ?`, on, name)
		return one(res, err, fmt.Sprintf("no user %q", name))
	})
}

// Login checks a password. ok is false for an unknown or disabled user and for a wrong password alike.
func (s *Store) Login(name, password string) (u User, ok bool, err error) {
	var hash []byte
	err = s.db.QueryRow(`SELECT id, name, display, disabled, id IN (SELECT user FROM identities), hash
		FROM users WHERE name = ?`, strings.ToLower(name)).Scan(&u.ID, &u.Name, &u.Display, &u.Disabled, &u.Company, &hash)
	found := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if !found || u.Company {
		hash = dummyHash
	}
	if err != nil {
		return User{}, false, err
	}
	ok = bcrypt.CompareHashAndPassword(hash, []byte(password)) == nil && found && !u.Company && !u.Disabled
	return u, ok, nil
}

// ErrUsedID is why CreateInstance refuses the ID of a deleted instance.
var ErrUsedID = errors.New("its data and backups may still exist and would be open to the new members")

// RenameInstance changes the name people see. The ID stays.
func (s *Store) RenameInstance(id, name string) error {
	name, err := CheckName(name)
	if err != nil {
		return err
	}
	if name == "" {
		return errors.New("give the instance a name")
	}
	return s.change("instance rename", id, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE instances SET name = ? WHERE id = ?`, name, id)
		return one(res, err, fmt.Sprintf("no instance %q", id))
	})
}

// CreateInstance refuses the ID of a deleted instance unless reuse is set, as its volume and backups are still there.
func (s *Store) CreateInstance(id, name string, reuse bool) error {
	if err := keys.CheckInstanceID(id); err != nil {
		return err
	}
	name, err := CheckName(name)
	if err != nil {
		return err
	}
	name = cmp.Or(name, id)
	if deleted, err := s.WasDeleted(id); err != nil {
		return err
	} else if deleted && !reuse {
		return fmt.Errorf("there was an instance %q before: %w", id, ErrUsedID)
	}
	return s.change("instance create", id, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT OR IGNORE INTO instances (id, name) VALUES (?, ?)`, id, name)
		return one(res, err, fmt.Sprintf("instance %q already exists", id))
	})
}

// FreeInstanceID makes an ID from a name that no instance has or had, or "" if the name has nothing to make it from.
func (s *Store) FreeInstanceID(name string) (string, error) {
	name = fold.Replace(strings.ToLower(tidy(name)))
	if !strings.ContainsAny(name, "abcdefghijklmnopqrstuvwxyz0123456789") {
		return "", nil
	}
	return free(instanceIDFrom(strings.ReplaceAll(name, "@", "-")), 30, func(id string) (bool, error) {
		var missing NoInstance
		if err := s.HasInstance(id); err == nil {
			return true, nil
		} else if !errors.As(err, &missing) {
			return false, err
		}
		return s.WasDeleted(id)
	})
}

func (s *Store) Instances() ([]Instance, error) {
	return query(s.db, scanInstance, `SELECT id, name, keep_running, limited_users FROM instances ORDER BY id`)
}

// InstancesOf lists the instances a user is a member of.
func (s *Store) InstancesOf(user string) ([]Instance, error) {
	return query(s.db, scanInstance, `SELECT i.id, i.name, i.keep_running, i.limited_users FROM instances i
		JOIN members m ON m.instance = i.id WHERE m.user = ? ORDER BY i.name`, user)
}

func scanInstance(r *sql.Rows, i *Instance) error {
	return r.Scan(&i.ID, &i.Name, &i.KeepRunning, &i.LimitedUsers)
}

// WasDeleted reports whether an instance with this ID was ever deleted.
func (s *Store) WasDeleted(id string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM audit WHERE action = 'instance delete' AND target = ?`, id).Scan(&n)
	return n > 0, err
}

// HasInstance fails when there is no such instance.
func (s *Store) HasInstance(id string) error {
	err := s.db.QueryRow(`SELECT id FROM instances WHERE id = ?`, id).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return NoInstance(id)
	}
	return err
}

// NoInstance is the ID of an instance that does not exist.
type NoInstance string

func (n NoInstance) Error() string { return fmt.Sprintf("no instance %q", string(n)) }

// DeleteInstance forgets the instance, its members and their sessions there. Its restarts are over: what runs in it
// ends with its container, and a new instance may get its ID.
func (s *Store) DeleteInstance(id string) error {
	return s.change("instance delete", id, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE jobs SET state = ?, message = 'The instance was deleted.' WHERE instance = ? AND action = 'restart' AND state IN (?, ?)`,
			JobDone, id, JobWaiting, JobRetrying); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM sessions WHERE instance = ?`, id); err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM instances WHERE id = ?`, id)
		return one(res, err, fmt.Sprintf("no instance %q", id))
	})
}

func (s *Store) SetKeepRunning(id string, on bool) error {
	return s.change(fmt.Sprintf("instance keep-running %t", on), id, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE instances SET keep_running = ? WHERE id = ?`, on, id)
		return one(res, err, fmt.Sprintf("no instance %q", id))
	})
}

// SetLimitedUsers limits the rights of an instance's users, or gives them back. Its admins keep theirs.
func (s *Store) SetLimitedUsers(id string, on bool) error {
	return s.change(fmt.Sprintf("instance limited-users %t", on), id, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE instances SET limited_users = ? WHERE id = ?`, on, id)
		return one(res, err, fmt.Sprintf("no instance %q", id))
	})
}

// Changing marks that an instance's run is about to be stopped or replaced, also for edge when this is another
// process, and returns how to say that this is over. Run is odd in between, and different afterwards. Never said, it
// stays odd until the next change is over. Each change makes it another odd number: see Ended.
func (s *Store) Changing(id string) (done func(), err error) {
	if _, err := s.db.Exec(`UPDATE instances SET run = (run + 1) | 1 WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return s.changed(id), nil
}

func (s *Store) changed(id string) func() {
	return func() {
		if _, err := s.db.Exec(`UPDATE instances SET run = (run | 1) + 1 WHERE id = ?`, id); err != nil {
			slog.Error("marking an instance's run", "instance", id, "error", err)
		}
	}
}

// ChangingFor is Changing for a restart. The job keeps the mark if nothing else may be changing the instance.
func (s *Store) ChangingFor(job *Job) (done func(), err error) {
	err = s.db.QueryRow(`UPDATE instances SET run = (run + 1) | 1 WHERE id = ? AND (run % 2 = 0 OR run = ?) RETURNING run`,
		job.Instance, job.mark).Scan(&job.mark)
	if errors.Is(err, sql.ErrNoRows) {
		job.mark = 0
		return s.Changing(job.Instance)
	} else if err != nil {
		return nil, err
	}
	return s.changed(job.Instance), nil
}

// Ended says that the change of an earlier try is over, whose answer got lost. The mark stays if anything else may be
// changing the instance: edge would let requests through to a run it has not synced.
func (s *Store) Ended(job *Job) error {
	if job.mark == 0 {
		return nil
	}
	_, err := s.db.Exec(`UPDATE instances SET run = run + 1 WHERE id = ? AND run = ?`, job.Instance, job.mark)
	return err
}

// Run is the mark Changing leaves, 0 for an instance never changed or not there.
func (s *Store) Run(id string) (run int64, err error) {
	err = s.db.QueryRow(`SELECT run FROM instances WHERE id = ?`, id).Scan(&run)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return run, err
}

// AddMember adds a member or changes their role. A change ends their sessions there, so the new role applies, and
// RoleChanges tells them why.
func (s *Store) AddMember(instance, name string, admin bool) error {
	name = strings.ToLower(name) // the audit log has names as they are stored
	return s.change(fmt.Sprintf("member add admin=%t", admin), instance+" "+name, func(tx *sql.Tx) error {
		id, err := userID(tx, name)
		if err != nil {
			return err
		}
		var exists int
		if err := tx.QueryRow(`SELECT count(*) FROM instances WHERE id = ?`, instance).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("no instance %q", instance)
		}
		const ended = ` FROM sessions WHERE user = ?1 AND instance = ?2
			AND EXISTS (SELECT 1 FROM members WHERE user = ?1 AND instance = ?2 AND admin != ?3)`
		if _, err := tx.Exec(`INSERT OR IGNORE INTO role_changes SELECT parent, instance, user`+ended, id, instance, admin); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE`+ended, id, instance, admin); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO members VALUES (?, ?, ?) ON CONFLICT DO UPDATE SET admin = excluded.admin`, instance, id, admin)
		return err
	})
}

// RoleChanges names the instances a portal session was put out of by a new role and that were not opened again since.
func (s *Store) RoleChanges(portalToken string) ([]string, error) {
	return query(s.db, func(r *sql.Rows, name *string) error { return r.Scan(name) },
		`SELECT i.name FROM role_changes c JOIN instances i ON i.id = c.instance WHERE c.session = ? ORDER BY i.name`, hashToken(portalToken))
}

// RemoveMember removes a member and ends their sessions there. With restart, it records one as DeleteUser does.
func (s *Store) RemoveMember(instance, name string, restart bool) (jobs []Job, err error) {
	name = strings.ToLower(name) // the audit log has names as they are stored
	err = s.change("member remove", instance+" "+name, func(tx *sql.Tx) error {
		id, err := userID(tx, name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM sessions WHERE user = ? AND instance = ?`, id, instance); err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM members WHERE instance = ? AND user = ?`, instance, id)
		if err := one(res, err, fmt.Sprintf("%q is not a member of %q", name, instance)); err != nil || !restart {
			return err
		}
		job, err := s.addJob(tx, instance, "restart", cmp.Or(s.actor, commandLine))
		jobs = []Job{job}
		return err
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

func (s *Store) Members(instance string) ([]Member, error) {
	return query(s.db, func(r *sql.Rows, m *Member) error {
		return r.Scan(&m.ID, &m.Name, &m.Display, &m.Disabled, &m.Admin)
	}, `SELECT u.id, u.name, u.display, u.disabled, m.admin FROM members m
		JOIN users u ON u.id = m.user WHERE m.instance = ? ORDER BY u.name`, instance)
}

// Allowed are the user IDs that may use the instance now, sorted, and which of them are its admins. If the rights of the
// others are limited, projects names each one's own project by user ID, else it is nil.
func (s *Store) Allowed(instance string) (members, admins []string, projects map[string]string, err error) {
	all, err := s.Members(instance)
	if err != nil {
		return nil, nil, nil, err
	}
	limited, err := exists(s.db, `SELECT 1 FROM instances WHERE id = ? AND limited_users != 0`, instance)
	if err != nil {
		return nil, nil, nil, err
	}
	called := map[string]int{}
	if limited {
		projects = map[string]string{}
	}
	for _, m := range all {
		called[m.Display]++
	}
	for _, m := range all {
		if m.Disabled {
			continue
		}
		members = append(members, m.ID)
		if m.Admin {
			admins = append(admins, m.ID)
		} else if limited && called[m.Display] > 1 {
			projects[m.ID] = m.Display + " (" + m.Name + ")"
		} else if limited {
			projects[m.ID] = m.Display
		}
	}
	slices.Sort(members)
	slices.Sort(admins)
	return members, admins, projects, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewSession starts a portal session and returns its token.
func (s *Store) NewSession(user string) (string, error) {
	now := s.Now()
	for _, table := range []string{"sessions", "tickets"} {
		if _, err := s.db.Exec(`DELETE FROM `+table+` WHERE expires <= ?`, now.UnixMilli()); err != nil {
			return "", err
		}
	}
	token := rand.Text()
	_, err := s.db.Exec(`INSERT INTO sessions VALUES (?, ?, '', NULL, ?)`, hashToken(token), user, now.Add(SessionLifetime).UnixMilli())
	return token, err
}

// PortalSession returns who a portal token belongs to.
func (s *Store) PortalSession(token string) (u User, ok bool, err error) {
	err = s.db.QueryRow(`SELECT u.id, u.name, u.display, u.id IN (SELECT user FROM identities), u.admin
		FROM sessions s JOIN users u ON u.id = s.user
		WHERE s.hash = ? AND s.instance = '' AND s.expires > ? AND u.disabled = 0`, hashToken(token), s.Now().UnixMilli()).
		Scan(&u.ID, &u.Name, &u.Display, &u.Company, &u.Admin)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

// LoggedInWithin reports whether a portal token is of a login at most this long ago.
func (s *Store) LoggedInWithin(token string, d time.Duration) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM sessions WHERE hash = ? AND instance = '' AND expires >= ?`,
		hashToken(token), s.Now().Add(SessionLifetime-d).UnixMilli()).Scan(&n)
	return n == 1, err
}

// InstanceSession reports whether token still lets its user into instance.
func (s *Store) InstanceSession(token, instance string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user
		JOIN members m ON m.user = s.user AND m.instance = s.instance
		WHERE s.hash = ? AND s.instance = ? AND s.expires > ? AND u.disabled = 0`,
		hashToken(token), instance, s.Now().UnixMilli()).Scan(&n)
	return n == 1, err
}

// EndSession logs out: the portal session and every instance session made from it.
func (s *Store) EndSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE hash = ?`, hashToken(token))
	return err
}

// NewTicket returns a one-use ticket that lets the portal session into instance.
func (s *Store) NewTicket(portalToken, instance string) (string, error) {
	ticket := rand.Text()
	_, err := s.db.Exec(`INSERT INTO tickets VALUES (?, ?, ?, ?)`,
		hashToken(ticket), hashToken(portalToken), instance, s.Now().Add(TicketLifetime).UnixMilli())
	return ticket, err
}

// Redeem uses up a ticket and starts an instance session for a current, enabled member.
func (s *Store) Redeem(ticket, instance string) (token string, m Member, ok bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", m, false, err
	}
	defer tx.Rollback()
	now := s.Now().UnixMilli()
	var session string
	var expires int64
	err = tx.QueryRow(`DELETE FROM tickets WHERE hash = ? AND instance = ? AND expires > ? RETURNING session`,
		hashToken(ticket), instance, now).Scan(&session)
	if errors.Is(err, sql.ErrNoRows) {
		return "", m, false, nil
	} else if err != nil {
		return "", m, false, err
	}
	err = tx.QueryRow(`SELECT u.id, u.name, u.display, m.admin, s.expires FROM sessions s JOIN users u ON u.id = s.user
		JOIN members m ON m.user = s.user AND m.instance = ?
		WHERE s.hash = ? AND s.expires > ? AND u.disabled = 0`, instance, session, now).
		Scan(&m.ID, &m.Name, &m.Display, &m.Admin, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", m, false, tx.Commit() // the ticket stays used
	} else if err != nil {
		return "", m, false, err
	}
	token = rand.Text()
	if _, err := tx.Exec(`INSERT INTO sessions VALUES (?, ?, ?, ?, ?)`, hashToken(token), m.ID, instance, session, expires); err != nil {
		return "", m, false, err
	}
	if _, err := tx.Exec(`DELETE FROM role_changes WHERE session = ? AND instance = ?`, session, instance); err != nil {
		return "", m, false, err
	}
	if err := tx.Commit(); err != nil {
		return "", m, false, err
	}
	return token, m, true, nil
}

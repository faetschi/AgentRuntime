package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/faetschi/agentruntime/internal/keys"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func login(t *testing.T, s *Store, subject string, personal bool, names ...string) User {
	t.Helper()
	u, _, err := s.CompanyLogin(Identity{Issuer: "https://a.test", Subject: subject, Names: names}, personal)
	must(t, err)
	return u
}

func TestCompanyNames(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "db"))
	must(t, s.AddUser("ann", "", "a long password"))
	long := strings.Repeat("x", 100)
	for n, c := range []struct {
		names []string
		want  string
	}{
		{[]string{"ann"}, "ann-2"},
		{[]string{"ANN"}, "ann-3"},
		{[]string{"", "Jörg.Müller@Firma.de"}, "joerg.mueller@firma.de"},
		{[]string{"", "", "Anna Maria Groß"}, "anna.maria.gross"},
		{[]string{"", "", ""}, "user"},
		{[]string{"  ", "§§§", "李"}, "user-2"},
		{[]string{"_-.@"}, "user-3"},
		{[]string{"DOMAIN\\bo b"}, "domainbo.b"},
		{[]string{long}, long[:64]},
		{[]string{long}, long[:62] + "-2"},
	} {
		u := login(t, s, "name"+string(rune('a'+n)), false, c.names...)
		if u.Name != c.want || !userName.MatchString(u.Name) || u.Display != c.want {
			t.Errorf("%q: got %q shown as %q, want %q", c.names, u.Name, u.Display, c.want)
		}
	}
	// The issuer is part of who someone is.
	a := login(t, s, "same", false, "eve")
	b, first, err := s.CompanyLogin(Identity{Issuer: "https://b.test", Subject: "same", Names: []string{"eve"}, Display: "Eve\x1b[31m\tE‮"}, false)
	must(t, err)
	if !first || b.ID == a.ID || b.Name != "eve-2" || b.Display != "Eve [31m E" {
		t.Errorf("another issuer: %+v", b)
	}
}

func TestPersonalInstances(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "db"))
	instances := func(u User) (ids []string) {
		t.Helper()
		all, err := s.InstancesOf(u.ID)
		must(t, err)
		for _, i := range all {
			ids = append(ids, i.ID)
		}
		return ids
	}
	seen := map[string]bool{}
	one := func(u User, want string) {
		t.Helper()
		got := instances(u)
		if len(got) != 1 || !strings.HasPrefix(got[0], want+"-") || len(got[0]) != len(want)+7 || !keys.ValidInstanceID(got[0]) || seen[got[0]] {
			t.Fatalf("%s has %v, want %s-xxxxxx", u.Name, got, want)
		}
		seen[got[0]] = true
		if members, err := s.Members(got[0]); err != nil || len(members) != 1 || !members[0].Admin {
			t.Fatal("not its admin:", members, err)
		}
	}

	// Twice at the same moment.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, _, err := s.CompanyLogin(Identity{Issuer: "https://a.test", Subject: "1", Names: []string{"Jörg.Müller@firma.de"}}, true); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	joerg := login(t, s, "1", true)
	one(joerg, "joerg-mueller")
	if users, _ := s.Users(); len(users) != 1 {
		t.Fatal(users)
	}

	// Deleted by an admin: not made again, and the ID is not given to anyone else.
	must(t, s.DeleteInstance(instances(joerg)[0]))
	login(t, s, "1", true)
	if got := instances(joerg); got != nil {
		t.Fatal("made again:", got)
	}
	one(login(t, s, "2", true, "joerg.mueller"), "joerg-mueller")

	must(t, s.CreateInstance("it", "IT", false))
	one(login(t, s, "3", true, "it"), "it")
	one(login(t, s, "4", true, "4711"), "u-4711")
	one(login(t, s, "5", true, "@@"), "user")
	long := strings.Repeat("ab.", 30)
	one(login(t, s, "6", true, long), "ab-ab-ab-ab-ab-ab-ab-ab")
	one(login(t, s, "7", true, long), "ab-ab-ab-ab-ab-ab-ab-ab")

	// Without the setting, none; and none later either, as it is made at the first login only.
	u := login(t, s, "8", false, "nobody")
	login(t, s, "8", true)
	if got := instances(u); got != nil {
		t.Fatal(got)
	}
}

// The schema of the first version, as it was: do not change it when the schema does.
const firstSchema = `
CREATE TABLE users (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, display TEXT NOT NULL,
	hash BLOB NOT NULL, disabled INTEGER NOT NULL DEFAULT 0);
CREATE TABLE instances (id TEXT PRIMARY KEY, name TEXT NOT NULL, keep_running INTEGER NOT NULL DEFAULT 0);
CREATE TABLE members (instance TEXT NOT NULL REFERENCES instances ON DELETE CASCADE,
	user TEXT NOT NULL REFERENCES users ON DELETE CASCADE, admin INTEGER NOT NULL, PRIMARY KEY (instance, user));
CREATE TABLE sessions (hash TEXT PRIMARY KEY, user TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
	instance TEXT NOT NULL, parent TEXT REFERENCES sessions ON DELETE CASCADE, expires INTEGER NOT NULL);
CREATE INDEX sessions_parent ON sessions (parent);
CREATE TABLE tickets (hash TEXT PRIMARY KEY, session TEXT NOT NULL REFERENCES sessions ON DELETE CASCADE,
	instance TEXT NOT NULL, expires INTEGER NOT NULL);
CREATE TABLE audit (at TEXT NOT NULL, actor TEXT NOT NULL, action TEXT NOT NULL, target TEXT NOT NULL);
CREATE TRIGGER audit_no_update BEFORE UPDATE ON audit BEGIN SELECT RAISE(ABORT, 'audit log is append only'); END;
CREATE TRIGGER audit_no_delete BEFORE DELETE ON audit BEGIN SELECT RAISE(ABORT, 'audit log is append only'); END;
`

// From a database of every earlier version, with what it held.
func TestUpgrade(t *testing.T) {
	for from := range len(migrations) {
		t.Run(fmt.Sprint("version ", from), func(t *testing.T) { upgradeFrom(t, from) })
	}
}

func upgradeFrom(t *testing.T, from int) {
	path := filepath.Join(t.TempDir(), "db")
	old, err := sql.Open("sqlite", path)
	must(t, err)
	hash, err := bcrypt.GenerateFromPassword([]byte("a long password"), bcrypt.MinCost)
	must(t, err)
	_, err = old.Exec(firstSchema + strings.Join(migrations[:from], "\n") + fmt.Sprintf("; PRAGMA user_version = %d;", from))
	must(t, err)
	_, err = old.Exec(`INSERT INTO users (id, name, display, hash) VALUES ('u_1', 'ann', 'Ann', ?);
		INSERT INTO instances (id, name, keep_running) VALUES ('it', 'IT', 1);
		INSERT INTO members VALUES ('it', 'u_1', 1);
		INSERT INTO sessions VALUES ('`+hashToken("tok")+`', 'u_1', '', NULL, 9999999999999);
		INSERT INTO audit VALUES ('2026-01-01T00:00:00Z', 'admin', 'instance delete', 'gone')`, hash)
	must(t, err)
	must(t, old.Close())

	for range 2 { // the second time there is nothing left to do
		s := open(t, path)
		var version int
		must(t, s.db.QueryRow(`PRAGMA user_version`).Scan(&version))
		if version != len(migrations) {
			t.Fatal("version", version)
		}
		u, ok, err := s.Login("ann", "a long password")
		if err != nil || !ok || u.ID != "u_1" || u.Company || u.Admin {
			t.Fatal("login", u, ok, err)
		}
		if _, ok, err := s.PortalSession("tok"); !ok || err != nil {
			t.Fatal("session lost", err)
		}
		members, err := s.Members("it")
		must(t, err)
		if len(members) != 1 || !members[0].Admin {
			t.Fatal(members)
		}
		if _, _, projects, err := s.Allowed("it"); err != nil || projects != nil {
			t.Fatal("rights of users limited by an upgrade", projects, err)
		}
		if deleted, _ := s.WasDeleted("gone"); !deleted {
			t.Fatal("audit log lost")
		}
		login(t, s, "1", true, "bea")
		var plan string
		var a, b, c int
		must(t, s.db.QueryRow(`EXPLAIN QUERY PLAN SELECT count(*) FROM audit WHERE action = 'instance delete' AND target = 'x'`).Scan(&a, &b, &c, &plan))
		if !strings.Contains(plan, "audit_target") {
			t.Fatal("audit index not used:", plan)
		}
		must(t, s.SetPlatformAdmin("ann", true))
		must(t, s.SetPlatformAdmin("ann", false))
	}
}

// Edge asks about every running instance at once, twice a second.
func TestConnectionsAreKept(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "db"))
	var all []*sql.Conn
	for range 30 {
		c, err := s.db.Conn(t.Context())
		must(t, err)
		all = append(all, c)
	}
	for _, c := range all {
		must(t, c.Close())
	}
	if n := s.db.Stats().Idle; n != 30 {
		t.Fatal("kept", n)
	}
}

func TestChangingAndChecked(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "db"))
	must(t, s.CreateInstance("it", "IT", false))
	run := func() int64 {
		n, err := s.Run("it")
		must(t, err)
		return n
	}
	for range 2 {
		before := run()
		done, err := s.Changing("it")
		must(t, err)
		if run()%2 != 1 {
			t.Fatal("not marked:", run())
		}
		done()
		if run()%2 != 0 || run() <= before {
			t.Fatal(before, run())
		}
	}
	// A command killed midway leaves it marked, until the next change.
	_, err := s.Changing("it")
	must(t, err)
	done, err := s.Changing("it")
	must(t, err)
	done()
	if run()%2 != 0 {
		t.Fatal("stays marked")
	}
	if n, err := s.Run("nope"); n != 0 || err != nil {
		t.Fatal(n, err)
	}

	// A session is checked when its check is made, not by being listed.
	must(t, s.AddUser("ann", "", "a long password"))
	users, err := s.Users()
	must(t, err)
	token, err := s.NewSession(users[0].ID)
	must(t, err)
	must(t, s.SetRefresh(token, []byte("sealed")))
	s.Now = func() time.Time { return time.Now().Add(time.Hour) }
	due := func() []Refresh {
		d, err := s.DueRefreshes(time.Minute)
		must(t, err)
		return d
	}
	if len(due()) != 1 || len(due()) != 1 {
		t.Fatal("marked by listing")
	}
	must(t, s.Checked(due()[0].Session))
	if len(due()) != 0 {
		t.Fatal("still due")
	}
}

package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestPlatformAdmin(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "db"))
	must(t, s.AddUser("ann", "", "a long password"))
	company := login(t, s, "1", false, "cy")
	for _, name := range []string{"ANN", company.Name} {
		must(t, s.SetPlatformAdmin(name, true))
	}
	token, err := s.NewSession(company.ID)
	must(t, err)
	if u, ok, err := s.PortalSession(token); !ok || err != nil || !u.Admin || !u.Company {
		t.Fatal(u, ok, err)
	}
	must(t, s.SetPlatformAdmin("cy", false))
	if u, ok, _ := s.PortalSession(token); !ok || u.Admin {
		t.Fatal("still admin", u)
	}
	if s.SetPlatformAdmin("nobody", true) == nil {
		t.Fatal("no such user")
	}
	users, err := s.Users()
	must(t, err)
	if !users[0].Admin || users[1].Admin {
		t.Fatal(users)
	}
}

func TestAuditFilter(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "db"))
	// A person and an instance of the same name, and names that LIKE would confuse.
	for _, name := range []string{"it", "a_b", "axb"} {
		must(t, s.AddUser(name, "", "a long password"))
	}
	must(t, s.CreateInstance("it", "", false))
	must(t, s.As("boss").AddMember("it", "a_b", false))
	must(t, s.SetDisabled("it", true))
	must(t, s.Audit("a_b", "login", ""))

	actions := func(person, instance string) (out []string) {
		t.Helper()
		entries, err := s.AuditEntries(person, instance, 0, 100)
		must(t, err)
		for _, e := range entries {
			out = append(out, e.Actor+" "+e.Action+" "+e.Target)
		}
		return out
	}
	for _, c := range []struct {
		person, instance string
		want             int
	}{
		{"", "", 7}, {"a_b", "", 3}, {"axb", "", 1}, {"boss", "", 1}, {"it", "", 2},
		{"", "it", 2}, {"a_b", "it", 1}, {"nobody", "", 0},
	} {
		if got := actions(c.person, c.instance); len(got) != c.want {
			t.Errorf("person %q instance %q: %v", c.person, c.instance, got)
		}
	}
	page, err := s.AuditEntries("", "", 1, 2)
	must(t, err)
	if len(page) != 2 || page[0].Action != "user disable" {
		t.Error(page)
	}
}

// A database of the second version (company login) gets the admin flag, and nobody has it.
func TestUpgradeFromCompanyLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	old, err := sql.Open("sqlite", path)
	must(t, err)
	_, err = old.Exec(firstSchema + migrations[0] + `
		INSERT INTO users VALUES ('u_1', 'cy', 'Cy', x'', 0);
		INSERT INTO identities VALUES ('https://a.test', '1', 'u_1');
		PRAGMA user_version = 1`)
	must(t, err)
	must(t, old.Close())

	s := open(t, path)
	var version int
	must(t, s.db.QueryRow(`PRAGMA user_version`).Scan(&version))
	users, err := s.Users()
	must(t, err)
	if version != len(migrations) || len(users) != 1 || users[0].Admin || !users[0].Company {
		t.Fatal(version, users)
	}
	must(t, s.SetPlatformAdmin("cy", true))
	job, err := s.AddJob("it", "stop", "cy")
	must(t, err)
	must(t, s.SetJob(job.ID, JobDone, "ok"))
	if left, err := s.UnfinishedJobs(); err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
	if err := s.CreateInstance("gone", "", false); err != nil {
		t.Fatal(err)
	}
	must(t, s.DeleteInstance("gone"))
	if err := s.CreateInstance("gone", "", false); !errors.Is(err, ErrUsedID) {
		t.Fatal(err)
	}
}

// Without a record of the restart, nobody would know that what the person left running must end.
func TestNoEndOfAccessWithoutRestart(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "db"))
	must(t, s.AddUser("cy", "", "a long password"))
	must(t, s.CreateInstance("it", "", false))
	must(t, s.AddMember("it", "cy", false))
	for what, end := range map[string]func() ([]Job, error){
		"remove":  func() ([]Job, error) { return s.RemoveMember("it", "cy", true) },
		"disable": func() ([]Job, error) { return s.Disable("cy", true) },
		"delete":  func() ([]Job, error) { return s.DeleteUser("cy", true) },
	} {
		_, err := s.db.Exec(`CREATE TRIGGER full BEFORE INSERT ON jobs BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
		must(t, err)
		if jobs, err := end(); err == nil || len(jobs) != 0 {
			t.Error(what, jobs, err)
		}
		if members, err := s.Members("it"); err != nil || len(members) != 1 || members[0].Disabled {
			t.Error(what, members, err)
		}
		_, err = s.db.Exec(`DROP TRIGGER full`)
		must(t, err)
	}
	jobs, err := s.As("ann").RemoveMember("it", "cy", true)
	must(t, err)
	if left, err := s.UnfinishedJobs(); err != nil || len(left) != 1 || left[0] != jobs[0] || jobs[0].Actor != "ann" || jobs[0].Action != "restart" {
		t.Error(left, jobs, err)
	}
}

func TestDeleteUser(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "db"))
	cy := login(t, s, "1", false, "cy")
	must(t, s.CreateInstance("it", "", false))
	must(t, s.AddMember("it", cy.Name, true))
	portal, err := s.NewSession(cy.ID)
	must(t, err)
	must(t, s.SetRefresh(portal, []byte("sealed")))
	ticket, err := s.NewTicket(portal, "it")
	must(t, err)
	_, _, ok, err := s.Redeem(ticket, "it")
	must(t, err)
	if !ok {
		t.Fatal("not let in")
	}
	_, err = s.NewTicket(portal, "it")
	must(t, err)

	must(t, s.SetPlatformAdmin("cy", true))
	if _, err := s.DeleteUser("cy", true); err == nil {
		t.Fatal("deleted a platform admin")
	}
	must(t, s.SetPlatformAdmin("cy", false))
	jobs, err := s.DeleteUser("CY", false)
	must(t, err)
	if len(jobs) != 0 {
		t.Fatal(jobs)
	}
	for _, table := range []string{"users", "identities", "sessions", "tickets", "refresh_tokens", "members", "jobs"} {
		var n int
		must(t, s.db.QueryRow(`SELECT count(*) FROM `+table).Scan(&n))
		if n != 0 {
			t.Error(table, n)
		}
	}
	must(t, s.HasInstance("it"))
	if _, err := s.DeleteUser("cy", true); err == nil {
		t.Fatal("no such user")
	}
	// The next company login makes a new account with nothing of the old one's.
	again := login(t, s, "1", false, "cy")
	if theirs, err := s.InstancesOf(again.ID); err != nil || again.ID == cy.ID || again.Name != "cy" || len(theirs) != 0 {
		t.Fatal(again, theirs, err)
	}
	entries, err := s.AuditEntries("cy", "", 0, 100)
	must(t, err)
	if len(entries) < 4 || entries[0].ActorGone || !entries[len(entries)-1].ActorGone {
		t.Fatal(entries)
	}
}

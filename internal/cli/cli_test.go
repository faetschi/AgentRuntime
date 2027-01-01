package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/store"
)

func TestCommands(t *testing.T) {
	var calls []string
	var interrupt context.CancelFunc // set: the next stop is interrupted, as by Ctrl-C
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if interrupt != nil && strings.HasSuffix(r.URL.Path, "/stop") {
			interrupt()
			<-r.Context().Done()
			return
		}
		if strings.HasSuffix(r.URL.Path, "/two/backup") {
			http.Error(w, "disk full", http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/v1/instances" {
			w.Write([]byte(`{"it":{"state":"running"}}`))
			return
		}
		w.Write([]byte(`{"state":"running","file":"it-x.tar.gz"}`))
	}))
	defer manager.Close()
	db := filepath.Join(t.TempDir(), "db")
	t.Setenv("AGENTRUNTIME_DB", db)
	t.Setenv("AGENTRUNTIME_KEYS", t.TempDir())
	t.Setenv("AGENTRUNTIME_MANAGER_URL", manager.URL)
	t.Setenv("AGENTRUNTIME_SECRET", strings.Repeat("s", 32))

	seed, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := seed.CompanyLogin(store.Identity{Issuer: "https://id.test", Subject: "1", Names: []string{"cy"}}, false); err != nil {
		t.Fatal(err)
	}
	seed.Close()

	for _, c := range []struct {
		args, in, out string
		ok            bool
	}{
		{"user add Ann --display Ann", "a long password\n", "", true},
		{"user add ann", "a long password", "", false},
		{"user add bob", "short\n", "", false},
		{"user add bad/name", "a long password", "", false},
		{"user passwd nobody", "a long password", "", false},
		{"user passwd ann", "another password\r\n", "", true},
		{"user disable ann", "", "", true},
		{"user list", "", "disabled", true},
		{"user list", "", "company  enabled", true},
		{"user list", "", "local  ", true},
		{"user passwd cy", "another password", "", false},
		{"user disable cy", "", "", true},
		{"user enable cy", "", "", true},
		{"instance create cys", "", "", true},
		{"member add cys cy", "", "", true},
		{"member remove cys cy --no-restart", "", "", true},
		{"user enable ann", "", "", true},
		{"instance create it --name IT", "", "", true},
		{"instance create it", "", "", false},
		{"instance create Bad", "", "", false},
		{"member add it ann --admin", "", "", true},
		{"member add nope ann", "", "", false},
		{"member list it", "", "admin", true},
		{"member list nope", "", "", false},
		{"instance keep-running it on", "", "", true},
		{"instance keep-running it maybe", "", "", false},
		{"instance limited-users it on", "", "", true},
		{"instance limited-users it maybe", "", "", false},
		{"instance limited-users nope on", "", "", false},
		{"instance list", "", "true          true", true},
		{"instance limited-users it off", "", "", true},
		{"instance list", "", "running", true},
		{"instance list", "", "cys  cys   stopped", true}, // no container
		{"instance rename it Renamed", "", "", true},
		{"instance list", "", "Renamed", true},
		{"instance rename nope x", "", "", false},
		{"instance rename it", "", "", false},
		{"instance stop it", "", "", true},
		{"instance backup it", "", "it-x.tar.gz", true},
		{"instance restore it it-x.tar.gz", "", "", true},
		{"instance restore it", "", "", false},
		{"instance stop nope", "", "", false},
		{"user add bea", "a long password", "", true},
		{"member add it bea", "", "", true},
		{"user disable bea", "", "Restarted it", true},
		{"user enable bea", "", "", true},
		{"member remove it bea --no-restart", "", "", true},
		{"member remove it ann", "", "", true}, // nobody left: stopped, not restarted
		{"key add team --provider opencode-go", "team-secret\n", "", true},
		{"key add team --provider other", "team-secret\n", "", false},
		{"key add", "", "", false},
		{"key assign it team", "", "stop it", true},
		{"key assign it nope", "", "", false},
		{"key list", "", "team     opencode-go  it", true},
		{"key remove team", "", "", false},
		{"key assign it none", "", "", true},
		{"key remove team", "", "", true},
		{"member remove it ann", "", "", false},
		{"instance delete it", "", "-f name=ar-v-it\nDelete it for good with: docker exec agentruntime-manager agentruntime volume rm", true},
		{"instance delete it", "", "key assign it default", true},
		{"instance delete it", "", "Deleted", true}, // finishes an interrupted one
		{"instance delete typo", "", "", false},
		{"instance create it", "", "", false}, // its data may still be there
		{"instance create it --reuse", "", "", true},
		{"user admin Ann on", "", "", true},
		{"user admin cy on", "", "", true},
		{"user list", "", "enabled  admin", true},
		{"user admin cy off", "", "", true},
		{"user admin ann maybe", "", "", false},
		{"user admin ann", "", "", false},
		{"user admin nobody on", "", "", false},
		{"user rename cy Cyrus", "", "", true},
		{"user list", "", "Cyrus", true},
		{"user rename nobody x", "", "", false},
		{"user rename cy", "", "", false},
		{"user delete ann", "", "", false}, // a platform admin
		{"user delete bea --no-restart", "", "", true},
		{"member add it cy", "", "", true},
		{"user delete cy", "", "", true}, // nobody left: stopped, not restarted
		{"user delete cy", "", "", false},
		{"user list extra", "", "", false},
		{"bogus", "", "", false},
	} {
		var out strings.Builder
		stdin, stdout = strings.NewReader(c.in), &out
		err := Run(context.Background(), strings.Fields(c.args))
		if (err == nil) != c.ok || !strings.Contains(out.String(), c.out) {
			t.Errorf("%s: err %v, output %q", c.args, err, out.String())
		}
	}
	got := strings.Join(calls, ",")
	if !strings.Contains(got, "DELETE /v1/instances/it") || strings.Count(got, "/ensure") != 1 || strings.Count(got, "/stop") != 4 {
		t.Error(got)
	}

	s, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok, err := s.Login("ann", "another password"); !ok || err != nil {
		t.Error("password was not changed", err)
	}
	if left, err := s.UnfinishedJobs(); err != nil || len(left) != 0 {
		t.Error("restarts of a finished command are still waiting", left, err)
	}

	for _, err := range []error{s.AddUser("dee", "", "a long password"), s.CreateInstance("one", "", false),
		s.CreateInstance("two", "", false), s.AddMember("one", "dee", false), s.AddMember("two", "dee", false)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	// The admin page names a failed backup from the command line too.
	if err := Run(context.Background(), []string{"instance", "backup", "two"}); err == nil {
		t.Error("a failed backup was not reported")
	}
	if jobs, err := s.FailedJobs(time.Time{}); err != nil || len(jobs) != 1 || jobs[0].Instance != "two" || jobs[0].Action != "backup" {
		t.Error("the failed backup is not recorded", jobs, err)
	}
	if jobs, err := s.Jobs("it"); err != nil || len(jobs) == 0 || jobs[len(jobs)-1].State != store.JobDone || jobs[len(jobs)-1].Message != "Saved as it-x.tar.gz" {
		t.Error("the backup is not recorded", jobs, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	interrupt = cancel
	if err := Run(ctx, []string{"user", "delete", "dee"}); err == nil || !strings.Contains(err.Error(), "one, two") {
		t.Error("cut off:", err)
	}
	for _, id := range []string{"one", "two"} {
		if jobs, err := s.Jobs(id); err != nil || len(jobs) == 0 || jobs[0].State != store.JobFailed || !strings.HasPrefix(jobs[0].Message, "Cut off.") {
			t.Error(id, jobs, err)
		}
	}
}

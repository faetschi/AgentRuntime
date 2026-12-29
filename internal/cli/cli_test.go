package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faetschi/agentruntime/internal/store"
)

func TestCommands(t *testing.T) {
	var calls []string
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Write([]byte(`{"state":"stopped","file":"it-x.tar.gz"}`))
	}))
	defer manager.Close()
	db := filepath.Join(t.TempDir(), "db")
	t.Setenv("AGENTRUNTIME_DB", db)
	t.Setenv("AGENTRUNTIME_MANAGER_URL", manager.URL)
	t.Setenv("AGENTRUNTIME_SECRET", strings.Repeat("s", 32))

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
		{"instance list", "", "stopped", true},
		{"instance stop it", "", "", true},
		{"instance backup it", "", "it-x.tar.gz", true},
		{"instance restore it it-x.tar.gz", "", "", true},
		{"instance restore it", "", "", false},
		{"instance stop nope", "", "", false},
		{"member remove it ann", "", "", true},
		{"member remove it ann", "", "", false},
		{"instance delete it", "", "docker volume rm ar-v-it", true},
		{"instance delete it", "", "Deleted", true}, // finishes an interrupted one
		{"instance delete typo", "", "", false},
		{"instance create it", "", "", false}, // its data may still be there
		{"instance create it --reuse", "", "", true},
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
	if got := strings.Join(calls, ","); !strings.Contains(got, "DELETE /v1/instances/it") {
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
}

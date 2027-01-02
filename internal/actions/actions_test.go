package actions

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// An instance counts as being changed until the manager has answered: without an answer it may still be at it.
func TestMarkedUntilAnswered(t *testing.T) {
	type action func(context.Context, *store.Store, *managerapi.Client) (int, error)
	restart := func(ctx context.Context, db *store.Store, m *managerapi.Client) (int, error) {
		return Restart(ctx, db, m, &store.Job{Instance: "it"})
	}
	for _, a := range []struct {
		name, call string // the call to the manager that ends as below
		do         action
		did        int // when it does not finish
	}{
		{"restart", "/stop", restart, NotRunning},
		{"restart", "/ensure", restart, LeftStopped},
		{"stop", "/stop", func(ctx context.Context, db *store.Store, m *managerapi.Client) (int, error) {
			return 0, Stop(ctx, db, m, "it")
		}, 0},
		{"backup", "/backup", func(ctx context.Context, db *store.Store, m *managerapi.Client) (int, error) {
			_, err := Backup(ctx, db, m, "it")
			return 0, err
		}, 0},
		{"restore", "/restore", func(ctx context.Context, db *store.Store, m *managerapi.Client) (int, error) {
			return 0, Restore(ctx, db, m, "it", "x.tar.gz")
		}, 0},
	} {
		for _, end := range []string{"finished", "failed", "cancelled", "cut off"} {
			t.Run(a.name+a.call+" "+end, func(t *testing.T) {
				db, err := store.Open(filepath.Join(t.TempDir(), "db"))
				must(t, err)
				defer db.Close()
				must(t, db.AddUser("ann", "", "a long password"))
				must(t, db.CreateInstance("it", "IT", false))
				must(t, db.AddMember("it", "ann", false))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var answers atomic.Bool // set for the next change; a handler of the first may still be running
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					io.Copy(io.Discard, r.Body) // or the server does not notice that the caller has gone
					if strings.HasSuffix(r.URL.Path, a.call) && !answers.Load() {
						switch end {
						case "failed":
							w.WriteHeader(http.StatusServiceUnavailable)
						case "cancelled":
							cancel()
							<-r.Context().Done()
							return
						case "cut off":
							panic(http.ErrAbortHandler)
						}
					}
					io.WriteString(w, `{"state":"running"}`)
				}))
				defer server.Close()

				did, err := a.do(ctx, db, &managerapi.Client{BaseURL: server.URL})
				if (err == nil) != (end == "finished") || err != nil && did != a.did {
					t.Fatal(did, err)
				}
				run, err := db.Run("it")
				must(t, err)
				if marked := run%2 == 1; run == 0 || marked != (end == "cancelled" || end == "cut off") {
					t.Fatal("run is", run)
				}
				if run%2 == 0 {
					return
				}
				// The next change that is answered ends it.
				answers.Store(true)
				must(t, Stop(t.Context(), db, &managerapi.Client{BaseURL: server.URL}, "it"))
				if run, err = db.Run("it"); err != nil || run%2 != 0 {
					t.Fatal("stays marked:", run, err)
				}
			})
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

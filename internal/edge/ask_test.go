package edge

import (
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

type answers struct {
	mu     sync.Mutex
	got    map[string][]managerapi.Answer
	listed bool
}

// List hangs the first time.
func (a *answers) List(ctx context.Context) (map[string]managerapi.Status, error) {
	if !a.listed {
		a.listed = true
		<-ctx.Done()
		return nil, ctx.Err()
	}
	all := map[string]managerapi.Status{"stopped": {State: managerapi.Stopped}}
	for _, id := range []string{"fine", "slow", "hangs", "broken", "refuses", "unattached"} {
		all[id] = managerapi.Status{State: managerapi.Running}
	}
	return all, nil
}

func (a *answers) Answered(_ context.Context, id string, one managerapi.Answer) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.got[id] = append(a.got[id], one)
	return nil
}

type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Each running instance is asked once in each round, whatever the others do. The clock is synctest's.
func TestAskInstances(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a := &answers{got: map[string][]managerapi.Answer{}}
		go askInstances(ctx, a, func(id string) string { return "http://" + id }, tripper(func(r *http.Request) (*http.Response, error) {
			if r.Host != internalHost || r.URL.Path != "/" {
				t.Errorf("asked for %s at %s", r.URL, r.Host)
			}
			status := http.StatusOK
			switch r.URL.Host {
			case "slow":
				time.Sleep(3 * time.Second)
			case "hangs":
				<-r.Context().Done()
				return nil, r.Context().Err()
			case "broken":
				status = http.StatusServiceUnavailable
			case "refuses":
				return nil, errors.New("connection refused")
			case "unattached":
				return nil, &net.OpError{Op: "dial", Err: &net.DNSError{Name: "unattached", IsNotFound: true}}
			case "stopped":
				t.Error("asked a stopped one")
			}
			return &http.Response{StatusCode: status, Body: http.NoBody}, nil
		}))
		time.Sleep(10*time.Second + askEvery) // the list that hangs, and the wait after it
		time.Sleep(2*askEvery - time.Second)  // the last one of a round begins 5 seconds before its end
		cancel()
		synctest.Wait()
		for id, want := range map[string]managerapi.Answer{
			"fine": {OK: true}, "slow": {OK: true, MS: 3000}, "hangs": {MS: 10_000}, "broken": {}, "refuses": {},
		} {
			// The second one may not be back yet.
			if got := a.got[id]; len(got) == 0 || got[0] != want || id != "slow" && id != "hangs" && !reflect.DeepEqual(got, []managerapi.Answer{want, want}) {
				t.Errorf("%s: %v", id, got)
			}
		}
		if len(a.got) != 5 {
			t.Errorf("told about %v", a.got)
		}
	})
}

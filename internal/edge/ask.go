package edge

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	askEvery = 30 * time.Second // each running instance
	askTime  = 10 * time.Second // after which it counts as not answering
)

// askTransport makes a new connection each time, as a person who opens the instance does.
var askTransport = func() *http.Transport {
	t := transport.Clone()
	t.DisableKeepAlives = true
	return t
}()

// askInstances asks every running instance for its page, again and again until ctx ends, and tells the manager how that
// went. It is no use of the instance: nothing here touches what the idle stop looks at.
func askInstances(ctx context.Context, m interface {
	List(ctx context.Context) (map[string]managerapi.Status, error)
	Answered(ctx context.Context, id string, a managerapi.Answer) error
}, backend func(id string) string, transport http.RoundTripper) {
	wait := func(d time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
	for ctx.Err() == nil {
		listing, cancel := context.WithTimeout(ctx, 10*time.Second)
		all, _ := m.List(listing) // without the manager there is nobody to tell
		cancel()
		maps.DeleteFunc(all, func(_ string, s managerapi.Status) bool { return s.State != managerapi.Running })
		if len(all) == 0 {
			wait(askEvery)
		}
		// Spread out, so they don't all work at the same moment, and beside each other, so one that hangs delays none.
		// Sorted, so each comes at about the same moment of every round.
		for _, id := range slices.Sorted(maps.Keys(all)) {
			go func() {
				ctx, cancel := context.WithTimeout(ctx, askEvery)
				defer cancel()
				if a, ok := ask(ctx, backend(id), transport); ok {
					_ = m.Answered(ctx, id, a) // the manager logs what went wrong
				}
			}()
			wait(askEvery / time.Duration(len(all)))
		}
	}
}

// ask reports false when edge is not on the instance's network, which says nothing about the instance.
func ask(ctx context.Context, backend string, transport http.RoundTripper) (managerapi.Answer, bool) {
	began := time.Now()
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, backend+"/", nil)
	if err != nil {
		return managerapi.Answer{}, false
	}
	req.Host = internalHost
	res, err := transport.RoundTrip(req)
	a := managerapi.Answer{OK: err == nil && res.StatusCode < 500, MS: time.Since(began).Milliseconds()}
	if err == nil {
		res.Body.Close()
	}
	var name *net.DNSError
	return a, !errors.As(err, &name)
}

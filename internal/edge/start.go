package edge

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

// start is one attempt to get an instance ready for a person who opens it. It goes on when their request ends.
type start struct {
	began time.Time
	done  chan struct{} // closed when err and at are set
	err   error
	at    time.Time
}

func (s *start) finished() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// startInstance admits an instance in the background, one attempt at a time, however often it is asked. A failure
// younger than keep is returned instead of trying again.
func (e *edge) startInstance(id string, keep time.Duration) *start {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.starts[id]; s != nil && (!s.finished() || s.err != nil && time.Since(s.at) < keep) {
		return s
	}
	s := &start{began: time.Now(), done: make(chan struct{})}
	e.starts[id] = s
	e.jobs.wg.Go(func() {
		defer close(s.done)
		ctx, cancel := context.WithTimeout(e.jobs.ctx, 3*time.Minute)
		defer cancel()
		if s.err = e.admit(ctx, id, true); s.err != nil {
			slog.Error("opening instance", "instance", id, "error", s.err)
		}
		s.at = time.Now()
	})
	return s
}

// lastStart is the attempt that runs or ended within the last minute, or nil.
func (e *edge) lastStart(id string) *start {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.starts[id]; s != nil && (!s.finished() || time.Since(s.at) < time.Minute) {
		return s
	}
	return nil
}

// await reports whether the attempt finished while this request was willing to wait. The starting page's reload waits
// longer: the browser shows that page until the answer comes, so the person gets in as soon as the instance is ready.
func (e *edge) await(ctx context.Context, r *http.Request, s *start) bool {
	wait := e.startWait
	if r.Method == http.MethodGet && time.Since(s.began) > wait {
		wait = e.startHold
	}
	select {
	case <-s.done:
		return true
	case <-time.After(wait):
	case <-ctx.Done():
	}
	return false
}

// starting shows the starting page, which goes on to next, or loads itself again if that is "". It says why the instance
// stopped if memory was the reason: whoever was in it did not see that.
func (e *edge) starting(w http.ResponseWriter, r *http.Request, id, next string) {
	page := struct{ Next, RanOut string }{Next: next}
	if all, err := e.healths(r.Context()); err == nil && all[id].Ended {
		page.RanOut = all[id].OutOfMemory
	}
	render(w, http.StatusOK, "starting", page)
}

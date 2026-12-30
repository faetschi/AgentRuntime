package edge

import (
	"context"
	"log/slog"
	"time"
)

// start is one attempt to get an instance ready for a person who opens it. It goes on when their request ends.
type start struct {
	done chan struct{} // closed when err and at are set
	err  error
	at   time.Time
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
	s := &start{done: make(chan struct{})}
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

// await reports whether the attempt finished while this request was willing to wait.
func (e *edge) await(ctx context.Context, s *start) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(e.startWait):
	case <-ctx.Done():
	}
	return false
}

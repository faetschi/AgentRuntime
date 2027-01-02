package edge

import (
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"time"
)

var _ = template.Must(pages.Parse(`
{{define "refused"}}{{template "gate" "Not running"}}
<h1>{{.Why}}</h1>
<p>Text you had not sent yet is kept in this browser.</p>
<p><a class="button" href="{{.Portal}}">Open it from AgentRuntime</a></p>{{end}}
`))

// start is one attempt to get an instance ready for a person who opens it. It goes on when their request ends.
type start struct {
	by    wake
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

const (
	// reconnectEvery is how long after a start the next one may come from a page that was left open. An instance that
	// ends again and again is then not started without a pause.
	reconnectEvery = time.Minute
	// reconnectStarts is how many instances such pages start at once: after a reboot they all come back together, and a
	// start takes much memory. The others try again within seconds.
	reconnectStarts = 2
)

// serves reports whether this attempt is also the answer for by, so that none is begun for them.
func (s *start) serves(by wake) bool {
	if !s.finished() {
		return s.by >= by
	}
	// Only a page that was left open gets this, and only for the moment: it says nothing about the next try.
	if errors.Is(s.err, errStopped) {
		return false
	}
	age := time.Since(s.at)
	switch by {
	case byReconnect:
		return s.err != nil && age < reconnectEvery
	case byVisit:
		// So the starting page's reload shows a failure instead of starting over. A page left open loads itself again
		// to show why its instance did not start, maybe with nobody there: that must not do what only a person may.
		return s.err != nil && (age < 10*time.Second || s.by == byReconnect && refusal(s.err) != "" && age < 2*reconnectEvery)
	}
	return false
}

// startInstance admits an instance in the background, one attempt at a time, however often it is asked. It is nil when
// a page that was left open has to try again later.
func (e *edge) startInstance(id string, by wake) *start {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.starts[id]; s != nil && s.serves(by) {
		return s
	}
	if by == byReconnect {
		now := 0
		for _, s := range e.starts {
			if s.by == byReconnect && !s.finished() {
				now++
			}
		}
		if now >= reconnectStarts {
			return nil
		}
	}
	s := &start{by: by, began: time.Now(), done: make(chan struct{})}
	e.starts[id] = s
	e.jobs.wg.Go(func() {
		defer close(s.done)
		ctx, cancel := context.WithTimeout(e.jobs.ctx, 3*time.Minute)
		defer cancel()
		if s.err = e.admit(ctx, id, by); errors.Is(s.err, errOnPurpose) || errors.Is(s.err, errStopped) {
			slog.Info("instance not started", "instance", id, "reason", s.err)
		} else if s.err != nil {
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

// reloads reports whether a page that was left open should load itself again, to show why its instance stays stopped.
func (e *edge) reloads(id string) bool {
	s := e.lastStart(id)
	return s != nil && s.by == byReconnect && s.finished() && refusal(s.err) != ""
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

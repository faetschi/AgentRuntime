package manager

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// A caller that goes away must not leave its call waiting for the lock, or running later.
func TestLockWaitEndsWithCaller(t *testing.T) {
	m := &manager{secret: keys.Secret(strings.Repeat("s", 32))} // no Docker: a call that ran would panic
	handler, returned := m.handler(), make(chan struct{}, 8)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { returned <- struct{}{} }()
		handler.ServeHTTP(w, r)
	}))
	defer s.Close()
	c := &managerapi.Client{BaseURL: s.URL, Token: m.secret.Manager()}
	m.lock("it") <- struct{}{}
	for name, call := range map[string]func(context.Context) error{
		"ensure":  func(ctx context.Context) error { _, err := c.Ensure(ctx, "it"); return err },
		"restore": func(ctx context.Context) error { return c.Restore(ctx, "it", "x") },
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		if err := call(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Error(name, err)
		}
		cancel()
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Fatal(name, "still waiting for the lock")
		}
	}
}

func TestDiskFull(t *testing.T) {
	var free, total int64
	m := &manager{secret: keys.Secret(strings.Repeat("s", 32)), config: config{disk: func() (int64, int64, error) { return free, total, nil }}}
	for _, c := range []struct {
		free, total int64
		full        bool
	}{
		{0, 0, false}, // unknown
		{5<<30 - 1, 1 << 40, true},
		{5 << 30, 1 << 40, false},
		{1<<30 - 1, 20 << 30, true}, // 5 percent of a small disk
		{1 << 30, 20 << 30, false},
	} {
		free, total = c.free, c.total
		var refusal *managerapi.Error
		err := m.diskFull()
		if errors.As(err, &refusal) != c.full || c.full && (refusal.Code != managerapi.CodeDisk || refusal.Status != 503) {
			t.Errorf("%d of %d: %v", c.free, c.total, err)
		}
	}
	free, total = 7, 100
	s := httptest.NewServer(m.handler())
	defer s.Close()
	c := &managerapi.Client{BaseURL: s.URL, Token: m.secret.Manager()}
	if l, err := c.Limits(context.Background()); err != nil || l.DiskFree != 7 || l.DiskTotal != 100 {
		t.Fatal(l, err)
	}
}

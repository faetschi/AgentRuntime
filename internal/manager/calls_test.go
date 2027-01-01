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
	handler, entered, returned := m.handler(), make(chan struct{}, 8), make(chan struct{}, 8)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { returned <- struct{}{} }()
		entered <- struct{}{}
		handler.ServeHTTP(w, r)
	}))
	defer s.Close()
	c := &managerapi.Client{BaseURL: s.URL, Token: m.secret.Manager()}
	m.lock("it") <- struct{}{}
	for name, call := range map[string]func(context.Context) error{
		"ensure":  func(ctx context.Context) error { _, err := c.Ensure(ctx, "it"); return err },
		"restore": func(ctx context.Context) error { return c.Restore(ctx, "it", "x") },
	} {
		// The caller goes away once its call has arrived, however long that takes.
		ctx, cancel := context.WithCancel(context.Background())
		failed := make(chan error)
		go func() { failed <- call(ctx) }()
		select {
		case <-entered:
		case err := <-failed:
			t.Fatal(name, "did not arrive:", err)
		}
		cancel()
		if err := <-failed; !errors.Is(err, context.Canceled) {
			t.Error(name, err)
		}
		select {
		case <-returned:
		case <-time.After(30 * time.Second):
			t.Fatal(name, "still waiting for the lock")
		}
	}
}

func TestDiskFull(t *testing.T) {
	var now managerapi.Limits
	m := &manager{secret: keys.Secret(strings.Repeat("s", 32)), config: config{disk: func() (managerapi.Limits, error) { return now, nil }}}
	for _, c := range []struct {
		level                              managerapi.Level
		free, total, filesFree, filesTotal int64
		full                               bool
	}{
		{managerapi.StartLevel, 0, 0, 0, 0, false}, // unknown
		{managerapi.StartLevel, 5<<30 - 1, 1 << 40, 0, 0, true},
		{managerapi.StartLevel, 5 << 30, 1 << 40, 0, 0, false},
		{managerapi.StartLevel, 1<<30 - 1, 20 << 30, 0, 0, true}, // 5 percent of a small disk
		{managerapi.StartLevel, 1 << 30, 20 << 30, 0, 0, false},
		{managerapi.StartLevel, 1 << 40, 2 << 40, 65535, 1310720, true}, // room, but for few files
		{managerapi.StartLevel, 1 << 40, 2 << 40, 65536, 1310720, false},
		{managerapi.BackupLevel, 10<<30 - 1, 1 << 40, 0, 0, true},
		{managerapi.BackupLevel, 10 << 30, 1 << 40, 0, 0, false},
		{managerapi.BackupLevel, 3<<30 - 1, 30 << 30, 0, 0, true}, // 10 percent of a small disk
		{managerapi.BackupLevel, 3 << 30, 30 << 30, 0, 0, false},
		{managerapi.BackupLevel, 1 << 40, 2 << 40, 131071, 1310720, true},
		{managerapi.BackupLevel, 1 << 40, 2 << 40, 131072, 1310720, false},
	} {
		now = managerapi.Limits{DiskFree: c.free, DiskTotal: c.total, FilesFree: c.filesFree, FilesTotal: c.filesTotal}
		var refusal *managerapi.Error
		err := m.diskFull(c.level)
		if errors.As(err, &refusal) != c.full || c.full && (refusal.Code != managerapi.CodeDisk || refusal.Status != 503) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	now = managerapi.Limits{DiskFree: 7, DiskTotal: 100, FilesFree: 3, FilesTotal: 10}
	s := httptest.NewServer(m.handler())
	defer s.Close()
	c := &managerapi.Client{BaseURL: s.URL, Token: m.secret.Manager()}
	if l, err := c.Limits(context.Background()); err != nil || l != now {
		t.Fatal(l, err)
	}
}

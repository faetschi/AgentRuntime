package manager

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

func TestLimits(t *testing.T) {
	m := &manager{config: config{maxRunning: 7}, secret: keys.Secret(strings.Repeat("s", 32))}
	s := httptest.NewServer(m.handler())
	defer s.Close()
	c := &managerapi.Client{BaseURL: s.URL, Token: m.secret.Manager()}
	if l, err := c.Limits(context.Background()); err != nil || l.MaxRunning != 7 {
		t.Fatal(l, err)
	}
	c.Token = "wrong"
	if _, err := c.Limits(context.Background()); err == nil {
		t.Fatal("no token needed")
	}
}

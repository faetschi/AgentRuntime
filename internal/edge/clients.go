package edge

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
)

const (
	checksPerClient  = 3   // of the four, so one is always left for others
	waitingPerClient = 100 // an office behind one address may log in at once
)

// clients shares the password checks out by address, so random user names can't keep everyone else waiting.
// shortcut: many addresses together still can, and where the proxy sees one address for everyone (Docker Desktop)
// this does not help; then limit logins in front of the server.
type clients struct {
	mu    sync.Mutex
	gates map[string]*gate
}

type gate struct {
	turns chan struct{}
	users int
}

// clientAddress is the address the proxy saw, or the /64 of an IPv6 one. The proxy adds it last.
func clientAddress(r *http.Request) string {
	address, _, _ := net.SplitHostPort(r.RemoteAddr)
	if forwarded := r.Header.Values("X-Forwarded-For"); len(forwarded) > 0 {
		all := strings.Split(forwarded[len(forwarded)-1], ",")
		address = strings.TrimSpace(all[len(all)-1])
	}
	if ip, err := netip.ParseAddr(address); err == nil && ip.Unmap().Is6() {
		prefix, _ := ip.Prefix(64)
		return prefix.String()
	}
	return address
}

// acquire waits for this client's turn. ok is false if too many of its requests wait already, or it gave up.
func (c *clients) acquire(ctx context.Context, address string) (release func(), ok bool) {
	c.mu.Lock()
	if c.gates == nil {
		c.gates = map[string]*gate{}
	}
	g := c.gates[address]
	if g == nil {
		g = &gate{turns: make(chan struct{}, checksPerClient)}
		c.gates[address] = g
	}
	if g.users >= waitingPerClient {
		c.mu.Unlock()
		return nil, false
	}
	g.users++
	c.mu.Unlock()
	leave := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if g.users--; g.users == 0 {
			delete(c.gates, address)
		}
	}
	select {
	case g.turns <- struct{}{}:
		return func() { <-g.turns; leave() }, true
	case <-ctx.Done():
		leave()
		return nil, false
	}
}

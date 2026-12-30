// Package limit keeps one instance from taking a shared service away from the others.
package limit

import (
	"net"
	"net/netip"
	"sync"
)

// Counter counts what each holder has and refuses more than Max.
type Counter struct {
	Max  int64
	mu   sync.Mutex
	used map[string]int64
}

func (c *Counter) Take(who string, n int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.used[who]+n > c.Max {
		return false
	}
	if c.used == nil {
		c.used = map[string]int64{}
	}
	c.used[who] += n
	return true
}

func (c *Counter) Give(who string, n int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.used[who] -= n; c.used[who] <= 0 {
		delete(c.used, who)
	}
}

// Used is what who has now.
func (c *Counter) Used(who string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used[who]
}

// Listener drops connections of an address that already has its share.
type Listener struct {
	net.Listener
	Conns  Counter
	Exempt func(netip.Addr) bool // may have more; nil for nobody. It holds up everyone's connections, so it must be quick.
}

func (l *Listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		tcp := c.(*net.TCPConn)
		from := tcp.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		who := from.String()
		if l.Conns.Take(who, 1) {
			return &conn{TCPConn: tcp, release: sync.OnceFunc(func() { l.Conns.Give(who, 1) })}, nil
		}
		if l.Exempt != nil && l.Exempt(from) {
			return tcp, nil
		}
		c.Close()
	}
}

// conn keeps TCPConn's CloseWrite, which tunnels need.
type conn struct {
	*net.TCPConn
	release func()
}

func (c *conn) Close() error {
	c.release()
	return c.TCPConn.Close()
}

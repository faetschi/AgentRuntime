package egress

import (
	"net"
	"sync"
)

const (
	maxTunnels  = 256       // tunnels and proxied requests of one address; npm and pip open some dozens
	maxRequests = 64        // AI requests of one instance
	maxBuffered = 64 << 20  // bytes of AI request bodies of one instance held for checking
	maxHeld     = 256 << 20 // the same of all instances together; compose gives egress the memory for it
	maxConns    = 1024      // open connections of one address, also those that never send a request
)

// limiter counts what each holder has and refuses more than max.
type limiter struct {
	max  int64
	mu   sync.Mutex
	used map[string]int64
}

func (l *limiter) take(who string, n int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used[who]+n > l.max {
		return false
	}
	if l.used == nil {
		l.used = map[string]int64{}
	}
	l.used[who] += n
	return true
}

func (l *limiter) give(who string, n int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used[who] -= n; l.used[who] <= 0 {
		delete(l.used, who)
	}
}

// limitListener drops connections of an address that already has its share.
type limitListener struct {
	net.Listener
	conns limiter
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		tcp := c.(*net.TCPConn)
		who := tcp.RemoteAddr().(*net.TCPAddr).IP.String()
		if l.conns.take(who, 1) {
			return &limitConn{TCPConn: tcp, release: sync.OnceFunc(func() { l.conns.give(who, 1) })}, nil
		}
		c.Close()
	}
}

// limitConn keeps TCPConn's CloseWrite, which tunnels need.
type limitConn struct {
	*net.TCPConn
	release func()
}

func (c *limitConn) Close() error {
	c.release()
	return c.TCPConn.Close()
}

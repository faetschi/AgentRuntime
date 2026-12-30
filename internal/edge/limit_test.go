package edge

import (
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestHeaderLimits(t *testing.T) {
	v := setup(t)
	session := v.enter(v.login("ann"), "it")
	v.want(v.get(it, "/?header=8000", session), 200)
	v.want(v.get(it, "/?header=20000", session), 502)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	v.must(err)
	s := v.e.server()
	defer s.Close()
	go s.Serve(l)
	v.url = "http://" + l.Addr().String()
	v.want(v.get(it, "/", session, header("X-Long", strings.Repeat("x", 60<<10))), 200)
	v.want(v.get(it, "/", session, header("X-Long", strings.Repeat("x", 80<<10))), 431)
}

// Connections that never send anything take only the share of the address they come from, and the reverse proxy's
// address has no limit.
func TestConnectionLimit(t *testing.T) {
	v := setup(t, func(c *config) { c.front = "192.0.2.1" }) // before its container was recreated
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	v.must(err)
	s := v.e.server()
	defer s.Close()
	go s.Serve(v.e.limited(inner))
	// open returns how many of n new connections from this address get an answer, all open at once.
	open := func(from string, n int, send string) (answered int) {
		t.Helper()
		var conns []net.Conn
		for range n {
			d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}}
			c, err := d.Dial("tcp", inner.Addr().String())
			v.must(err)
			t.Cleanup(func() { c.Close() })
			io.WriteString(c, send)
			conns = append(conns, c)
		}
		for _, c := range conns {
			c.SetReadDeadline(time.Now().Add(5 * time.Second))
			if _, err := io.ReadFull(c, make([]byte, len("HTTP/1.1"))); err == nil {
				answered++
			}
		}
		return answered
	}
	const caddy, instance, other, hello = "127.0.0.1", "127.0.0.2", "127.0.0.3", "GET /healthz HTTP/1.1\r\nHost: x\r\n\r\n"
	for range 100 {
		c, err := (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(instance)}}).Dial("tcp", inner.Addr().String())
		v.must(err)
		defer c.Close()
	}
	if n := open(instance, 5, hello); n != 0 {
		t.Error("an address that has its share got more:", n)
	}
	if n := open(other, maxConns+5, hello); n != maxConns {
		t.Error("another address got", n)
	}
	v.e.findFront(t.Context())
	if n := open(caddy, maxConns+5, hello); n != maxConns {
		t.Error("not yet the proxy's address, but it got", n)
	}
	v.e.front = caddy
	v.e.findFront(t.Context())
	if n := open(caddy, 200, hello); n != 200 {
		t.Error("the reverse proxy got only", n)
	}
	v.e.front = "nothing.invalid"
	v.e.findFront(t.Context())
	if n := open(caddy, 5, hello); n != 5 {
		t.Error("forgotten when the name could not be looked up")
	}
}

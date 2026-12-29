package egress

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// companyProxy is a stand-in that asks for a password, like many. It answers plain requests itself, and in a tunnel
// it says hello first and then echoes.
func companyProxy(t *testing.T) (*url.URL, func() []string) {
	var mu sync.Mutex
	var seen []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.RequestURI)
		mu.Unlock()
		if r.Header.Get("Proxy-Authorization") != "Basic dXNlcjpwQHNz" { // user:p@ss
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect {
			io.WriteString(w, "through the proxy")
			return
		}
		if strings.HasPrefix(r.Host, "forbidden") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		c, buf, _ := w.(http.Hijacker).Hijack()
		defer c.Close()
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\nhello ")
		io.Copy(c, buf)
	}))
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL)
	u.User = url.UserPassword("user", "p@ss")
	return u, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), seen...) }
}

func TestThroughCompanyProxy(t *testing.T) {
	logs := captureLogs(t)
	e, f := setup(t, "", "", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "direct") })
	parent, seen := companyProxy(t)
	e.parent = func(r *http.Request) (*url.URL, error) {
		if strings.HasSuffix(r.URL.Hostname(), "example.com") { // as if in NO_PROXY
			return nil, nil
		}
		return parent, nil
	}
	e.raw = (&net.Dialer{}).DialContext
	client, proxy := proxyClient(t, e)

	// The server's own DNS doesn't know this name; the proxy's does.
	c, r, status := connect(t, proxy, "only-the-proxy-knows.test:443", "early ")
	if status != 200 {
		t.Fatal(status, logs.String())
	}
	io.WriteString(c, "late")
	c.(*net.TCPConn).CloseWrite()
	if b, err := io.ReadAll(r); err != nil || string(b) != "hello early late" {
		t.Errorf("%q %v", b, err)
	}
	get := func(target string) (int, string) {
		t.Helper()
		res, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if status, body := get("http://opencode.ai/x?y"); status != 200 || body != "through the proxy" {
		t.Error(status, body)
	}
	if status, body := get("http://example.com/"); status != 200 || body != "direct" {
		t.Error("an exception went through the proxy:", status, body)
	}
	if len(f.dialed) != 1 {
		t.Errorf("dialed directly: %v", f.dialed)
	}
	if got := strings.Join(seen(), ", "); got != "CONNECT only-the-proxy-knows.test:443, GET http://opencode.ai/x?y" {
		t.Error(got)
	}

	// The filter still holds: none of these may even reach the company proxy.
	before := len(seen())
	for _, host := range []string{"private.example", "ar-i-legal", "169.254.169.254", "10.0.0.1", "[::1]", "[::ffff:a00:1]",
		"intranet", "intranet.", "some.test.", "example.com.", "foo.localhost", "db.LOCAL", "metadata.google.internal", "nas.home.arpa", "127.1", "2130706433", "0x7f.1", "10.0.0.1.", "1.2.3.0x4"} {
		if _, _, status := connect(t, proxy, host+":443", ""); status != http.StatusForbidden && status != http.StatusBadRequest {
			t.Errorf("CONNECT %s: %d", host, status)
		}
		if status, _ := get("http://" + host + "/"); status != http.StatusForbidden {
			t.Errorf("GET %s: %d", host, status)
		}
	}
	for _, host := range []string{"some。test", "x.example．com"} { // raw, as Go's client would rewrite them
		if _, _, status := connect(t, proxy, host+":443", ""); status == http.StatusOK {
			t.Errorf("CONNECT %s", host)
		}
	}
	if _, _, status := connect(t, proxy, "some.test:22", ""); status != http.StatusForbidden {
		t.Error("port 22:", status)
	}
	if after := len(seen()); after != before {
		t.Error("reached the company proxy:", seen()[before:])
	}

	// What the company proxy refuses is said so, without its address or password.
	if _, _, status := connect(t, proxy, "forbidden.test:443", ""); status != http.StatusForbidden {
		t.Error(status)
	}
	parent.User = url.UserPassword("user", "wrong-secret")
	if _, _, status := connect(t, proxy, "some.test:443", ""); status != http.StatusForbidden {
		t.Error(status)
	}
	if l := logs.String(); !strings.Contains(l, "the company proxy answered 403") || !strings.Contains(l, "the company proxy answered 407") ||
		strings.Contains(l, "wrong-secret") || strings.Contains(l, parent.Host) {
		t.Error(l)
	}
}

func TestSilentCompanyProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	e, _ := setup(t, "", "", nil)
	e.raw = (&net.Dialer{}).DialContext
	e.parent = func(*http.Request) (*url.URL, error) { return url.Parse("http://" + ln.Addr().String()) }
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if c, err := e.dialTunnel(ctx, "some.test:443"); err == nil {
		c.Close()
		t.Error("connected to nothing")
	}
}

func TestCompanyProxySetting(t *testing.T) {
	for v, ok := range map[string]bool{"": true, "http://proxy:8080": true, "https://u:secret@proxy.corp.test:443": true,
		"proxy:8080": false, "socks5://proxy:1080": false, "http://u:secret@": false, "http://u:secret@pro xy": false} {
		_, err := fromEnvironment(func(string) string { return v })
		if (err == nil) != ok || err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: %v", v, err)
		}
	}
}

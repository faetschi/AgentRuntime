package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// parentFunc names the company proxy a request must go through, or nil for a direct connection.
type parentFunc func(*http.Request) (*url.URL, error)

// fromEnvironment reads HTTPS_PROXY, HTTP_PROXY and NO_PROXY and refuses a proxy egress can't talk to.
func fromEnvironment(getenv func(string) string) (parentFunc, error) {
	for _, name := range []string{"HTTPS_PROXY", "HTTP_PROXY"} {
		if v := getenv(name); v != "" {
			// Without quoting it: it may hold a password.
			if u, err := url.Parse(v); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
				return nil, errors.New("AGENTRUNTIME_PROXY must look like http://proxy.company.com:8080")
			}
		}
	}
	return http.ProxyFromEnvironment, nil
}

// checkName is the address filter for what goes through a company proxy. That proxy looks the name up, so a name
// this server can't resolve is passed on, as many company networks resolve public names only there. A name that
// resolves here must be public here too.
func checkName(ctx context.Context, lookup lookupFunc, hostport string) error {
	host, _, _ := net.SplitHostPort(hostport)
	// Another spelling of a name in NO_PROXY, which does not match it there: intranet.company.com. with a dot, or with
	// characters that a proxy turns into plain ones.
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.:", r)
	}
	if strings.HasSuffix(host, ".") || strings.ContainsFunc(host, func(r rune) bool { return !plain(r) }) {
		return refused("write the name in plain letters and without a dot at the end")
	}
	_, err := publicAddrs(ctx, lookup, hostport)
	if !errors.Is(err, unresolved) {
		return err
	}
	labels := strings.Split(strings.ToLower(host), ".")
	last := labels[len(labels)-1]
	// One label is a name of the company network. A number at the end is an address in an unusual spelling, like 127.1.
	if len(labels) < 2 || last == "" || last[0] >= '0' && last[0] <= '9' || slices.Contains(internalNames, last) {
		return err
	}
	return nil
}

// Endings that never belong to a public name.
var internalNames = []string{"localhost", "localdomain", "local", "internal", "arpa", "intranet", "private", "corp", "home", "lan"}

// roundTripper sends each request directly or through the company proxy. check is nil for an address the
// administrator set.
type roundTripper struct {
	parent      parentFunc
	direct, via *http.Transport
	check       func(ctx context.Context, hostport string) error
}

func (e *egress) transport(direct dialFunc, check func(context.Context, string) error) http.RoundTripper {
	via := transport(e.raw)
	via.Proxy = e.parent
	via.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, res *http.Response) error {
		return proxyAnswer(res)
	}
	return &roundTripper{parent: e.parent, direct: transport(direct), via: via, check: check}
}

func (t *roundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	proxy, err := t.parent(r)
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return t.direct.RoundTrip(r)
	}
	if t.check != nil {
		if err := t.check(r.Context(), withPort(r.URL)); err != nil {
			return nil, err
		}
	}
	return t.via.RoundTrip(r)
}

func withPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return net.JoinHostPort(u.Hostname(), port)
}

func proxyAnswer(res *http.Response) error {
	if res.StatusCode == http.StatusOK {
		return nil
	}
	return refused(fmt.Sprintf("the company proxy answered %d", res.StatusCode))
}

// dialTunnel opens what an instance asked for with CONNECT, directly or through the company proxy.
func (e *egress) dialTunnel(ctx context.Context, hostport string) (net.Conn, error) {
	proxy, err := e.parent(&http.Request{URL: &url.URL{Scheme: "https", Host: hostport}})
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return e.dial(ctx, "tcp", hostport)
	}
	if err := checkName(ctx, e.lookup, hostport); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := e.raw(ctx, "tcp", withPort(proxy))
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	if proxy.Scheme == "https" {
		c = tls.Client(c, &tls.Config{ServerName: proxy.Hostname()})
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: hostport}, Host: hostport, Header: http.Header{}}
	if u := proxy.User; u != nil {
		password, _ := u.Password()
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(u.Username()+":"+password)))
	}
	r := bufio.NewReader(c)
	var res *http.Response
	if err = req.Write(c); err == nil {
		if res, err = http.ReadResponse(r, req); err == nil {
			err = proxyAnswer(res)
		}
	}
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return &tunnelConn{c, r}, nil
}

// tunnelConn also returns what the proxy sent right behind its answer.
type tunnelConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *tunnelConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *tunnelConn) CloseWrite() error {
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return c.Close()
}

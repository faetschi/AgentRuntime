package egress

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
)

const realKey = "sk-real-company-key"

var secret = keys.Secret("0123456789012345678901234567890123")

func TestPublic(t *testing.T) {
	for _, s := range []string{
		"1.1.1.1", "8.8.8.8", "100.63.255.255", "100.128.0.0", "172.15.255.255", "172.32.0.0", "192.169.0.1",
		"198.17.255.255", "198.20.0.0", "223.255.255.255",
		"2606:4700:4700::1111", "2a00:1450:4001::200e", "2001:4860:4860::8888",
	} {
		if !public(netip.MustParseAddr(s)) {
			t.Errorf("%s should be public", s)
		}
	}
	for _, s := range []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "10.200.0.2", "100.64.0.1", "100.127.255.255", "127.0.0.1", "127.255.255.254",
		"169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.8", "192.0.2.1", "192.88.99.1", "192.168.1.1",
		"198.18.0.1", "198.19.255.255", "198.51.100.1", "203.0.113.1", "224.0.0.1", "239.255.255.250",
		"240.0.0.1", "255.255.255.255", "168.63.129.16",
		"::", "::1", "::7f00:1", "::127.0.0.1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:8.8.8.8",
		"::ffff:0:a00:1", "64:ff9b::a00:1", "64:ff9b::8.8.8.8", "64:ff9b:1::a00:1", "100::1", "fc00::1",
		"fd00:ec2::254", "fe80::1", "fe80::1%eth0", "2606:4700::1%eth0", "fec0::1", "ff02::1", "ff0e::1",
		"2001::1", "2001:0:4136:e378::1", "2001:2::1", "2001:10::1", "2001:db8::1", "2002:7f00:1::1",
		"2002:808:808::1", "3fff::1", "4000::1", "5f00::1",
	} {
		if public(netip.MustParseAddr(s)) {
			t.Errorf("%s should be refused", s)
		}
	}
}

// fakeNet stands in for DNS and the internet: every allowed dial lands on one local test server.
type fakeNet struct {
	mu     sync.Mutex
	names  map[string][]string
	target string
	dialed []string
}

func (f *fakeNet) lookup(_ context.Context, host string) (out []netip.Addr, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.names[host] {
		out = append(out, netip.MustParseAddr(s))
	}
	if out == nil {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

func (f *fakeNet) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	f.mu.Lock()
	f.dialed = append(f.dialed, addr)
	target := f.target
	f.mu.Unlock()
	return (&net.Dialer{}).DialContext(ctx, network, target)
}

func TestDialer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f := &fakeNet{target: ln.Addr().String(), names: map[string][]string{
		"ok.example":    {"93.184.216.34"},
		"mixed.example": {"93.184.216.34", "10.0.0.1"},
		"mixed6":        {"2606:4700::1", "::1"},
		"ar-i-it":       {"10.200.0.2"},
		// what a libc resolver would make of odd spellings of loopback
		"127.1": {"127.0.0.1"}, "2130706433": {"127.0.0.1"}, "0x7f.0.0.1": {"127.0.0.1"}, "017700000001": {"127.0.0.1"},
		"localhost.": {"127.0.0.1"},
	}}
	dial := publicDialer(f.lookup, f.dial)
	for _, hostport := range []string{
		"mixed.example:443", "mixed6:443", "ar-i-it:80", "127.1:80", "2130706433:80", "0x7f.0.0.1:80",
		"017700000001:80", "localhost.:80", "127.0.0.1:80", "[::1]:443", "[::ffff:127.0.0.1]:443",
		"[0:0:0:0:0:ffff:a9fe:a9fe]:80", "[fe80::1%25eth0]:443", "0177.0.0.1:80", "unknown.example:443",
		":443", "ok.example", "ok.example:22", "ok.example:8080", "ok.example:0443", "ok.example:https",
	} {
		c, err := dial(context.Background(), "tcp", hostport)
		var no refused
		if !errors.As(err, &no) {
			t.Errorf("%s: want a refusal, got %v %v", hostport, c, err)
		}
	}
	if len(f.dialed) != 0 {
		t.Fatalf("dialed %v", f.dialed)
	}
	for hostport, want := range map[string]string{
		"ok.example:443": "93.184.216.34:443", "[2606:4700::1]:80": "[2606:4700::1]:80",
	} {
		f.dialed = nil
		c, err := dial(context.Background(), "tcp", hostport)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		if len(f.dialed) != 1 || f.dialed[0] != want {
			t.Errorf("%s: dialed %v", hostport, f.dialed)
		}
	}
}

// A name that answers differently the second time must not get a second chance between check and dial.
func TestDialerRebinding(t *testing.T) {
	answers := []string{"93.184.216.34", "127.0.0.1"}
	lookups := 0
	var dialed []string
	dial := publicDialer(func(context.Context, string) ([]netip.Addr, error) {
		a := netip.MustParseAddr(answers[min(lookups, 1)])
		lookups++
		return []netip.Addr{a}, nil
	}, func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		return nil, errors.New("offline")
	})
	dial(context.Background(), "tcp", "rebind.example:443")
	if lookups != 1 || len(dialed) != 1 || dialed[0] != "93.184.216.34:443" {
		t.Fatalf("lookups %d, dialed %v", lookups, dialed)
	}
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func captureLogs(t *testing.T) *logBuffer {
	l := &logBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return l
}

func setup(t *testing.T, key, override string, upstream http.HandlerFunc) (*egress, *fakeNet) {
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	f := &fakeNet{target: up.Listener.Addr().String(), names: map[string][]string{
		"example.com":     {"93.184.216.34"},
		"opencode.ai":     {"93.184.216.34"},
		"private.example": {"192.168.0.10"},
		"ar-i-it":         {"127.0.0.1"},
		"ar-i-legal":      {"10.200.0.10"},
	}}
	if override == "test" {
		override = up.URL + "/inference"
	}
	e, err := newEgress(secret, aikeys.Store{Dir: t.TempDir(), Default: aikeys.Key{Provider: aikeys.OpenCode, Secret: key}}, override, f.lookup, f.dial)
	if err != nil {
		t.Fatal(err)
	}
	e.reverse = func(context.Context, string) ([]string, error) { return []string{"ar-i-it.ar-n-it."}, nil }
	return e, f
}

func proxyClient(t *testing.T, e *egress) (*http.Client, string) {
	s := httptest.NewServer(e.proxy())
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL)
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u), DisableCompression: true}}, s.Listener.Addr().String()
}

func TestPlainHTTP(t *testing.T) {
	logs := captureLogs(t)
	var got *http.Request
	var body string
	e, f := setup(t, "", "", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got, body = r, string(b)
		w.Header().Set("Proxy-Authenticate", "Basic")
		w.Header().Set("Keep-Alive", "timeout=5")
		w.Header().Set("X-Kept", "yes")
		io.WriteString(w, "hello")
	})
	client, _ := proxyClient(t, e)
	req, _ := http.NewRequest("PUT", "http://example.com/some/path?q=hush&bad=%zz;x=1", strings.NewReader("payload"))
	req.Header.Set("Proxy-Authorization", "Basic c2VjcmV0")
	req.Header.Set("Proxy-Whatever", "1")
	req.Header.Set("Connection", "X-Hop")
	req.Header.Set("X-Hop", "1")
	req.Header.Set("X-End", "kept")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || string(answer) != "hello" || body != "payload" || got.Method != "PUT" {
		t.Fatalf("%d %q %q", res.StatusCode, answer, body)
	}
	if got.Host != "example.com" || got.URL.RequestURI() != "/some/path?q=hush&bad=%zz;x=1" || got.Header.Get("X-End") != "kept" {
		t.Errorf("forwarded %s %s %v", got.Host, got.URL.RequestURI(), got.Header)
	}
	for _, h := range []string{"Proxy-Authorization", "Proxy-Whatever", "Proxy-Connection", "X-Hop", "Connection", "X-Forwarded-For", "Accept-Encoding"} {
		if got.Header.Get(h) != "" {
			t.Errorf("request kept %s", h)
		}
	}
	if res.Header.Get("Proxy-Authenticate") != "" || res.Header.Get("Keep-Alive") != "" || res.Header.Get("X-Kept") != "yes" {
		t.Errorf("response headers %v", res.Header)
	}
	if len(f.dialed) != 1 || f.dialed[0] != "93.184.216.34:80" {
		t.Errorf("dialed %v", f.dialed)
	}
	if l := logs.String(); !strings.Contains(l, "instance=it") || !strings.Contains(l, "host=example.com") || strings.Contains(l, "some/path") || strings.Contains(l, "hush") {
		t.Errorf("log: %s", l)
	}

	for _, target := range []string{"http://private.example/", "http://example.com:8080/", "http://127.0.0.1/", "http://[::1]/", "http://unknown.example/"} {
		res, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", target, res.StatusCode)
		}
	}
}

func connect(t *testing.T, proxy, target, early string) (net.Conn, *bufio.Reader, int) {
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"+early)
	r := bufio.NewReader(c)
	res, err := http.ReadResponse(r, &http.Request{Method: "CONNECT"})
	if err != nil {
		t.Fatal(err)
	}
	return c, r, res.StatusCode
}

func TestConnect(t *testing.T) {
	captureLogs(t)
	e, f := setup(t, "", "", nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f.target = ln.Addr().String()
	go func() { // answers only after the client has half-closed
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b, _ := io.ReadAll(c)
				c.Write(append([]byte("got "), b...))
			}()
		}
	}()
	_, proxy := proxyClient(t, e)

	c, r, status := connect(t, proxy, "example.com:443", "early ")
	if status != 200 {
		t.Fatal(status)
	}
	io.WriteString(c, "late")
	c.(*net.TCPConn).CloseWrite()
	if b, err := io.ReadAll(r); err != nil || string(b) != "got early late" {
		t.Fatalf("%q %v", b, err)
	}
	if f.dialed[0] != "93.184.216.34:443" {
		t.Errorf("dialed %v", f.dialed)
	}

	for _, target := range []string{"private.example:443", "example.com:22", "169.254.169.254:80", "[::ffff:7f00:1]:443", "ar-i-legal:80"} {
		if _, _, status := connect(t, proxy, target, ""); status != http.StatusForbidden {
			t.Errorf("%s: %d", target, status)
		}
	}
	if len(f.dialed) != 1 {
		t.Errorf("dialed %v", f.dialed)
	}

	e.idle = 50 * time.Millisecond
	_, r, _ = connect(t, proxy, "example.com:443", "")
	if _, err := r.ReadByte(); err != io.EOF {
		t.Errorf("idle tunnel not closed: %v", err)
	}
}

func aiServer(t *testing.T, e *egress) string {
	s := httptest.NewServer(e.ai())
	t.Cleanup(s.Close)
	return s.URL
}

// send writes the request line verbatim, so that no client tidies up the path.
func send(t *testing.T, base, method, target string, header ...string) (int, string) {
	c, err := net.Dial("tcp", strings.TrimPrefix(base, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	req := method + " " + target + " HTTP/1.1\r\nHost: egress:3129\r\nConnection: close\r\n"
	for i := 0; i < len(header); i += 2 {
		req += header[i] + ": " + header[i+1] + "\r\n"
	}
	body := ""
	if method == "POST" && strings.Contains(target, "/responses") {
		body = `{"model":"m"}`
	}
	if strings.HasPrefix(target, "/gateway/openai/") || strings.HasPrefix(target, "/gateway/anthropic/") {
		body = `{"model":"m"}`
	}
	io.WriteString(c, fmt.Sprintf("%sContent-Length: %d\r\n\r\n%s", req, len(body), body))
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	var head bytes.Buffer
	res.Header.Write(&head)
	return res.StatusCode, head.String() + string(b)
}

func TestAIRoutes(t *testing.T) {
	logs := captureLogs(t)
	var got *http.Request
	e, _ := setup(t, realKey, "test", func(w http.ResponseWriter, r *http.Request) { got = r })
	base := aiServer(t, e)
	token := secret.LLMToken("it")

	for path, want := range map[string]string{
		"/opencode/v1/messages":                                         "/anthropic/v1/messages",
		"/opencode/v1/messages/count_tokens?a=1":                        "/anthropic/v1/messages/count_tokens?a=1",
		"/opencode/chat/completions":                                    "/openai/v1/chat/completions",
		"/opencode/responses":                                           "/openai/v1/responses",
		"/opencode/systemone":                                           "/systemone/v1/systemone",
		"/opencode/responses/compact?x=%2F..&y=;":                       "/openai/v1/responses/compact?x=%2F..&y=;",
		"/opencode/models/gemini-3.0-pro:streamGenerateContent?alt=sse": "/google/v1beta/models/gemini-3.0-pro:streamGenerateContent?alt=sse",
		"/opencode-go/v1/messages":                                      "/go/anthropic/v1/messages",
		"/opencode-go/chat/completions":                                 "/go/openai/v1/chat/completions",
		"/opencode-go/responses":                                        "/go/openai/v1/responses",
		"/opencode-go/models/g:countTokens":                             "/go/google/v1beta/models/g:countTokens",
	} {
		e.keys.Default.Provider = aikeys.OpenCode
		if strings.HasPrefix(path, "/opencode-go/") {
			e.keys.Default.Provider = aikeys.OpenCodeGo
		}
		for _, header := range []string{"Authorization", "x-api-key", "x-goog-api-key"} {
			value, wantValue := token, realKey
			if header == "Authorization" {
				value, wantValue = "Bearer "+token, "Bearer "+realKey
			}
			got = nil
			status, answer := send(t, base, "POST", path, header, value, "X-Copy", "t="+token, "X-Other", "kept",
				"Proxy-Authorization", "Basic x", "Connection", "X-Hop", "X-Hop", "1")
			if status != 200 || got == nil {
				t.Fatalf("%s: %d %s", path, status, answer)
			}
			if got.URL.RequestURI() != "/inference"+want || got.Method != "POST" {
				t.Errorf("%s: went to %s %s", path, got.Method, got.URL.RequestURI())
			}
			if got.Header.Get(header) != wantValue || got.Header.Get("X-Other") != "kept" || got.Host != e.upstream.Host {
				t.Errorf("%s %s: headers %v", path, header, got.Header)
			}
			for name, v := range got.Header {
				if strings.Contains(v[0], token) || strings.HasPrefix(name, "Proxy-") || name == "X-Hop" {
					t.Errorf("%s: kept %s", path, name)
				}
			}
			if strings.Contains(answer, realKey) {
				t.Errorf("key in response: %s", answer)
			}
		}
	}

	for target, want := range map[string]int{
		"/":                                       404,
		"/opencode":                               404,
		"/opencode/v1/models":                     404,
		"/opencode/v1/messagesx":                  404,
		"/opencode/chat/completions/x":            404,
		"/opencode/responses/resp_1":              404,
		"/opencode/responses/resp_1/cancel":       404,
		"/opencode/responses/input_tokens":        404,
		"/opencode/v1/messages/batches":           404,
		"/opencode/v1/messages/batches/b_1":       404,
		"/opencode/models/g:batchGenerateContent": 404,
		"/opencode/models/g:delete":               404,
		"/opencodex/responses":                    404,
		"/openai/v1/responses":                    404,
		"/opencode/responses/../../keys":          404,
		"/opencode/responses/./x":                 404,
		"/opencode/responses/%2e%2e/x":            404,
		"/opencode/responses/..%2f..%2fx":         404,
		"/opencode/responses/%252e%252e":          404,
		"/opencode/responses/..%5cx":              404,
		"/opencode/responses/..;/x":               404,
		"/opencode/responses/..\\x":               404,
		"/opencode/models/../x:y":                 404,
		"/opencode/models/a/b:generate":           404,
		"http://evil.example/opencode/responses":  404,
		"/opencode/responses?key=" + token:        400,
		"/opencode/responses?a=1&%6bey=x":         400,
		"/opencode/responses?a=1;KEY=x":           400,
	} {
		got = nil
		if status, _ := send(t, base, "POST", target, "x-api-key", token); status != want || got != nil {
			t.Errorf("%s: %d, forwarded %v", target, status, got != nil)
		}
	}

	for _, method := range []string{"GET", "DELETE", "PUT", "PATCH", "HEAD", "OPTIONS"} {
		for _, path := range []string{"/opencode/responses", "/opencode/v1/messages"} {
			got = nil
			if status, _ := send(t, base, method, path, "x-api-key", token); status != 404 || got != nil {
				t.Errorf("%s %s: %d", method, path, status)
			}
		}
	}

	for name, header := range map[string][]string{
		"none":             nil,
		"wrong":            {"x-api-key", token + "0"},
		"basic":            {"Authorization", "Basic " + token},
		"other header":     {"X-Token", token},
		"real key instead": {"x-api-key", realKey},
	} {
		got = nil
		if status, _ := send(t, base, "POST", "/opencode/responses", header...); status != 401 || got != nil {
			t.Errorf("%s: %d", name, status)
		}
	}
	for _, id := range []string{"legal", "gone"} { // someone else's address, and no container
		got = nil
		if status, _ := send(t, base, "POST", "/opencode/responses", "x-api-key", secret.LLMToken(id)); status != 403 || got != nil {
			t.Errorf("%s: %d", id, status)
		}
	}
	if status, answer := send(t, base, "GET", "/healthz"); status != 200 || !strings.Contains(answer, "ok") {
		t.Errorf("healthz %d %q", status, answer)
	}

	l := logs.String()
	for _, secretText := range []string{realKey, token, "count_tokens", "gemini", "compact", "alt=sse"} {
		if strings.Contains(l, secretText) {
			t.Errorf("log contains %q", secretText)
		}
	}
	if !strings.Contains(l, "instance=it") || !strings.Contains(l, "wrong address") {
		t.Errorf("log: %s", l)
	}
}

// Docker's DNS gives no answer: still refused, but not as if the token were stolen.
func TestAIWithoutDNS(t *testing.T) {
	logs := captureLogs(t)
	e, f := setup(t, realKey, "test", nil)
	h := e.ai()
	for name, lookup := range map[string]lookupFunc{
		"fails": func(context.Context, string) ([]netip.Addr, error) {
			return nil, &net.DNSError{Err: "server misbehaving", IsTemporary: true}
		},
		"hangs": func(ctx context.Context, _ string) ([]netip.Addr, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	} {
		e.lookup = lookup
		synctest.Test(t, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/opencode/responses", strings.NewReader(`{"model":"m"}`))
			r.RemoteAddr = "127.0.0.1:5000"
			r.Header.Set("x-api-key", secret.LLMToken("it"))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 503 || !strings.Contains(w.Body.String(), "try again") || len(f.dialed) != 0 {
				t.Errorf("%s: %d %s, dialed %v", name, w.Code, w.Body, f.dialed)
			}
		})
	}
	if strings.Contains(logs.String(), "wrong address") {
		t.Error(logs)
	}
}

func TestAIWithoutKey(t *testing.T) {
	captureLogs(t)
	e, f := setup(t, "", "test", nil)
	status, answer := send(t, aiServer(t, e), "POST", "/opencode/responses", "x-api-key", secret.LLMToken("it"))
	if status != 503 || !strings.Contains(answer, "no company AI key") || len(f.dialed) != 0 {
		t.Fatal(status, answer)
	}
}

func TestAIKeyPerInstance(t *testing.T) {
	logs := captureLogs(t)
	var got string
	e, f := setup(t, realKey, "test", func(w http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") })
	base := aiServer(t, e)
	ask := func(path string, want int, key string) {
		t.Helper()
		got = ""
		status, answer := send(t, base, "POST", path, "Authorization", "Bearer "+secret.LLMToken("it"))
		if status != want || got != key {
			t.Fatalf("%s: %d %q %s", path, status, got, answer)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.keys.Set("team", aikeys.Key{Provider: aikeys.OpenCode, Secret: "team-secret"}))
	must(e.keys.Set("lab", aikeys.Key{Provider: aikeys.OpenCodeGo, Secret: "lab-secret"}))
	must(e.keys.Assign("legal", "lab"))
	ask("/opencode/responses", 200, "Bearer "+realKey)
	must(e.keys.Assign("it", "team"))
	ask("/opencode/responses", 200, "Bearer team-secret")
	ask("/opencode-go/responses", 503, "")
	must(e.keys.Assign("it", "lab"))
	ask("/opencode-go/responses", 200, "Bearer lab-secret")
	ask("/opencode/responses", 503, "")
	// Anthropic has an address of its own, which is dialled like any public one.
	must(e.keys.Set("claude", aikeys.Key{Provider: aikeys.Anthropic, Secret: "claude-secret"}))
	must(e.keys.Assign("it", "claude"))
	ask("/opencode/responses", 503, "")
	ask("/anthropic/v1/organizations", 404, "")
	f.names["api.anthropic.com"] = []string{"10.0.0.1"}
	ask("/anthropic/v1/messages", 403, "")
	must(e.keys.Assign("it", aikeys.None))
	ask("/opencode/responses", 503, "")
	if l := logs.String(); !strings.Contains(l, "key=team") || strings.Contains(l, "-secret") {
		t.Error(l)
	}
}

// A gateway key goes to the one gateway address, on its passthrough routes, and only there.
func TestAIGateway(t *testing.T) {
	logs := captureLogs(t)
	var got *http.Request
	e, f := setup(t, realKey, "", func(w http.ResponseWriter, r *http.Request) { got = r })
	base, token := aiServer(t, e), secret.LLMToken("it")
	if err := errors.Join(e.keys.Set("legal", aikeys.Key{Provider: aikeys.Gateway, Secret: "sk-bf-virtual", Use: []string{"openai", "anthropic", "google", "office/m"}}), e.keys.Assign("it", "legal")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/gateway/anthropic/v1/messages?beta=true":                 "/anthropic_passthrough/v1/messages?beta=true",
		"/gateway/anthropic/v1/messages/count_tokens":              "/anthropic_passthrough/v1/messages/count_tokens",
		"/gateway/openai/chat/completions":                         "/openai_passthrough/v1/chat/completions",
		"/gateway/openai/responses":                                "/openai_passthrough/v1/responses",
		"/gateway/google/models/g-1:streamGenerateContent?alt=sse": "/genai_passthrough/v1beta/models/g-1:streamGenerateContent?alt=sse",
	} {
		got, f.dialed = nil, nil
		extra := []string{"x-api-key", token, "x-bf-vk", "sk-bf-other", "x-bf-direct-key", "1"}
		custom := strings.HasSuffix(path, "openai/chat/completions")
		if custom {
			extra = append(extra, "x-model-provider", "office")
		}
		status, answer := send(t, base, "POST", path, extra...)
		if status != 200 || got == nil || got.URL.RequestURI() != want || got.Host != "agentruntime-gateway:8080" {
			t.Fatalf("%s: %d %s %+v", path, status, answer, got)
		}
		if got.Header.Get("X-Api-Key") != "sk-bf-virtual" || custom != (got.Header.Get("X-Model-Provider") == "office") || got.Header.Get("X-Bf-Vk") != "" || got.Header.Get("X-Bf-Direct-Key") != "" {
			t.Errorf("%s: %v", path, got.Header)
		}
		if len(f.dialed) > 1 || len(f.dialed) == 1 && f.dialed[0] != "agentruntime-gateway:8080" {
			t.Errorf("dialed %v", f.dialed)
		}
	}
	got = nil
	for _, path := range []string{
		"/gateway", "/gateway/v1/messages", "/gateway/anthropic/v1/organizations", "/gateway/anthropic/v1/messages/batches",
		"/gateway/openai/files", "/gateway/openai/responses/resp_1", "/gateway/google/models/g:batchGenerateContent",
		"/gateway/api/governance/virtual-keys", "/gateway/openai/responses/../files",
	} {
		if status, _ := send(t, base, "POST", path, "x-api-key", token); status != 404 || got != nil {
			t.Errorf("%s: %d", path, status)
		}
	}
	if status, _ := send(t, base, "GET", "/gateway/openai/responses", "x-api-key", token, "Upgrade", "websocket"); status != 404 || got != nil {
		t.Error("a WebSocket got through", status)
	}
	// The gateway's private address is still closed to the general proxy, and another key's provider to this one.
	if status, _ := send(t, base, "POST", "/opencode/responses", "x-api-key", token); status != 503 || got != nil {
		t.Error(status)
	}
	f.names["agentruntime-gateway"] = []string{"172.20.0.5"}
	client, _ := proxyClient(t, e)
	res, err := client.Get("http://agentruntime-gateway/")
	if err != nil || res.StatusCode != 403 {
		t.Error("the proxy reached the gateway", err)
	}
	if strings.Contains(logs.String(), "sk-bf-") {
		t.Error("the log shows a key")
	}
}

// Without the override the AI client goes through the address check like everyone else.
func TestAIDialsPublicOnly(t *testing.T) {
	captureLogs(t)
	e, f := setup(t, realKey, "", nil)
	f.names["opencode.ai"] = []string{"10.0.0.1"}
	status, answer := send(t, aiServer(t, e), "POST", "/opencode/responses", "x-api-key", secret.LLMToken("it"))
	if status != 403 || len(f.dialed) != 0 || strings.Contains(answer, realKey) {
		t.Fatal(status, answer, f.dialed)
	}
	if e.upstream.String() != defaultUpstream {
		t.Fatal(e.upstream)
	}
}

func TestAIRedirectIsNotFollowed(t *testing.T) {
	captureLogs(t)
	calls := 0
	e, _ := setup(t, realKey, "test", func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Redirect(w, r, "http://evil.example/", http.StatusTemporaryRedirect)
	})
	status, _ := send(t, aiServer(t, e), "POST", "/opencode/responses", "x-api-key", secret.LLMToken("it"))
	if status != 307 || calls != 1 {
		t.Fatal(status, calls)
	}
}

// Both directions must arrive piece by piece, on both ports.
func TestStreaming(t *testing.T) {
	captureLogs(t)
	upstream := func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		rc.EnableFullDuplex()
		in := bufio.NewReader(r.Body)
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			io.WriteString(w, "echo "+line)
			rc.Flush()
		}
	}
	e, _ := setup(t, realKey, "test", upstream)
	proxied, _ := proxyClient(t, e)
	for name, c := range map[string]struct {
		client *http.Client
		url    string
	}{
		"ai":    {http.DefaultClient, aiServer(t, e) + "/opencode/chat/completions"},
		"proxy": {proxied, "http://example.com/"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		body, write := io.Pipe()
		req, _ := http.NewRequestWithContext(ctx, "POST", c.url, body)
		req.Header.Set("x-api-key", secret.LLMToken("it"))
		go io.WriteString(write, "one\n")
		res, err := c.client.Do(req)
		if err != nil {
			t.Fatal(name, err)
		}
		out := bufio.NewReader(res.Body)
		for i, next := range []string{"two\n", ""} {
			line, err := out.ReadString('\n')
			if want := []string{"echo one\n", "echo two\n"}[i]; line != want || err != nil {
				t.Fatalf("%s: %q %v", name, line, err)
			}
			if next != "" {
				io.WriteString(write, next)
			}
		}
		write.Close()
		res.Body.Close()
	}
}

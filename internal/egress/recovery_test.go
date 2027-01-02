package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

// pipes is a listener for connections in memory, as the fake clock of synctest needs.
type pipes chan net.Conn

func (p pipes) Accept() (net.Conn, error) {
	c, ok := <-p
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (p pipes) Close() error   { return nil }
func (p pipes) Addr() net.Addr { return &net.TCPAddr{} }

// line is a connection that a firewall can drop: then it stays open and carries nothing.
type line struct {
	net.Conn
	dropped atomic.Bool
}

func (l *line) Write(p []byte) (int, error) {
	if l.dropped.Load() {
		return len(p), nil
	}
	return l.Conn.Write(p)
}

func (l *line) Read(p []byte) (int, error) {
	for {
		if n, err := l.Conn.Read(p); err != nil || !l.dropped.Load() {
			return n, err
		}
	}
}

// Everyone's requests share one HTTP/2 connection to the provider, also in a tunnel of the company proxy.
func TestDroppedProviderConnection(t *testing.T) {
	for name, proxy := range map[string]*url.URL{"direct": nil, "company proxy": {Scheme: "http", Host: "proxy.test:8080"}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				up := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/think" {
						time.Sleep(10 * time.Minute)
						w.(http.Flusher).Flush()
						time.Sleep(10 * time.Minute)
					}
					io.WriteString(w, r.Proto)
				}))
				up.EnableHTTP2 = true
				up.Client() // starts it
				accept := make(pipes)
				go up.Config.Serve(tls.NewListener(accept, up.TLS))
				defer close(accept)

				var lines []*line
				connect := func(context.Context, string, string) (net.Conn, error) {
					near, far := net.Pipe()
					lines = append(lines, &line{Conn: near})
					go func() {
						if proxy != nil {
							if r, err := http.ReadRequest(bufio.NewReader(far)); err != nil || r.Method != http.MethodConnect {
								t.Error("not a tunnel", r, err)
							}
							io.WriteString(far, "HTTP/1.1 200 OK\r\n\r\n")
						}
						accept <- far
					}()
					return lines[len(lines)-1], nil
				}
				direct, raw := dialFunc(connect), dialFunc(nil)
				if proxy != nil {
					direct, raw = nil, connect
				}
				e := &egress{raw: raw, parent: func(*http.Request) (*url.URL, error) { return proxy, nil }}
				tr := e.transport(direct, nil).(*roundTripper)
				for _, each := range []*http.Transport{tr.direct, tr.via} {
					each.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
					defer each.CloseIdleConnections()
				}
				ask := func(path string, wait time.Duration) (string, error) {
					ctx, cancel := context.WithTimeout(t.Context(), wait)
					defer cancel()
					r, _ := http.NewRequestWithContext(ctx, "POST", "https://provider.test"+path, strings.NewReader("{}"))
					res, err := tr.RoundTrip(r)
					if err != nil {
						return "", err
					}
					defer res.Body.Close()
					b, err := io.ReadAll(res.Body)
					return string(b), err
				}

				if got, err := ask("/think", time.Hour); got != "HTTP/2.0" || err != nil || len(lines) != 1 {
					t.Fatalf("a long silent answer: %q %v, %d connections", got, err, len(lines))
				}
				lines[0].dropped.Store(true)
				began := time.Now()
				if got, err := ask("/", time.Hour); err == nil || time.Since(began) > 30*time.Second {
					t.Errorf("on the dropped connection: %q %v after %v", got, err, time.Since(began))
				}
				if got, err := ask("/", time.Second); got != "HTTP/2.0" || err != nil || len(lines) != 2 {
					t.Errorf("after it: %q %v, %d connections", got, err, len(lines))
				}
			})
		})
	}
}

// The memory for checking a body is free while the answer goes on. One byte is somebody else's, to notice what is given
// back twice.
func TestBodyGivenBack(t *testing.T) {
	captureLogs(t)
	body := `{"model":"m","input":"` + strings.Repeat("x", 3<<20) + `"}`
	for _, http2 := range []bool{false, true} {
		var got string
		var proto int
		goOn := make(chan struct{})
		up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Query().Get("do") {
			case "hang": // without reading
				goOn <- struct{}{}
				<-goOn // over HTTP/1, the server does not notice that egress left
				return
			case "refuse":
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			b, _ := io.ReadAll(r.Body)
			got, proto = string(b), r.ProtoMajor
			w.(http.Flusher).Flush()
			if <-goOn; r.URL.Query().Get("do") == "break" {
				panic(http.ErrAbortHandler)
			}
			io.WriteString(w, "answer")
		}))
		up.EnableHTTP2 = http2
		up.StartTLS()
		defer up.Close()
		e, _ := setup(t, realKey, "", nil)
		e.held.Take("", 1)
		e.buffered.Take("it", 1)
		free := func() bool { return e.held.Used("") == 1 && e.buffered.Used("it") == 1 }
		// As in ai(), but with a transport that trusts the test server.
		tr := transport((&net.Dialer{}).DialContext)
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		defer tr.CloseIdleConnections()
		target, _ := url.Parse(up.URL)
		front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			done, ok := e.checkBody(w, r, slog.Default(), "it", aikeys.Key{})
			if !ok {
				return
			}
			defer done()
			(&httputil.ReverseProxy{Transport: tr, FlushInterval: -1,
				Rewrite:      func(p *httputil.ProxyRequest) { p.Out.URL.Scheme, p.Out.URL.Host = target.Scheme, target.Host },
				ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) },
			}).ServeHTTP(w, r)
		}))
		defer front.Close()
		ctx, leave := context.WithCancel(t.Context())
		defer leave()
		defer close(goOn) // the servers wait for their handlers, also when the test failed
		post := func(do string) (*http.Response, error) {
			r, _ := http.NewRequestWithContext(ctx, "POST", front.URL+"/opencode/responses?do="+do, strings.NewReader(body))
			return http.DefaultClient.Do(r)
		}

		for _, do := range []string{"", "break"} {
			res, err := post(do)
			if err != nil {
				t.Fatal(err)
			}
			eventually(t, "held while the answer goes on", free)
			if got != body || (proto == 2) != http2 {
				t.Errorf("HTTP/%d: the provider got %d bytes", proto, len(got))
			}
			goOn <- struct{}{}
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			if do == "" && (string(b) != "answer" || err != nil) || do == "break" && err == nil {
				t.Errorf("%q: %q %v", do, b, err)
			}
		}
		if res, err := post("refuse"); err != nil {
			t.Error(err)
		} else {
			res.Body.Close()
		}
		eventually(t, "held after an early refusal", free)
		go post("hang")
		<-goOn
		leave()
		eventually(t, "held after the client left", free)
		goOn <- struct{}{}
		front.Close() // waits for the handlers
		if !free() {
			t.Error("given back twice:", e.held.Used(""), e.buffered.Used("it"))
		}
	}
}

// A body is held as long as a transport may still read it, and can't be read once it is given back.
func TestBodyHeldUntilSent(t *testing.T) {
	captureLogs(t)
	e := &egress{}
	e.held.Max, e.buffered.Max = maxHeld, maxBuffered
	const body = `{"model":"m"}`
	check := func() (io.ReadCloser, func()) {
		r := httptest.NewRequest("POST", "/opencode/responses", strings.NewReader(body))
		done, ok := e.checkBody(httptest.NewRecorder(), r, slog.Default(), "it", aikeys.Key{})
		if !ok || e.held.Used("") == 0 {
			t.Fatal("not accepted or not counted")
		}
		return r.Body, done
	}

	b, done := check()
	b.Close() // as the HTTP/2 transport does before it takes another connection
	first := make([]byte, 5)
	if _, err := io.ReadFull(b, first); err != nil || e.held.Used("") == 0 {
		t.Fatal("not there for another connection:", err, e.held.Used(""))
	}
	rest, err := io.ReadAll(b)
	if string(first)+string(rest) != body || err != nil || e.held.Used("") != 0 {
		t.Errorf("%s%s %v, still held %d", first, rest, err, e.held.Used(""))
	}
	done()
	if n, err := b.Read(first); n != 0 || err == nil {
		t.Error("read after the end", n, err)
	}

	b, done = check()
	io.ReadFull(b, first)
	done()
	if n, err := b.Read(first); n != 0 || !errors.Is(err, http.ErrBodyReadAfterClose) || e.held.Used("") != 0 {
		t.Error("read after it was given back:", n, err, e.held.Used(""))
	}
}

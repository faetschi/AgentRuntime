// Package egress is the only way out of an instance: a filtering forward proxy and the AI key swap.
package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/limit"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	proxyAddr       = ":3128"
	aiAddr          = ":3129"
	defaultUpstream = "https://opencode.ai/inference"
	anthropicURL    = "https://api.anthropic.com"
	gatewayURL      = "http://agentruntime-gateway:8080" // the optional AI gateway, see deploy/docker-compose.yml
	tunnelIdle      = 30 * time.Minute
	nameFor         = time.Minute // how long a looked-up instance name is used for the log

	maxTunnels  = 256       // tunnels and proxied requests of one address; npm and pip open some dozens
	maxRequests = 64        // AI requests of one instance
	maxBuffered = 64 << 20  // bytes of AI request bodies of one instance held for checking
	maxHeld     = 256 << 20 // the same of all instances together; compose gives egress the memory for it
	maxConns    = 1024      // open connections of one address, also those that never send a request
	// 32 KB of tiny headers take 1.5 MB here, so maxTunnels of them 375 MB. Large sites send 6 KB.
	maxAnswerHeader = 32 << 10
)

type egress struct {
	secret   keys.Secret
	keys     aikeys.Store
	upstream *url.URL // OpenCode
	idle     time.Duration
	lookup   lookupFunc // the internet and Docker's DNS
	reverse  func(ctx context.Context, ip string) ([]string, error)
	dial     dialFunc // public addresses only
	aiDial   dialFunc // for OpenCode, which tests replace
	raw      dialFunc // unchecked: only for gatewayURL and the company proxy
	parent   parentFunc

	// What one instance may have at a time, so that it can't take the service from the others.
	tunnels, requests, buffered limit.Counter
	held                        limit.Counter // buffered, of all together under one name
	parsing                     sync.Mutex    // one body at a time, as this copies it

	namesMu sync.Mutex
	names   map[netip.Addr]name

	toGateway http.RoundTripper
	budgetsMu sync.Mutex
	budgets   map[string]budgetAnswer // by virtual key
}

type name struct {
	instance string
	until    time.Time
}

func newEgress(secret keys.Secret, aiKeys aikeys.Store, upstreamOverride string, lookup lookupFunc, dial dialFunc) (*egress, error) {
	e := &egress{
		secret: secret, keys: aiKeys, idle: tunnelIdle,
		lookup: lookup, reverse: net.DefaultResolver.LookupAddr,
		dial: publicDialer(lookup, dial), raw: dial, names: map[netip.Addr]name{},
		toGateway: transport(dial), budgets: map[string]budgetAnswer{},
		parent:   func(*http.Request) (*url.URL, error) { return nil, nil },
		tunnels:  limit.Counter{Max: maxTunnels},
		requests: limit.Counter{Max: maxRequests},
		buffered: limit.Counter{Max: maxBuffered},
		held:     limit.Counter{Max: maxHeld},
	}
	e.aiDial = e.dial
	raw := defaultUpstream
	if upstreamOverride != "" {
		raw, e.aiDial = upstreamOverride, dial
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("AGENTRUNTIME_OPENCODE_URL must be an http or https address")
	}
	e.upstream = u
	return e, nil
}

// Run serves the proxy and the AI route until ctx ends.
func Run(ctx context.Context) error {
	secret, err := keys.FromEnv()
	if err != nil {
		return err
	}
	d := &net.Dialer{Timeout: 10 * time.Second}
	provider, err := aikeys.FromPlan(os.Getenv("AGENTRUNTIME_OPENCODE_PLAN"))
	if err != nil {
		return err
	}
	company := aikeys.Key{Provider: provider, Secret: os.Getenv("OPENCODE_API_KEY")}
	e, err := newEgress(secret, aikeys.Store{Dir: aikeys.Dir, Default: company}, os.Getenv("AGENTRUNTIME_OPENCODE_URL"), lookupDNS, d.DialContext)
	if err != nil {
		return err
	}
	if e.parent, err = fromEnvironment(os.Getenv); err != nil {
		return err
	}
	servers := []*http.Server{server(proxyAddr, e.proxy()), server(aiAddr, e.ai())}
	failed := make(chan error, len(servers))
	for _, s := range servers {
		l, err := net.Listen("tcp", s.Addr)
		if err != nil {
			return err
		}
		go func() { failed <- s.Serve(&limit.Listener{Listener: l, Conns: limit.Counter{Max: maxConns}}) }()
	}
	slog.Info("egress listening", "proxy", proxyAddr, "ai", aiAddr, "companyKey", company.Secret != "", "companyProxy", os.Getenv("HTTPS_PROXY") != "")
	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	// Tunnels are hijacked, so they are not waited for: they end with the process.
	stop, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for _, s := range servers {
		if s.Shutdown(stop) != nil {
			s.Close()
		}
	}
	return err
}

func server(addr string, h http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
}

func transport(dial dialFunc) *http.Transport {
	return &http.Transport{
		DialContext:         dial,
		ForceAttemptHTTP2:   true,
		DisableCompression:  true, // or the transport would change Accept-Encoding and the body
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConns:        100, // an instance chooses the hosts, so a limit per host is not enough

		MaxResponseHeaderBytes: maxAnswerHeader,
		// All instances share one HTTP/2 connection to a provider. Without pings, one that a firewall dropped silently
		// hangs until the kernel gives up after 15 minutes. The provider answers pings also while the AI thinks.
		HTTP2: &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 15 * time.Second},
	}
}

func stripProxyHeaders(h http.Header) {
	for name := range h {
		if strings.HasPrefix(name, "Proxy-") {
			delete(h, name)
		}
	}
}

// fail answers a request that could not be forwarded. The error itself is not logged: it may quote the address.
func fail(w http.ResponseWriter, log *slog.Logger, err error) {
	var no refused
	if errors.As(err, &no) {
		log.Warn("refused", "allowed", false, "reason", string(no))
		if no == unresolved || no == notPublic {
			no = "the name does not lead to a public address"
		}
		http.Error(w, "egress: "+string(no), http.StatusForbidden)
		return
	}
	log.Warn("failed", "allowed", true, "reason", "upstream unreachable")
	http.Error(w, "egress: upstream unreachable", http.StatusBadGateway)
}

// Proxy, port 3128.

type logKey struct{}

func (e *egress) proxy() http.Handler {
	check := func(ctx context.Context, hostport string) error { return checkName(ctx, e.lookup, hostport) }
	forward := &httputil.ReverseProxy{
		Transport:     e.transport(e.dial, check),
		FlushInterval: -1,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			r.Out.Header.Del("Connection")
			r.Out.Header.Del("Upgrade")
			stripProxyHeaders(r.Out.Header)
		},
		ModifyResponse: func(res *http.Response) error {
			stripProxyHeaders(res.Header)
			res.Request.Context().Value(logKey{}).(*slog.Logger).Info("forwarded", "allowed", true)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			fail(w, r.Context().Value(logKey{}).(*slog.Logger), err)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log := slog.With("instance", e.instanceAt(r), "client", clientIP(r).String(), "host", r.URL.Host)
		from := clientIP(r).String()
		if !e.tunnels.Take(from, 1) {
			log.Warn("refused", "allowed", false, "reason", "too many connections at once")
			http.Error(w, "egress: too many connections at once", http.StatusTooManyRequests)
			return
		}
		defer e.tunnels.Give(from, 1)
		if r.Method == http.MethodConnect {
			e.tunnel(w, r, log)
			return
		}
		if r.URL.Scheme != "http" || r.URL.Host == "" {
			log.Warn("refused", "allowed", false, "reason", "not a proxy request")
			http.Error(w, "egress: not a proxy request", http.StatusBadRequest)
			return
		}
		_ = http.NewResponseController(w).EnableFullDuplex()
		forward.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), logKey{}, log)))
	})
}

func (e *egress) tunnel(w http.ResponseWriter, r *http.Request, log *slog.Logger) {
	up, err := e.dialTunnel(r.Context(), r.URL.Host)
	if err != nil {
		fail(w, log, err)
		return
	}
	defer up.Close()
	down, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		log.Error("cannot take over the connection", "allowed", false)
		return
	}
	defer down.Close()
	if _, err := io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	log.Info("tunnel", "allowed", true)

	idle := time.AfterFunc(e.idle, func() { down.Close(); up.Close() })
	defer idle.Stop()
	done := make(chan struct{})
	pipe := func(dst net.Conn, src io.Reader) {
		_, err := io.Copy(dst, activity{src, func() { idle.Reset(e.idle) }})
		if half, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
			half.CloseWrite()
		} else {
			down.Close()
			up.Close()
		}
	}
	go func() {
		defer close(done)
		pipe(up, buf.Reader) // may already hold bytes sent right after CONNECT
	}()
	pipe(down, up)
	<-done
}

type activity struct {
	r     io.Reader
	touch func()
}

func (a activity) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.touch()
	}
	return n, err
}

func clientIP(r *http.Request) netip.Addr {
	ap, _ := netip.ParseAddrPort(r.RemoteAddr)
	return ap.Addr().Unmap()
}

// instanceAt names the calling instance for the log only; Docker answers reverse lookups with "<container>.<network>.".
func (e *egress) instanceAt(r *http.Request) string {
	addr := clientIP(r)
	e.namesMu.Lock()
	known, ok := e.names[addr]
	e.namesMu.Unlock()
	if ok && time.Now().Before(known.until) {
		return known.instance
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	instance := e.reverseName(ctx, addr)
	e.namesMu.Lock()
	e.names[addr] = name{instance, time.Now().Add(nameFor)}
	e.namesMu.Unlock()
	return instance
}

func (e *egress) reverseName(ctx context.Context, addr netip.Addr) string {
	names, _ := e.reverse(ctx, addr.String())
	for _, n := range names {
		label, _, _ := strings.Cut(n, ".")
		if id, ok := strings.CutPrefix(label, managerapi.ContainerName("")); ok && keys.ValidInstanceID(id) {
			return id
		}
	}
	return ""
}

// AI, port 3129.

// Exact paths only, and only POST: nothing lists, reads, cancels or deletes what others stored under the same key.
var (
	googlePath = regexp.MustCompile(`^/models/[^/:]+:(generateContent|streamGenerateContent|countTokens)$`)
	// Through the gateway, only what it counts into budgets: no batches, no stored answers of other teams.
	gatewayPath   = regexp.MustCompile(`^(anthropic/v1/messages(/count_tokens)?|openai/(chat/completions|responses(/compact)?)|google/models/[^/:]+:(generateContent|streamGenerateContent|countTokens))$`)
	gatewayRoutes = map[string]string{"anthropic": "/anthropic_passthrough", "openai": "/openai_passthrough/v1", "google": "/genai_passthrough/v1beta"}
)

// route splits a request path into the provider and the path below that provider's address.
func route(path string) (provider, target string, ok bool) {
	provider, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	rest = "/" + rest
	messages := rest == "/v1/messages" || rest == "/v1/messages/count_tokens"
	prefix := ""
	switch provider {
	case aikeys.Gateway:
		api, below, _ := strings.Cut(rest[1:], "/")
		return provider, gatewayRoutes[api] + "/" + below, gatewayPath.MatchString(rest[1:])
	case aikeys.Anthropic:
		return provider, rest, messages
	case aikeys.OpenCode:
	case aikeys.OpenCodeGo:
		prefix = "/go"
	default:
		return "", "", false
	}
	switch {
	case messages:
		return provider, prefix + "/anthropic" + rest, true
	case rest == "/chat/completions" || rest == "/responses" || rest == "/responses/compact":
		return provider, prefix + "/openai/v1" + rest, true
	case rest == "/systemone": // classifier models
		return provider, prefix + "/systemone/v1" + rest, true
	case googlePath.MatchString(rest):
		return provider, prefix + "/google/v1beta" + rest, true
	}
	return "", "", false
}

// safePath refuses everything an upstream could read as leaving the allowed path.
func safePath(escaped string) bool {
	if strings.ContainsAny(escaped, `%\;`) {
		return false
	}
	for _, seg := range strings.Split(escaped, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func queryHasKey(raw string) bool {
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == '&' || r == ';' }) {
		name, _, _ := strings.Cut(part, "=")
		if n, err := url.QueryUnescape(name); err != nil || strings.EqualFold(n, "key") {
			return true
		}
	}
	return false
}

// callerToken finds the instance token and the header it came in.
func (e *egress) callerToken(h http.Header) (header, token, instance string, ok bool) {
	for _, name := range []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key"} {
		v := h.Get(name)
		if name == "Authorization" {
			scheme, rest, _ := strings.Cut(v, " ")
			if !strings.EqualFold(scheme, "Bearer") {
				continue
			}
			v = rest
		}
		if id, ok := e.secret.VerifyLLMToken(v); ok {
			return name, v, id, true
		}
	}
	return "", "", "", false
}

// isContainer reports whether addr is the address Docker's DNS gives for the instance's container. It fails only when
// DNS gives no answer; "no such name" is an answer.
func (e *egress) isContainer(ctx context.Context, instance string, addr netip.Addr) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := e.lookup(ctx, managerapi.ContainerName(instance))
	if no, ok := errors.AsType[*net.DNSError](err); ok && no.IsNotFound {
		return false, nil
	}
	return slices.ContainsFunc(addrs, func(a netip.Addr) bool { return a.Unmap() == addr }), err
}

func (e *egress) ai() http.Handler {
	openCode, direct := e.transport(e.aiDial, nil), e.transport(e.dial, nil)
	gateway, err := url.Parse(gatewayURL)
	if err != nil {
		panic(err)
	}
	anthropic, err := url.Parse(anthropicURL)
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
			fmt.Fprintln(w, "ok")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/_agentruntime/") {
			e.admin(w, r)
			return
		}
		log := slog.With("client", clientIP(r).String())
		deny := func(status int, reason string) {
			log.Warn("refused", "allowed", false, "reason", reason)
			http.Error(w, "egress: "+reason, status)
		}
		var provider, target string
		var known bool
		if safePath(r.URL.EscapedPath()) {
			provider, target, known = route(r.URL.Path)
		}
		// Over a WebSocket, requests would pass the gateway's budgets uncounted.
		if !known || r.Method != http.MethodPost || r.URL.IsAbs() || provider == aikeys.Gateway && r.Header.Get("Upgrade") != "" {
			deny(http.StatusNotFound, "no such AI route")
			return
		}
		header, token, instance, ok := e.callerToken(r.Header)
		if !ok {
			deny(http.StatusUnauthorized, "missing or wrong token")
			return
		}
		log = log.With("instance", instance)
		switch ok, err := e.isContainer(r.Context(), instance, clientIP(r)); {
		case err != nil:
			deny(http.StatusServiceUnavailable, "the instance's address cannot be looked up right now, try again")
			return
		case !ok:
			deny(http.StatusForbidden, "token used from the wrong address")
			return
		}
		if queryHasKey(r.URL.RawQuery) {
			deny(http.StatusBadRequest, "a key in the query is not accepted, send it in a header")
			return
		}
		name, key, ok, err := e.keys.For(instance)
		switch {
		case err != nil:
			log.Error("reading the AI keys", "error", err)
			deny(http.StatusServiceUnavailable, "the AI keys cannot be read")
			return
		case !ok:
			deny(http.StatusServiceUnavailable, "this instance has no company AI key")
			return
		case key.Provider != provider:
			deny(http.StatusServiceUnavailable, "this instance's AI key changed to another provider: stop and open the instance again")
			return
		}
		if !e.requests.Take(instance, 1) {
			deny(http.StatusTooManyRequests, "too many AI requests at once")
			return
		}
		defer e.requests.Give(instance, 1)
		done, ok := e.checkBody(w, r, log, instance, key)
		if !ok {
			return
		}
		defer done()
		upstream, tr := e.upstream, openCode
		switch provider {
		case aikeys.Anthropic:
			upstream, tr = anthropic, direct
		case aikeys.Gateway:
			upstream, tr = gateway, e.toGateway
		}
		log = log.With("key", name, "host", upstream.Host)
		forward := &httputil.ReverseProxy{
			Transport:     tr,
			FlushInterval: -1,
			Rewrite: func(p *httputil.ProxyRequest) {
				out := p.Out
				out.URL.Scheme, out.URL.Host = upstream.Scheme, upstream.Host
				out.URL.Path, out.URL.RawPath = strings.TrimRight(upstream.Path, "/")+target, ""
				out.URL.RawQuery = p.In.URL.RawQuery
				out.Host = upstream.Host
				stripProxyHeaders(out.Header)
				for name, values := range out.Header {
					if provider == aikeys.Gateway && strings.HasPrefix(name, "X-Bf-") { // the gateway's own controls
						delete(out.Header, name)
					} else if strings.Contains(strings.Join(values, "\n"), token) {
						delete(out.Header, name)
					}
				}
				value := key.Secret
				if header == "Authorization" {
					value = "Bearer " + key.Secret
				}
				out.Header.Set(header, value)
			},
			ModifyResponse: func(res *http.Response) error {
				log.Info("forwarded", "allowed", true, "status", res.StatusCode)
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) { fail(w, log, err) },
		}
		_ = http.NewResponseController(w).EnableFullDuplex()
		forward.ServeHTTP(w, r)
	})
}

// Package edge is the public service: the portal and the proxy in front of the instances.
package edge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/limit"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// manager is the part of managerapi.Client that edge uses.
type manager interface {
	Ensure(ctx context.Context, id string) (managerapi.Status, error)
	Ready(ctx context.Context, id string) (managerapi.Status, error)
	Status(ctx context.Context, id string) (managerapi.Status, error)
	StatusWithWorkers(ctx context.Context, id string) (managerapi.Status, error)
	Stop(ctx context.Context, id string) (managerapi.Status, error)
	Backup(ctx context.Context, id string) (managerapi.BackupFile, error)
	Remove(ctx context.Context, id string) error
	Limits(ctx context.Context) (managerapi.Limits, error)
	Usage(ctx context.Context, ids ...string) (map[string]managerapi.Usage, error)
	UsageStill(ctx context.Context, id string) (managerapi.Usage, error)
	List(ctx context.Context) (map[string]managerapi.Status, error)
	Health(ctx context.Context) (map[string]managerapi.Health, error)
}

type config struct {
	secret   keys.Secret
	host     string // public host of the portal, with the port unless it is 443
	idle     time.Duration
	store    *store.Store
	manager  manager
	keyStore keyAdmin
	backend  func(id string) string // base URL of an instance
	front    string                 // host name of the only client the portal answers; "" answers anyone
	euros    float64                // what a US dollar is, to show budgets in euros; 0 shows dollars

	company      companySettings
	localOff     bool          // no password logins
	recheckEvery time.Duration // how often company sessions are checked; only tests change it
}

// maxConns is how many connections one address may have open. Only the reverse proxy, which brings everyone, may have
// more: an instance has no need for any.
const maxConns = 16

type edge struct {
	config
	portal  http.Handler
	frontAt atomic.Pointer[[]netip.Addr] // where front was last found
	client  *http.Client                 // for sync
	sso     *company                     // nil without company login

	mu        sync.Mutex // guards instances, starts and each instance's conns and active
	instances map[string]*instance
	starts    map[string]*start
	startWait time.Duration // how long a request waits for a start before it shows the starting page
	startHold time.Duration // how long that page's reload waits
	retry     time.Duration // between asking for a manager that isn't there
	throttle  throttle
	clients   clients
	hashing   chan struct{} // bounds concurrent password checks
	jobs      jobs
	disk      diskSizes
}

func Run(ctx context.Context) error {
	secret, err := keys.FromEnv()
	if err != nil {
		return err
	}
	host := strings.ToLower(os.Getenv("AGENTRUNTIME_DOMAIN"))
	if host == "" {
		return errors.New("AGENTRUNTIME_DOMAIN is not set")
	}
	if port := cmp.Or(os.Getenv("AGENTRUNTIME_HTTPS_PORT"), "443"); port != "443" {
		host = net.JoinHostPort(host, port)
	}
	idle, err := time.ParseDuration(cmp.Or(os.Getenv("AGENTRUNTIME_IDLE_TIMEOUT"), "15m"))
	if err != nil || idle <= 0 {
		return errors.New("AGENTRUNTIME_IDLE_TIMEOUT must be a positive duration such as 15m")
	}
	settings, localOff, err := loginSettings(os.Getenv)
	if err != nil {
		return err
	}
	euros, err := eurosPerDollar(os.Getenv("AGENTRUNTIME_EUR_PER_USD"))
	if err != nil {
		return err
	}
	db, err := store.Open(cmp.Or(os.Getenv("AGENTRUNTIME_DB"), "/data/agentruntime.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	// Sessions that these settings no longer allow, or whose tokens belong to another provider, end now.
	if err := db.EndStaleSessions(settings.issuer, localOff); err != nil {
		return err
	}

	api := &managerapi.Client{
		BaseURL: cmp.Or(os.Getenv("AGENTRUNTIME_MANAGER_URL"), "http://manager:8081"),
		Token:   secret.Manager(),
	}
	e := newEdge(config{
		secret: secret, host: host, idle: idle, store: db, front: "caddy", euros: euros,
		company: settings, localOff: localOff, recheckEvery: 15 * time.Minute,
		manager:  api,
		keyStore: aikeys.Client{BaseURL: "http://" + managerapi.EgressAdminAlias + ":3129", Token: secret.KeyAdmin()},
		backend: func(id string) string {
			return fmt.Sprintf("http://%s:%d", managerapi.ContainerName(id), managerapi.InstancePort)
		},
	})
	// Before the database closes, like the check below.
	defer func() {
		e.jobs.stop()
		e.jobs.wg.Wait()
	}()
	if err := e.resumeJobs(); err != nil {
		return err
	}
	server := e.server()
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	background, cancel := context.WithCancel(ctx)
	go func() {
		e.findFront(background)
		tick(background, time.Second, func() { e.findFront(background) })
	}()
	go askInstances(background, api, e.backend, askTransport)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		e.watch(background, 500*time.Millisecond)
	}()
	// Before the database closes: a check in progress has a token to save.
	defer func() {
		cancel()
		<-watched
	}()

	failed := make(chan error, 1)
	go func() { failed <- server.Serve(e.limited(listener)) }()
	slog.Info("edge listening", "address", server.Addr, "portal", "https://"+host)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	timeout, done := context.WithTimeout(context.Background(), 8*time.Second)
	defer done()
	err = server.Shutdown(timeout)
	e.closeAll() // Shutdown leaves upgraded connections alone
	if errors.Is(err, context.DeadlineExceeded) {
		return server.Close()
	}
	return err
}

func (e *edge) server() *http.Server {
	// No read or write timeouts: uploads and streams run as long as they need.
	return &http.Server{Addr: ":8080", Handler: e, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
}

func (e *edge) limited(l net.Listener) net.Listener {
	return &limit.Listener{Listener: l, Conns: limit.Counter{Max: maxConns}, Exempt: func(from netip.Addr) bool {
		at := e.frontAt.Load()
		return at != nil && slices.Contains(*at, from)
	}}
}

// findFront keeps the reverse proxy's address at hand for limited: a lookup for each connection would let a flood of
// them hold up everyone's. The last known one stays while the name can't be looked up.
func (e *edge) findFront(ctx context.Context) {
	all, err := net.DefaultResolver.LookupNetIP(ctx, "ip", e.front)
	if err != nil {
		return
	}
	for i := range all {
		all[i] = all[i].Unmap()
	}
	e.frontAt.Store(&all)
}

// fromProxy reports whether the request comes from the reverse proxy, whose X-Forwarded-For can then be believed.
// The name is looked up each time: the proxy's address changes when its container is recreated.
func (e *edge) fromProxy(r *http.Request) bool {
	if e.front == "" {
		return true
	}
	from, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	all, err := net.DefaultResolver.LookupNetIP(r.Context(), "ip", e.front)
	if err != nil {
		slog.Error("looking up the reverse proxy", "name", e.front, "error", err)
	}
	return slices.ContainsFunc(all, func(a netip.Addr) bool { return a.Unmap() == from.Addr().Unmap() })
}

// eurosPerDollar reads the admin's own rate. Its limits are there to find a typo, such as 92 for 0.92.
func eurosPerDollar(s string) (float64, error) {
	if s == "" {
		return 0, nil
	}
	euros, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || !(euros >= 0.1 && euros <= 10) {
		return 0, fmt.Errorf("AGENTRUNTIME_EUR_PER_USD is how many euros one US dollar is, a number from 0.1 to 10 such as 0.92, not %q", s)
	}
	return euros, nil
}

// loginSettings reads how people log in.
func loginSettings(env func(string) string) (c companySettings, localOff bool, err error) {
	onOff := func(name string, def bool) (bool, error) {
		switch v := env(name); v {
		case "":
			return def, nil
		case "on", "off":
			return v == "on", nil
		default:
			return false, fmt.Errorf("%s must be on or off, not %q", name, v)
		}
	}
	c = companySettings{issuer: env("AGENTRUNTIME_OIDC_ISSUER"), clientID: env("AGENTRUNTIME_OIDC_CLIENT_ID"), clientSecret: env("AGENTRUNTIME_OIDC_CLIENT_SECRET")}
	if set := c.issuer != ""; set != (c.clientID != "") || set != (c.clientSecret != "") {
		return c, false, errors.New("set all of AGENTRUNTIME_OIDC_ISSUER, AGENTRUNTIME_OIDC_CLIENT_ID and AGENTRUNTIME_OIDC_CLIENT_SECRET, or none of them")
	}
	if c.issuer != "" && !strings.HasPrefix(c.issuer, "https://") {
		return c, false, errors.New("AGENTRUNTIME_OIDC_ISSUER must start with https://")
	}
	if c.personal, err = onOff("AGENTRUNTIME_PERSONAL_INSTANCES", false); err != nil {
		return c, false, err
	}
	local, err := onOff("AGENTRUNTIME_LOCAL_LOGIN", true)
	if err != nil {
		return c, false, err
	}
	if c.issuer == "" && (!local || c.personal) {
		return c, false, errors.New("AGENTRUNTIME_LOCAL_LOGIN=off and AGENTRUNTIME_PERSONAL_INSTANCES=on need company login: set the AGENTRUNTIME_OIDC_ settings")
	}
	return c, !local, nil
}

func newEdge(c config) *edge {
	e := &edge{
		config:    c,
		instances: map[string]*instance{},
		starts:    map[string]*start{},
		startWait: time.Second,
		startHold: 30 * time.Second,
		retry:     2 * time.Second,
		hashing:   make(chan struct{}, 4),
		// Never following redirects.
		client: &http.Client{
			Transport:     transport,
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	e.disk.start = make(chan struct{}, 1)
	e.jobs.busy, e.jobs.locks = map[string]int{}, map[string]*sync.Mutex{}
	e.jobs.ctx, e.jobs.stop = context.WithCancel(context.Background())
	if c.company.issuer != "" {
		e.sso = newCompany(c.secret.RefreshTokens())
	}
	e.portal = e.portalHandler()
	return e
}

func (e *edge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The default port may be named or left out. The portal's own host has a port only if it is another one.
	host := strings.TrimSuffix(strings.ToLower(r.Host), ":443")
	if label, rest, ok := strings.Cut(host, "."); ok && rest == e.host && keys.ValidInstanceID(label) {
		e.serveInstance(w, r, label)
		return
	}
	if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
		fmt.Fprintln(w, "ok")
		return
	}
	// Instances reach edge too. They get no portal, so none can guess passwords or start logins.
	if host != e.host || !e.fromProxy(r) {
		http.NotFound(w, r)
		return
	}
	e.portal.ServeHTTP(w, r)
}

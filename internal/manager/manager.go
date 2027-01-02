// Package manager is the only part with access to Docker. docs/contracts.md describes its API.
package manager

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// These bound one call from when its turn comes. It outlives the caller, so nothing is left half made when the caller
// goes away.
const (
	opTimeout    = 6 * time.Hour    // backup and restore of large volumes
	shortTimeout = 10 * time.Minute // every other call; a start alone may wait readySeconds for Pi Roam
	// dockerTimeout bounds what is asked of Docker while all instances wait for it, and the clearing up after a call.
	dockerTimeout = 2 * time.Minute
)

// cleanup is for clearing up after a call, also one whose time is up.
func cleanup(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), dockerTimeout)
}

type config struct {
	image        string
	backupVolume string
	edge, egress string // container names
	aiKeys       aikeys.Store
	defaultModel string                            // <provider>/<model> of new chats; "" leaves it to Pi Roam
	disk         func() (managerapi.Limits, error) // of Docker's data disk; nil when not watched
	helperTime   time.Duration                     // 0 means helperTimeout
	maxRunning   int
	memory       int64
	nanoCPUs     int64
	pids         int64
	diskLimit    int64 // of each of an instance's volumes, in bytes; 0 none
	pool         netip.Prefix
}

type manager struct {
	config
	docker *client.Client
	secret keys.Secret

	locks     sync.Map // instance ID -> chan struct{} holding one
	discards  discards
	dropping  sync.Map      // names of the volumes being removed
	places    chan struct{} // holds one for each instance being measured, measuresAtOnce at most
	networkMu sync.Mutex
	limitKind sync.Once  // says once which kind of disk limit this server has
	boost     sync.Mutex // held while an instance starts with twice its CPUs
	health    health
	startMu   sync.Mutex
	reserved  map[string]bool // containers stopped for a backup that keep their place; guarded by startMu
}

func configFromEnv(getenv func(string) string) (config, error) {
	get := func(name, def string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return def
	}
	c := config{
		image:        get("AGENTRUNTIME_INSTANCE_IMAGE", "agentruntime-instance:dev"),
		backupVolume: get("AGENTRUNTIME_BACKUP_VOLUME", "agentruntime-backups"),
		edge:         managerapi.EdgeContainer,
		egress:       managerapi.EgressContainer,
	}
	provider, err := aikeys.FromPlan(getenv("AGENTRUNTIME_OPENCODE_PLAN"))
	errs := []error{err}
	c.aiKeys = aikeys.Store{Dir: aikeys.Dir, Default: aikeys.Key{Provider: provider, Secret: getenv("AGENTRUNTIME_COMPANY_AI")}}
	c.defaultModel = getenv("AGENTRUNTIME_DEFAULT_MODEL")
	if c.defaultModel != "" && !aikeys.ValidModel(c.defaultModel) {
		errs = append(errs, errors.New("AGENTRUNTIME_DEFAULT_MODEL must be <provider>/<model>, for example anthropic/claude-haiku-5-5"))
	}
	number := func(name string, def int64) int64 {
		n, err := strconv.ParseInt(get(name, strconv.FormatInt(def, 10)), 10, 32)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive whole number", name))
		}
		return n
	}
	c.maxRunning = int(number("AGENTRUNTIME_MAX_RUNNING", 20))
	c.memory = number("AGENTRUNTIME_INSTANCE_MEMORY_MB", 4096) << 20
	c.pids = number("AGENTRUNTIME_INSTANCE_PIDS", 1024)
	disk, err := strconv.ParseInt(get("AGENTRUNTIME_INSTANCE_DISK_GB", "20"), 10, 32)
	if err != nil || disk < 0 {
		errs = append(errs, errors.New("AGENTRUNTIME_INSTANCE_DISK_GB must be a whole number, 0 for no limit"))
	}
	c.diskLimit = disk << 30
	cpus, err := strconv.ParseFloat(get("AGENTRUNTIME_INSTANCE_CPUS", "2"), 64)
	if err != nil || !(cpus > 0 && cpus <= 1024) {
		errs = append(errs, errors.New("AGENTRUNTIME_INSTANCE_CPUS must be a positive number"))
	}
	c.nanoCPUs = int64(cpus * 1e9)
	c.pool, err = netip.ParsePrefix(get("AGENTRUNTIME_SUBNET_POOL", "10.200.0.0/16"))
	if err != nil || !c.pool.Addr().Is4() || c.pool.Bits() > 29 || c.pool.Bits() < 8 {
		errs = append(errs, errors.New("AGENTRUNTIME_SUBNET_POOL must be an IPv4 network between /8 and /29"))
	}
	return c, errors.Join(errs...)
}

// Run serves the manager API until ctx ends.
func Run(ctx context.Context) error {
	cfg, err := configFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	secret, err := keys.FromEnv()
	if err != nil {
		return err
	}
	docker, err := client.New(client.FromEnv)
	if err != nil {
		return err
	}
	defer docker.Close()
	// The keys folder is a Docker volume, so its filesystem is the one all instance data is on.
	cfg.disk = func() (managerapi.Limits, error) { return diskSpace(aikeys.Dir) }
	m := &manager{config: cfg, docker: docker, secret: secret, places: make(chan struct{}, measuresAtOnce)}
	m.discards.path = "/state/discards.json"
	if err := m.takeOver(ctx); err != nil {
		return err
	}
	go m.watchHealth(ctx)
	go func() {
		for {
			m.repair(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()

	srv := &http.Server{Addr: ":8081", Handler: m.handler(), ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	slog.Info("manager listening", "addr", srv.Addr)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}

func (m *manager) handler() http.Handler {
	api := http.NewServeMux()
	handle := func(pattern string, op func(ctx context.Context, id string, r *http.Request) (any, error)) {
		api.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			if !keys.ValidInstanceID(id) {
				reply(w, http.StatusBadRequest, &managerapi.Error{Code: managerapi.CodeInvalid, Message: "invalid instance ID"})
				return
			}
			// Read before waiting for the lock: only then does the server notice that the caller has gone.
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
			if err != nil {
				reply(w, http.StatusBadRequest, &managerapi.Error{Code: managerapi.CodeInvalid, Message: "invalid request"})
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			if r.Method != http.MethodGet || r.URL.Query().Has("workers") {
				lock := m.lock(id)
				select {
				case lock <- struct{}{}:
				case <-r.Context().Done():
					return
				}
				defer func() { <-lock }()
				if r.Context().Err() != nil { // both were ready
					return
				}
				if r.Method != http.MethodGet {
					defer m.health.changing(id, strings.HasSuffix(r.Pattern, "/ensure"))()
				}
			}
			limit := shortTimeout
			if strings.HasSuffix(r.Pattern, "/backup") || strings.HasSuffix(r.Pattern, "/restore") {
				limit = opTimeout
			}
			// Only now: the call before it may have been a backup that took hours.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), limit)
			defer cancel()
			out, err := op(ctx, id, r)
			var refusal *managerapi.Error
			switch {
			case errors.As(err, &refusal):
				slog.Warn("refused", "call", r.Pattern, "instance", id, "reason", refusal.Message)
				reply(w, refusal.Status, refusal)
			case err != nil:
				slog.Error("failed", "call", r.Pattern, "instance", id, "error", err)
				reply(w, http.StatusInternalServerError, &managerapi.Error{Code: managerapi.CodeInternal, Message: "internal error, see the manager log"})
			default:
				reply(w, http.StatusOK, out)
			}
		})
	}
	handle("POST /v1/instances/{id}/ensure", func(ctx context.Context, id string, r *http.Request) (any, error) {
		if r.URL.Query().Has("running") { // it waited for its turn, maybe behind a stop
			if s, err := m.status(ctx, id, false); err != nil || s.State != managerapi.Running {
				return s, err
			}
		}
		return m.ensure(ctx, id)
	})
	handle("POST /v1/instances/{id}/stop", func(ctx context.Context, id string, _ *http.Request) (any, error) {
		if err := m.stop(ctx, id); err != nil {
			return nil, err
		}
		return m.status(ctx, id, false)
	})
	handle("GET /v1/instances/{id}", func(ctx context.Context, id string, r *http.Request) (any, error) {
		return m.status(ctx, id, r.URL.Query().Has("workers"))
	})
	handle("POST /v1/instances/{id}/usage", func(ctx context.Context, id string, _ *http.Request) (any, error) {
		return m.usageStill(ctx, id)
	})
	handle("DELETE /v1/instances/{id}", func(ctx context.Context, id string, _ *http.Request) (any, error) {
		defer m.health.forget(id)
		return struct{}{}, m.remove(ctx, id)
	})
	handle("DELETE /v1/instances/{id}/volumes/{name}", func(ctx context.Context, id string, r *http.Request) (any, error) {
		return struct{}{}, m.removeVolume(ctx, id, r.PathValue("name"))
	})
	handle("POST /v1/instances/{id}/backup", func(ctx context.Context, id string, _ *http.Request) (any, error) {
		return m.backup(ctx, id)
	})
	handle("POST /v1/instances/{id}/restore", func(ctx context.Context, id string, r *http.Request) (any, error) {
		var in managerapi.BackupFile
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			return nil, invalid("invalid request")
		}
		return struct{}{}, m.restore(ctx, id, in.File)
	})

	api.HandleFunc("GET /v1/instances", func(w http.ResponseWriter, r *http.Request) {
		out, err := m.list(r.Context())
		if err != nil {
			slog.Error("failed", "call", r.Pattern, "error", err)
			reply(w, http.StatusInternalServerError, &managerapi.Error{Code: managerapi.CodeInternal, Message: "internal error, see the manager log"})
			return
		}
		reply(w, http.StatusOK, out)
	})
	m.serveHealth(api)
	api.HandleFunc("GET /v1/usage", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if slices.ContainsFunc(q["id"], func(id string) bool { return !keys.ValidInstanceID(id) }) {
			reply(w, http.StatusBadRequest, &managerapi.Error{Code: managerapi.CodeInvalid, Message: "invalid instance ID"})
			return
		}
		out, err := m.usage(r.Context(), q["id"])
		if err != nil {
			slog.Error("failed", "call", r.Pattern, "error", err)
			reply(w, http.StatusInternalServerError, &managerapi.Error{Code: managerapi.CodeInternal, Message: "internal error, see the manager log"})
			return
		}
		reply(w, http.StatusOK, out)
	})
	api.HandleFunc("GET /v1/limits", func(w http.ResponseWriter, _ *http.Request) {
		l := m.diskNow()
		l.MaxRunning = m.maxRunning
		reply(w, http.StatusOK, l)
	})

	want := []byte("Bearer " + m.secret.Manager())
	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	root.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			reply(w, http.StatusUnauthorized, &managerapi.Error{Code: managerapi.CodeInvalid, Message: "unauthorized"})
			return
		}
		api.ServeHTTP(w, r)
	})
	return root
}

func (m *manager) lock(id string) chan struct{} {
	l, _ := m.locks.LoadOrStore(id, make(chan struct{}, 1))
	return l.(chan struct{})
}

// diskNow has only zeros when the space is unknown.
func (m *manager) diskNow() managerapi.Limits {
	if m.disk == nil {
		return managerapi.Limits{}
	}
	l, err := m.disk()
	if err != nil {
		slog.Warn("cannot read the free disk space", "error", err)
		return managerapi.Limits{}
	}
	return l
}

// diskFull refuses what would write much when less than the level is free: a full disk breaks everyone's instance.
func (m *manager) diskFull(level managerapi.Level) error {
	l := m.diskNow()
	if !l.Low(level) {
		return nil
	}
	return &managerapi.Error{Status: http.StatusServiceUnavailable, Code: managerapi.CodeDisk, Message: fmt.Sprintf(
		"the server is nearly out of disk space (free: %.1f of %.1f GB, room for %d of %d files); tell an administrator",
		float64(l.DiskFree)/(1<<30), float64(l.DiskTotal)/(1<<30), l.FilesFree, l.FilesTotal)}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func invalid(message string) error {
	return &managerapi.Error{Status: http.StatusBadRequest, Code: managerapi.CodeInvalid, Message: message}
}

func unavailable(code, message string) error {
	return &managerapi.Error{Status: http.StatusServiceUnavailable, Code: code, Message: message}
}

package manager

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// hangs is a call Docker does not answer before the caller gives up, or for a day.
func hangs(_ http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(24 * time.Hour):
	}
}

// inState is a manager whose Docker has the instances a and b in this state, and can't run the readiness check. Where a
// call in more has an {id}, only the one for a is different.
func inState(t *testing.T, state container.ContainerState, more map[string]http.HandlerFunc) *manager {
	done := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	calls := map[string]http.HandlerFunc{
		"GET /containers/json": func(w http.ResponseWriter, r *http.Request) {
			list := []container.Summary{}
			if strings.Contains(r.URL.RawQuery, labelConfig) {
				list = append(list, container.Summary{State: state, Labels: map[string]string{labelInstance: "a"}})
			}
			answer(w, http.StatusOK, list)
		},
		"GET /containers/{id}/json": func(w http.ResponseWriter, r *http.Request) {
			name := r.PathValue("id")
			c := container.InspectResponse{ID: name, State: &container.State{Status: state, Paused: state == container.StatePaused}, HostConfig: &container.HostConfig{},
				Config:          &container.Config{Labels: map[string]string{labelInstance: strings.TrimPrefix(name, "ar-i-")}},
				NetworkSettings: &container.NetworkSettings{}}
			answer(w, http.StatusOK, c)
		},
		"GET /images/{id}/json": func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, map[string]string{"Id": "i"}) },
		"GET /networks/{id}": func(w http.ResponseWriter, r *http.Request) {
			id := strings.TrimPrefix(r.PathValue("id"), "ar-n-")
			answer(w, http.StatusOK, network.Inspect{Network: network.Network{Name: "ar-n-" + id, ID: "ar-n-" + id, Internal: true,
				Labels: map[string]string{labelInstance: id}, Options: map[string]string{gatewayMode: "isolated"}}})
		},
		"GET /volumes": func(w http.ResponseWriter, r *http.Request) {
			id := "a"
			if strings.Contains(r.URL.RawQuery, "%3Db%22") {
				id = "b"
			}
			answer(w, http.StatusOK, volume.ListResponse{Volumes: []volume.Volume{{Name: "ar-v-" + id}, {Name: "ar-t-" + id + "-1"}}})
		},
		"POST /volumes/create": func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusCreated, volume.Volume{}) },
		"POST /containers/create": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusCreated, container.CreateResponse{})
		},
		"PUT /containers/{id}/archive":   func(http.ResponseWriter, *http.Request) {},
		"POST /containers/{id}/update":   func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, struct{}{}) },
		"POST /containers/{id}/start":    done,
		"POST /containers/{id}/stop":     done,
		"POST /containers/{id}/unpause":  done,
		"DELETE /containers/{id}":        done,
		"DELETE /networks/{id}":          done,
		"DELETE /volumes/{id}":           done,
		"POST /networks/{id}/connect":    done,
		"POST /networks/{id}/disconnect": done,
		"POST /containers/{id}/exec": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusInternalServerError, map[string]string{"message": "no processes left"})
		},
		"POST /containers/{id}/wait": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusOK, map[string]int{"StatusCode": 0})
		},
		"GET /containers/{id}/logs": func(http.ResponseWriter, *http.Request) {},
	}
	for call, f := range more {
		usual := calls[call]
		calls[call] = func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.PathValue("id"), "-b") {
				usual(w, r)
				return
			}
			f(w, r)
		}
	}
	m := &manager{docker: dockerInMemory(t, calls), secret: keys.Secret(strings.Repeat("s", 32)), places: make(chan struct{}, measuresAtOnce),
		config: config{image: "i", backupVolume: "backups", edge: "edge", egress: "egress", maxRunning: 9, nanoCPUs: 1e9,
			pool: netip.MustParsePrefix("10.200.0.0/16"), aiKeys: aikeys.Store{Dir: t.TempDir()}}}
	m.discards.path = filepath.Join(t.TempDir(), "discards.json")
	return m
}

// People are working in a running instance, so a failed check does not stop it. One this call started is stopped, also
// when the call's time is up.
func TestFailedCheck(t *testing.T) {
	for state, want := range map[container.ContainerState]int32{container.StateRunning: 0, container.StatePaused: 0, container.StateExited: 1} {
		for _, hanging := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				var stops atomic.Int32
				calls := map[string]http.HandlerFunc{
					"POST /containers/{id}/stop": func(w http.ResponseWriter, _ *http.Request) { stops.Add(1); w.WriteHeader(http.StatusNoContent) },
				}
				calls["POST /containers/{id}/exec"] = func(w http.ResponseWriter, r *http.Request) {
					stops.Store(0) // one is of the container from before
					if hanging {
						hangs(w, r)
					}
					answer(w, http.StatusInternalServerError, map[string]string{"message": "no processes left"})
				}
				m := inState(t, state, calls)
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				if _, err := m.ensure(ctx, "a"); err == nil || !strings.Contains(err.Error(), "not ready") {
					t.Error(state, err)
				}
				if got := stops.Load(); got != want {
					t.Errorf("%s, hanging %t: stopped %d times", state, hanging, got)
				}
				// It can still be stopped, as for a restart.
				if err := m.stop(t.Context(), "a"); err != nil || stops.Load() != want+1 {
					t.Error(state, stops.Load(), err)
				}
			})
		}
	}
}

// Docker hangs while a starts, in a step that only one instance takes at a time. b gets its turn soon.
// One after the other, as synctest's time stands still while someone waits for a mutex.
func TestHangingStart(t *testing.T) {
	for _, call := range []string{"POST /containers/{id}/start", "GET /networks/{id}"} {
		synctest.Test(t, func(t *testing.T) {
			m := inState(t, container.StateExited, map[string]http.HandlerFunc{
				call:                         hangs,
				"POST /containers/{id}/exec": func(http.ResponseWriter, *http.Request) { t.Error("a was started") },
			})
			began := time.Now()
			if _, err := m.ensure(t.Context(), "a"); err == nil {
				t.Error("a was started")
			}
			if took := time.Since(began); took > dockerTimeout {
				t.Errorf("%s: b waits for %v", call, took)
			}
			// The check fails, which comes after the start.
			if _, err := m.ensure(t.Context(), "b"); err == nil || !strings.Contains(err.Error(), "no processes left") {
				t.Errorf("%s: b did not start: %v", call, err)
			}
			time.Sleep(72 * time.Hour) // until Docker is done too
		})
	}
}

// Docker makes a new instance's volume only after the manager gave up. The next try makes another, and that is the home.
func TestVolumeMadeLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex // guards volumes and late
		var volumes, late []volume.Volume
		m := inState(t, container.StateExited, map[string]http.HandlerFunc{
			"GET /volumes": func(w http.ResponseWriter, _ *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				answer(w, http.StatusOK, volume.ListResponse{Volumes: volumes})
			},
			"POST /volumes/create": func(w http.ResponseWriter, r *http.Request) {
				var v volume.Volume
				json.NewDecoder(r.Body).Decode(&v)
				mu.Lock()
				first := late == nil
				if first {
					late = append(late, v)
				} else {
					volumes = append(volumes, v)
				}
				mu.Unlock()
				if first {
					hangs(w, r)
					return
				}
				answer(w, http.StatusCreated, v)
			},
		})
		ctx, cancel := context.WithTimeout(t.Context(), shortTimeout)
		defer cancel()
		if _, err := m.ensure(ctx, "a"); err == nil {
			t.Error("no error")
		}
		m.ensure(t.Context(), "a")
		mu.Lock()
		made := volumes[0].Name
		volumes = append(volumes, late...)
		mu.Unlock()
		if home, err := m.home(t.Context(), "a"); err != nil || home != made {
			t.Error("home", home, err)
		}
	})
}

// However long Docker hangs, a call ends and the next one for the instance gets its turn, as does the repair loop.
func TestHangingCallsEnd(t *testing.T) {
	for _, c := range []struct {
		hanging, method, path string
		within                time.Duration
	}{
		{"POST /containers/{id}/stop", "POST", "/v1/instances/a/stop", shortTimeout},
		{"GET /images/{id}/json", "POST", "/v1/instances/a/ensure", shortTimeout},
		{"GET /volumes", "DELETE", "/v1/instances/a", dockerTimeout},
		{"GET /networks/{id}", "", "repair", dockerTimeout},
	} {
		synctest.Test(t, func(t *testing.T) {
			m := inState(t, container.StateRunning, map[string]http.HandlerFunc{c.hanging: hangs})
			began := time.Now()
			if c.path == "repair" {
				m.repair(t.Context())
			} else {
				ask(m, c.method, c.path)
			}
			if took := time.Since(began); took > c.within || len(m.lock("a")) != 0 {
				t.Errorf("%s: %s took %v, %d still has its turn", c.hanging, c.path, took, len(m.lock("a")))
			}
		})
	}
}

func ask(m *manager, method, path string) int {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Authorization", "Bearer "+m.secret.Manager())
	w := httptest.NewRecorder()
	m.handler().ServeHTTP(w, r)
	return w.Code
}

// What may take hours still does: a backup, the wait behind it, and emptying a volume in the background.
func TestLongWorkGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex // guards removed
		var removed []string
		gone := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(removed) }
		m := inState(t, container.StateExited, map[string]http.HandlerFunc{
			"POST /containers/{id}/wait": func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(4 * time.Hour)
				answer(w, http.StatusOK, map[string]int{"StatusCode": 0})
			},
			"DELETE /volumes/{id}": func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				removed = append(removed, r.PathValue("id"))
				w.WriteHeader(http.StatusNoContent)
			},
		})
		began, saved := time.Now(), make(chan int)
		go func() { saved <- ask(m, "POST", "/v1/instances/a/backup") }()
		synctest.Wait() // it has its turn
		deleted := make(chan int)
		go func() { deleted <- ask(m, "DELETE", "/v1/instances/a") }()
		if got := <-saved; got != http.StatusOK || time.Since(began) < 4*time.Hour {
			t.Error("backup:", got, time.Since(began))
		}
		if got := <-deleted; got != http.StatusOK || len(gone()) != 0 {
			t.Error("call that waited for the backup:", got, gone())
		}
		time.Sleep(5 * time.Hour)
		if !slices.Equal(gone(), []string{"ar-t-a-1"}) {
			t.Error("removed", gone())
		}
	})
}

// Who may only join a running instance does not start one that was stopped before their turn came.
func TestReadyStartsNothing(t *testing.T) {
	m := inState(t, container.StateExited, map[string]http.HandlerFunc{
		"POST /containers/{id}/start": func(http.ResponseWriter, *http.Request) { t.Error("a was started") },
	})
	server := httptest.NewServer(m.handler())
	t.Cleanup(server.Close)
	c := managerapi.Client{BaseURL: server.URL, Token: m.secret.Manager()}
	if s, err := c.Ready(t.Context(), "a"); err != nil || s.State != managerapi.Stopped {
		t.Error(s, err)
	}
}

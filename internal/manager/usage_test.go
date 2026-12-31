package manager

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

// fakeDocker answers the Docker calls a test names, and fails it on any other.
func fakeDocker(t *testing.T, calls map[string]http.HandlerFunc) *client.Client {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, f := range calls {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" /v1.52"+path, f)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected call to Docker:", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotImplemented)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	docker, err := client.New(client.WithHost("tcp://"+s.Listener.Addr().String()), client.WithAPIVersion("1.52"))
	if err != nil {
		t.Fatal(err)
	}
	return docker
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// A volume is made without a limit only where the server says it can't limit one, and for no other error.
func TestVolumeLimit(t *testing.T) {
	const noQuota = "create v: quota size requested but no quota support"
	for name, c := range map[string]struct {
		limit    int64
		refusal  string   // of a create with a size
		sizes    []string // of each create
		succeeds bool
	}{
		"quota":       {2 << 30, "", []string{"2147483648"}, true},
		"no quota":    {2 << 30, noQuota, []string{"2147483648", ""}, true},
		"other error": {2 << 30, "create v: no space left on device", []string{"2147483648"}, false},
		"no limit":    {0, noQuota, []string{""}, true},
	} {
		var sizes []string
		m := &manager{config: config{diskLimit: c.limit}, docker: fakeDocker(t, map[string]http.HandlerFunc{
			"POST /volumes/create": func(w http.ResponseWriter, r *http.Request) {
				var in volume.Volume
				var options struct{ DriverOpts map[string]string }
				body, _ := io.ReadAll(r.Body)
				json.Unmarshal(body, &in)
				json.Unmarshal(body, &options)
				sizes = append(sizes, options.DriverOpts["size"])
				if options.DriverOpts != nil && c.refusal != "" {
					answer(w, http.StatusBadRequest, map[string]string{"message": c.refusal})
					return
				}
				answer(w, http.StatusCreated, volume.Volume{Name: in.Name, Options: options.DriverOpts})
			},
		})}
		err := m.createVolume(t.Context(), "it", "ar-v-it")
		if (err == nil) != c.succeeds || !slices.Equal(sizes, c.sizes) {
			t.Errorf("%s: creates with %q, %v", name, sizes, err)
		}
	}
}

// An old volume has no limit of the filesystem's own, so the setting applies to it. One with such a limit is measured
// too, and over it by what it really holds.
func TestUsage(t *testing.T) {
	vol := func(name, id, size string) volume.Volume {
		v := volume.Volume{Name: name, Mountpoint: "/var/lib/docker/volumes/" + name + "/_data", Labels: map[string]string{labelInstance: id}}
		if size != "" {
			v.Options = map[string]string{"size": size}
		}
		return v
	}
	// What the script prints: one without a limit that holds, one with, one that holds more than its limit all the same,
	// and one it could not count.
	prints := map[string]string{
		"ar-v-old:0 ar-t-old-x2:1073741824": "ar-v-old 0 3000000000 7\nar-t-old-x2 1 500 8\n",
		"ar-v-new:1073741824":               "ar-v-new 1 1073741825 9\n",
		"ar-v-many:1073741824":              "ar-v-many 1 -1 -1\n",
	}
	var mu sync.Mutex
	measured := map[string]string{} // by container
	m := &manager{config: config{diskLimit: 2 << 30, image: "i"}, places: make(chan struct{}, measuresAtOnce), docker: fakeDocker(t, map[string]http.HandlerFunc{
		"GET /volumes": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusOK, volume.ListResponse{Volumes: []volume.Volume{
				// x1 is an older /tmp that waits to be removed
				vol("ar-v-old", "old", ""), vol("ar-t-old-x2", "old", "1073741824"), vol("ar-t-old-x1", "old", "1073741824"),
				vol("ar-v-new", "new", "1073741824"), vol("ar-v-other", "other", ""), vol("ar-v-many", "many", "1073741824"),
				vol("ar-v-gone", "gone", ""),
			}})
		},
		"POST /containers/create": func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Cmd        []string
				HostConfig struct{ Memory, MemorySwap, PidsLimit int64 }
			}
			json.NewDecoder(r.Body).Decode(&in)
			volumes := strings.Join(in.Cmd[3:], " ")
			if h := in.HostConfig; h.Memory <= 0 || h.MemorySwap != h.Memory || h.PidsLimit <= 0 {
				t.Errorf("no limits for the measuring container: %+v", h)
			}
			if volumes == "ar-v-gone:0" {
				answer(w, http.StatusBadRequest, map[string]string{"message": "bind source path does not exist"})
				return
			}
			mu.Lock()
			defer mu.Unlock()
			measured[r.URL.Query().Get("name")] = volumes
			answer(w, http.StatusCreated, map[string]string{"Id": "c"})
		},
		"POST /containers/{id}/start": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"POST /containers/{id}/wait": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusOK, map[string]int{"StatusCode": 0})
		},
		"GET /containers/{id}/logs": func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			out, ok := prints[measured[r.PathValue("id")]]
			if !ok {
				t.Error("measured together:", measured[r.PathValue("id")])
			}
			header := [8]byte{1}
			binary.BigEndian.PutUint32(header[4:], uint32(len(out)))
			w.Write(append(header[:], out...))
		},
		"DELETE /containers/{id}": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"GET /containers/json":    func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, []any{}) },
	})}
	got, err := m.usage(t.Context(), []string{"old", "new", "many", "gone", "none"})
	if err != nil {
		t.Fatal(err)
	}
	old := managerapi.Usage{
		Home: managerapi.VolumeUsage{Used: 3000000000, Files: 7, Limit: 2 << 30},
		Tmp:  managerapi.VolumeUsage{Used: 500, Files: 8, Limit: 1 << 30, Enforced: true},
	}
	if got["old"] != old || len(got) != 4 ||
		got["new"].Home != (managerapi.VolumeUsage{Used: 1073741825, Files: 9, Limit: 1 << 30, Enforced: true}) ||
		got["many"].Home != (managerapi.VolumeUsage{Used: -1, Files: -1, Limit: 1 << 30, Enforced: true}) {
		t.Errorf("%+v", got)
	}
	if v, over := got["old"].Over(); !over || v != old.Home {
		t.Error("an old volume over the setting is not over its limit")
	}
	if _, over := got["new"].Over(); !over {
		t.Error("an enforced one that holds more is not")
	}
	if _, over := got["many"].Over(); over || !got["many"].Unmeasured() || got["old"].Unmeasured() {
		t.Error("one not measured:", over)
	}
	if !got["gone"].Unmeasured() {
		t.Error("one that failed is not named")
	}
	if _, err := m.usage(t.Context(), []string{"gone"}); err == nil {
		t.Error("no error where nothing could be measured")
	}
}

type inMemory struct{ http.Handler }

func (h inMemory) RoundTrip(r *http.Request) (*http.Response, error) {
	w, done := httptest.NewRecorder(), make(chan struct{})
	go func() { h.ServeHTTP(w, r); close(done) }()
	select {
	case <-done:
		return w.Result(), nil
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
}

// dockerInMemory is fakeDocker without a network, so that synctest's time passes.
func dockerInMemory(t *testing.T, calls map[string]http.HandlerFunc) *client.Client {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, f := range calls {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" /v1.52"+path, f)
	}
	docker, err := client.New(client.WithHTTPClient(&http.Client{Transport: inMemory{mux}}), client.WithAPIVersion("1.52"))
	if err != nil {
		t.Fatal(err)
	}
	return docker
}

// hundred is a manager with 100 instances, i00 to i99, where counting one takes this long, and helpers that are there.
// most is how many containers counted at once.
func hundred(t *testing.T, takes time.Duration, helpers ...container.Summary) (m *manager, ids []string, most func() int) {
	var mu sync.Mutex
	now, high := 0, 0
	count := func(n int) {
		mu.Lock()
		defer mu.Unlock()
		now += n
		high = max(high, now)
	}
	volumes := map[string]string{} // by container
	var list []volume.Volume
	for n := range 100 {
		id := fmt.Sprintf("i%02d", n)
		ids = append(ids, id)
		list = append(list, volume.Volume{Name: managerapi.VolumeName(id), Labels: map[string]string{labelInstance: id}})
	}
	return &manager{config: config{image: "i", diskLimit: 1 << 30}, places: make(chan struct{}, measuresAtOnce), docker: dockerInMemory(t, map[string]http.HandlerFunc{
		"GET /volumes": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusOK, volume.ListResponse{Volumes: list})
		},
		"POST /containers/create": func(w http.ResponseWriter, r *http.Request) {
			var in struct{ Cmd []string }
			json.NewDecoder(r.Body).Decode(&in)
			count(1)
			mu.Lock()
			defer mu.Unlock()
			volumes[r.URL.Query().Get("name")], _, _ = strings.Cut(in.Cmd[3], ":")
			answer(w, http.StatusCreated, map[string]string{"Id": "c"})
		},
		"POST /containers/{id}/start": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"POST /containers/{id}/wait": func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(takes):
			case <-r.Context().Done():
			}
			answer(w, http.StatusOK, map[string]int{"StatusCode": 0})
		},
		"GET /containers/{id}/logs": func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			if takes > measureTime {
				return // it was killed before it printed anything
			}
			out := volumes[r.PathValue("id")] + " 0 2000000000 5\n" // over the limit
			w.Write(append([]byte{1, 0, 0, 0, 0, 0, 0, byte(len(out))}, out...))
		},
		"DELETE /containers/{id}": func(w http.ResponseWriter, _ *http.Request) { count(-1); w.WriteHeader(http.StatusNoContent) },
		"GET /containers/json": func(w http.ResponseWriter, r *http.Request) {
			var filters struct{ Label map[string]bool }
			json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
			found := []container.Summary{}
			for _, h := range helpers {
				if task := h.Labels[labelHelper]; filters.Label[labelHelper] && !slices.ContainsFunc([]string{saving, restoring}, func(other string) bool {
					return other != task && filters.Label[labelHelper+"="+other]
				}) {
					found = append(found, h)
				}
			}
			answer(w, http.StatusOK, found)
		},
		"GET /containers/{name}/json": func(w http.ResponseWriter, r *http.Request) {
			id := strings.TrimPrefix(r.PathValue("name"), managerapi.ContainerName(""))
			answer(w, http.StatusOK, container.InspectResponse{ID: id, State: &container.State{Status: container.StateExited},
				Config: &container.Config{Labels: map[string]string{labelInstance: id}}})
		},
	})}, ids, func() int { mu.Lock(); defer mu.Unlock(); return high }
}

// 100 instances of 6 seconds each are all measured in one call. Slower ones are skipped when the time is up, which is
// not the same as one whose count did not end in its own 2 minutes.
func TestHundredGetTheirTurn(t *testing.T) {
	for takes, want := range map[time.Duration]struct {
		measured, unmeasured int
		ends                 time.Duration
	}{
		6 * time.Second:  {measured: 100, ends: 150 * time.Second},
		50 * time.Second: {measured: 16, ends: 200 * time.Second},
		time.Hour:        {unmeasured: 8, ends: 4 * time.Minute},
	} {
		synctest.Test(t, func(t *testing.T) {
			m, ids, _ := hundred(t, takes)
			began := time.Now()
			all, err := m.usage(t.Context(), ids)
			if err != nil {
				t.Fatal(err)
			}
			measured, unmeasured := 0, 0
			for n, id := range ids {
				switch u := all[id]; {
				case u.Skipped:
					if n < want.measured+want.unmeasured {
						t.Error("skipped before its turn:", id)
					}
				case u.Unmeasured():
					unmeasured++
				case u.Home.Used == 2e9:
					measured++
				}
			}
			if took := time.Since(began); measured != want.measured || unmeasured != want.unmeasured || took != want.ends {
				t.Errorf("%v each: %d measured, %d not, after %v", takes, measured, unmeasured, took)
			}
		})
	}
}

// The admin page, the look while the disk is low, a start and one whose programs are held share the places, and nobody
// waits for all the instances of another.
func TestMeasuringSharesPlaces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, ids, most := hundred(t, 6*time.Second)
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { m.usage(t.Context(), ids) })
		}
		time.Sleep(time.Second)
		for name, call := range map[string]func(context.Context) error{
			"start": func(ctx context.Context) error { _, err := m.usage(ctx, ids[99:]); return err },
			"held":  func(ctx context.Context) error { _, err := m.usageStill(ctx, ids[98]); return err },
		} {
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second) // edge's measureStart
				defer cancel()
				if err := errors.Join(call(ctx), ctx.Err()); err != nil {
					t.Error(name, err)
				}
			})
		}
		wg.Wait()
		if n := most(); n != measuresAtOnce {
			t.Error(n, "measured at once")
		}
	})
}

// What a backup left behind does not keep an instance from being stopped over its limit. Half a restore does.
func TestLeftoverBackupIsNotBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, ids, _ := hundred(t, time.Second,
			container.Summary{Labels: map[string]string{labelInstance: "i00", labelHelper: saving}},
			container.Summary{Labels: map[string]string{labelInstance: "i01", labelHelper: restoring}})
		m.lock("i02") <- struct{}{}
		all, err := m.usage(t.Context(), ids[:4])
		if err != nil || all["i00"].Busy || !all["i01"].Busy || !all["i02"].Busy || all["i03"].Busy {
			t.Errorf("%+v %v", all, err)
		}
	})
}

// The containers a manager left are listed before it serves, so that none of its own is taken for one.
func TestMeasuresListedBeforeServing(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("filters"), labelMeasure) {
			answer(w, http.StatusInternalServerError, map[string]string{"message": "no list"})
			return
		}
		answer(w, http.StatusOK, []any{})
	}))
	defer s.Close()
	t.Setenv("DOCKER_HOST", "tcp://"+s.Listener.Addr().String())
	t.Setenv("DOCKER_API_VERSION", "1.52")
	t.Setenv("AGENTRUNTIME_SECRET", strings.Repeat("s", 32))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := Run(ctx); err == nil || !strings.Contains(err.Error(), "no list") {
		t.Error("served without the list:", err)
	}
}

// However long Docker takes for a call, an instance is held for 2 minutes at most.
func TestUsageStillLetsGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var held time.Time
		var holds []time.Duration
		slow := func() { time.Sleep(time.Hour) }
		docker := dockerInMemory(t, map[string]http.HandlerFunc{
			"GET /containers/ar-i-it/json": func(w http.ResponseWriter, _ *http.Request) {
				answer(w, http.StatusOK, container.InspectResponse{ID: "it", State: &container.State{Status: container.StateRunning, Running: true},
					Config: &container.Config{Labels: map[string]string{labelInstance: "it"}}})
			},
			"GET /volumes": func(w http.ResponseWriter, _ *http.Request) {
				slow()
				answer(w, http.StatusOK, volume.ListResponse{Volumes: []volume.Volume{{Name: "ar-v-it", Labels: map[string]string{labelInstance: "it"}}}})
			},
			"POST /containers/it/pause": func(w http.ResponseWriter, _ *http.Request) {
				held = time.Now()
				w.WriteHeader(http.StatusNoContent)
			},
			"POST /containers/it/unpause": func(w http.ResponseWriter, _ *http.Request) {
				holds = append(holds, time.Since(held))
				w.WriteHeader(http.StatusNoContent)
			},
			"POST /containers/create": func(w http.ResponseWriter, _ *http.Request) {
				answer(w, http.StatusCreated, map[string]string{"Id": "c"})
			},
			"POST /containers/{id}/start": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
			"POST /containers/{id}/wait": func(w http.ResponseWriter, _ *http.Request) {
				answer(w, http.StatusOK, map[string]int{"StatusCode": 0})
			},
			"GET /containers/{id}/logs": func(http.ResponseWriter, *http.Request) { slow() },
			"DELETE /containers/{id}":   func(w http.ResponseWriter, _ *http.Request) { slow(); w.WriteHeader(http.StatusNoContent) },
		})
		m := &manager{config: config{image: "i", diskLimit: 1 << 30}, places: make(chan struct{}, measuresAtOnce), docker: docker}
		if u, err := m.usageStill(t.Context(), "it"); err != nil || !u.Unmeasured() {
			t.Error(u, err)
		}
		if len(holds) != 1 || holds[0] > 2*time.Minute {
			t.Error("held for", holds)
		}
	})
}

// Docker makes everyone wait while it removes a volume with many nested folders, so it only gets empty ones.
func TestDropVolume(t *testing.T) {
	for code, removes := range map[int]int{0: 1, 1: 0} {
		removed := 0
		m := &manager{config: config{image: "i"}, docker: fakeDocker(t, map[string]http.HandlerFunc{
			"POST /containers/create": func(w http.ResponseWriter, _ *http.Request) {
				answer(w, http.StatusCreated, map[string]string{"Id": "c"})
			},
			"POST /containers/{id}/start": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
			"POST /containers/{id}/wait": func(w http.ResponseWriter, _ *http.Request) {
				answer(w, http.StatusOK, map[string]int{"StatusCode": code})
			},
			"GET /containers/{id}/logs": func(w http.ResponseWriter, _ *http.Request) {},
			"DELETE /containers/{id}":   func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
			"DELETE /volumes/{name}": func(w http.ResponseWriter, _ *http.Request) {
				removed++
				w.WriteHeader(http.StatusNoContent)
			},
		})}
		if err := m.dropVolume(t.Context(), volume.Volume{Name: "ar-t-it-x1"}); (err == nil) != (code == 0) || removed != removes {
			t.Errorf("emptying ended with %d: removed %d times, %v", code, removed, err)
		}
	}
}

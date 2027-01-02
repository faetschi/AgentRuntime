package manager

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	backupA = "it-20260101T000000.000Z.tar.gz"
	backupB = "it-20260102T000000.000Z.tar.gz"
	lost    = "it-20260103T000000.000Z.tar.gz" // is not there
)

// server is a Docker that remembers its volumes and containers, and a manager's file. It can cut the manager off at any
// call: that one and all later ones fail, and the next manager gets the file as it was then.
type server struct {
	t          *testing.T
	file       string
	mu         sync.Mutex
	volumes    map[string]string // name -> content
	containers map[string]*container.InspectResponse
	calls      int
	dieAt      int  // the call at which the manager is cut off, 0 for never
	after      bool // cut off after the call took effect, not before
	kept       []byte
	hang       bool // a backup or restore does not end
	last       *manager
	listed     func() // runs once, after Docker looked at the volumes and before its answer arrives
	managers   int
}

func newServer(t *testing.T) *server {
	s := &server{t: t, file: filepath.Join(t.TempDir(), "discards.json"), volumes: map[string]string{}, containers: map[string]*container.InspectResponse{}}
	s.volumes["ar-v-it"], s.volumes["ar-t-it-1"] = "old", "tmp"
	s.add("ar-i-it", map[string]string{labelInstance: "it", labelConfig: "x"}, container.StateExited, "ar-v-it", "ar-t-it-1")
	return s
}

func (s *server) add(name string, labels map[string]string, state container.ContainerState, volumes ...string) {
	c := &container.InspectResponse{ID: name, Name: "/" + name, State: &container.State{Status: state}, Config: &container.Config{Labels: labels}}
	for _, v := range volumes {
		c.Mounts = append(c.Mounts, container.MountPoint{Name: v})
	}
	s.containers[name] = c
}

// manager is one that starts now, with nothing in memory. It has a file of its own, as one that was cut off may go on in
// this test.
func (s *server) manager() *manager {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.kept
	if kept == nil {
		kept, _ = os.ReadFile(s.file)
	}
	s.file = filepath.Join(s.t.TempDir(), "discards.json")
	if len(kept) > 1 {
		must(s.t, os.WriteFile(s.file, kept, 0o600))
	}
	s.kept, s.calls, s.dieAt = nil, 0, 0
	docker, err := client.New(client.WithHTTPClient(&http.Client{Transport: inMemory{s.handler()}}), client.WithAPIVersion("1.52"))
	if err != nil {
		s.t.Fatal(err)
	}
	m := &manager{config: config{image: "i", backupVolume: "backups"}, docker: docker, discards: discards{path: s.file}}
	s.last = m
	s.t.Cleanup(func() { // before the folder with its file goes
		s.mu.Lock()
		s.managers++ // cuts it off
		s.mu.Unlock()
		lastWrites(m)
	})
	return m
}

// lastWrites waits until the background has written the manager's file for the last time. A restore does that with the
// instance's lock, a removal while it is in dropping. Where Docker refuses everything, a later one doesn't get that far.
func lastWrites(m *manager) {
	m.locks.Range(func(_, lock any) bool {
		lock.(chan struct{}) <- struct{}{}
		<-lock.(chan struct{})
		return true
	})
	for busy := true; busy; time.Sleep(time.Millisecond) {
		busy = false
		m.dropping.Range(func(any, any) bool { busy = true; return false })
	}
}

func (s *server) handler() http.Handler {
	s.managers++
	mux, mine := http.NewServeMux(), s.managers
	fail := func(w http.ResponseWriter, status int) { answer(w, status, map[string]string{"message": "no"}) }
	handle := func(pattern string, f http.HandlerFunc) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" /v1.52"+path, func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.kept != nil || s.managers != mine {
				fail(w, http.StatusInternalServerError)
				return
			}
			s.calls++
			dies := s.calls == s.dieAt
			if !dies || s.after {
				f(w, r)
			}
			if dies {
				var err error
				if s.kept, err = os.ReadFile(s.file); os.IsNotExist(err) {
					s.kept = []byte{} // nothing was listed yet
				} else if err != nil {
					s.t.Error(err)
				}
				if !s.after {
					fail(w, http.StatusInternalServerError)
				}
			}
		})
	}
	labelled := func(r *http.Request, has map[string]string) bool {
		var filters struct{ Label map[string]bool }
		json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
		for want := range filters.Label {
			name, value, exact := strings.Cut(want, "=")
			if got, ok := has[name]; !ok || exact && got != value {
				return false
			}
		}
		return true
	}
	handle("GET /volumes", func(w http.ResponseWriter, r *http.Request) {
		var list volume.ListResponse
		for _, name := range slices.Sorted(maps.Keys(s.volumes)) {
			if labels := map[string]string{labelInstance: "it"}; name != "backups" && labelled(r, labels) {
				list.Volumes = append(list.Volumes, volume.Volume{Name: name, Labels: labels, Mountpoint: name})
			}
		}
		if f := s.listed; f != nil {
			s.listed = nil
			f()
		}
		answer(w, http.StatusOK, list)
	})
	handle("POST /volumes/create", func(w http.ResponseWriter, r *http.Request) {
		var in volume.Volume
		json.NewDecoder(r.Body).Decode(&in)
		if _, ok := s.volumes[in.Name]; !ok {
			s.volumes[in.Name] = ""
		}
		answer(w, http.StatusCreated, in)
	})
	users := func(name string) (names []string) {
		for _, c := range s.containers {
			if slices.ContainsFunc(c.Mounts, func(m container.MountPoint) bool { return m.Name == name }) {
				names = append(names, c.Name)
			}
		}
		return names
	}
	handle("DELETE /volumes/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if len(users(name)) > 0 {
			fail(w, http.StatusConflict)
			return
		}
		if s.volumes[name] != "" {
			s.t.Error("Docker removes a volume that is not empty:", name)
		}
		delete(s.volumes, name)
		w.WriteHeader(http.StatusNoContent)
	})
	handle("GET /containers/json", func(w http.ResponseWriter, r *http.Request) {
		var filters struct{ Volume map[string]bool }
		json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
		list := []container.Summary{}
		for _, c := range s.containers {
			uses := len(filters.Volume) == 0
			for name := range filters.Volume {
				uses = uses || slices.Contains(users(name), c.Name)
			}
			if uses && labelled(r, c.Config.Labels) {
				list = append(list, container.Summary{ID: c.ID, Names: []string{c.Name}, Labels: c.Config.Labels, State: c.State.Status, Mounts: c.Mounts})
			}
		}
		answer(w, http.StatusOK, list)
	})
	handle("POST /containers/create", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			container.Config
			HostConfig container.HostConfig
		}
		json.NewDecoder(r.Body).Decode(&in)
		name := r.URL.Query().Get("name")
		s.add(name, in.Labels, container.StateCreated)
		s.containers[name].Config.Cmd = in.Cmd
		for _, m := range in.HostConfig.Mounts {
			if m.Target == "/data" {
				s.containers[name].Mounts = append(s.containers[name].Mounts, container.MountPoint{Name: m.Source, Destination: m.Target, RW: !m.ReadOnly})
			}
		}
		answer(w, http.StatusCreated, container.CreateResponse{ID: name})
	})
	known := func(f func(http.ResponseWriter, *http.Request, *container.InspectResponse)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if c := s.containers[r.PathValue("name")]; c != nil {
				f(w, r, c)
				return
			}
			fail(w, http.StatusNotFound)
		}
	}
	handle("GET /containers/{name}/json", known(func(w http.ResponseWriter, _ *http.Request, c *container.InspectResponse) {
		answer(w, http.StatusOK, c)
	}))
	handle("DELETE /containers/{name}", known(func(w http.ResponseWriter, r *http.Request, _ *container.InspectResponse) {
		delete(s.containers, r.PathValue("name"))
		w.WriteHeader(http.StatusNoContent)
	}))
	handle("POST /containers/{name}/stop", known(func(w http.ResponseWriter, _ *http.Request, c *container.InspectResponse) {
		c.State.Status = container.StateExited
		w.WriteHeader(http.StatusNoContent)
	}))
	handle("POST /containers/{name}/start", known(func(w http.ResponseWriter, _ *http.Request, c *container.InspectResponse) {
		if len(c.Mounts) > 0 {
			s.volumes[c.Mounts[0].Name] = "half" // done or not is known only at the end
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	handle("POST /containers/{name}/wait", known(func(w http.ResponseWriter, r *http.Request, c *container.InspectResponse) {
		code := 0
		switch script := c.Config.Cmd[1]; {
		case (script == backupScript || script == restoreScript) && s.hang:
			s.mu.Unlock()
			<-r.Context().Done()
			s.mu.Lock()
		case script == restoreScript && c.Config.Cmd[3] == lost:
			code = unreadable
		case script == restoreScript:
			s.volumes[c.Mounts[0].Name] = "all of " + c.Config.Cmd[3]
		case script == emptyProgram:
			s.volumes[c.Mounts[0].Name] = ""
		}
		answer(w, http.StatusOK, map[string]int{"StatusCode": code})
	}))
	handle("GET /containers/{name}/logs", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusNotFound) }) // no networks
	return mux
}

// data is what opening the instance would show: the content of its home, or why it stays closed.
func (s *server) data(m *manager) string {
	s.t.Helper()
	home, err := m.home(context.Background(), "it")
	var no *managerapi.Error
	if errors.As(err, &no) && no.Code == managerapi.CodeRestore && no.Status == 503 {
		return "closed"
	}
	if err != nil {
		s.t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if home == "" {
		return "none"
	}
	return s.volumes[home]
}

// settled waits until the background is quiet and checks that nothing is left but these volumes, by how their names begin.
func (s *server) settled(what string, want ...string) {
	s.t.Helper()
	var got string
	calls := -1
	for range 500 {
		s.mu.Lock()
		quiet := s.calls == calls
		calls = s.calls
		names := slices.Sorted(maps.Keys(s.volumes))
		var others []string
		for name := range s.containers {
			if name != "ar-i-it" {
				others = append(others, name)
			}
		}
		s.mu.Unlock()
		s.last.discards.mu.Lock()
		listed := slices.Clone(s.last.discards.names)
		s.last.discards.mu.Unlock()
		names = slices.DeleteFunc(names, func(name string) bool { return name == "backups" })
		if quiet && len(others) == 0 && len(listed) == 0 && slices.EqualFunc(names, want, strings.HasPrefix) {
			return
		}
		got = strings.Join(names, " ") + ", containers " + strings.Join(others, " ") + ", listed " + strings.Join(listed, " ")
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Errorf("%s: left are %s", what, got)
}

// restore is the call of the API, which has the instance's lock. Without that, tidy would remove what it is filling.
func restore(t *testing.T, m *manager, file string) error {
	m.lock("it") <- struct{}{}
	defer func() { <-m.lock("it") }()
	return m.restore(t.Context(), "it", file)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Cut off at any call to Docker, before or after it took effect, a restore leaves all of the old data or all of the new,
// and a removal all of it or none. The next manager clears up the rest.
func TestCutOffAnywhere(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*manager) error
		done   string
	}{
		"restore": {func(m *manager) error { return restore(t, m, backupA) }, "all of " + backupA},
		"removal": {func(m *manager) error { return m.removeVolume(t.Context(), "it", "ar-v-it") }, "none"},
	} {
		for _, after := range []bool{false, true} {
			for n := 1; !t.Failed(); n++ {
				s := newServer(t)
				if name == "removal" {
					delete(s.containers, "ar-i-it")
				}
				m := s.manager()
				must(t, m.takeOver(t.Context()))
				s.settled(name, slices.DeleteFunc([]string{"ar-t-it-1", "ar-v-it"}, func(v string) bool { return name == "removal" && v == "ar-t-it-1" })...)
				s.mu.Lock()
				s.dieAt, s.after = s.calls+n, after
				s.mu.Unlock()
				err := c.change(m)
				died := false
				for i := 0; i < 200 && !died; i++ { // the background may still get to the call
					time.Sleep(time.Millisecond)
					s.mu.Lock()
					died = s.kept != nil
					s.mu.Unlock()
				}

				next := s.manager()
				must(t, next.takeOver(t.Context()))
				got := s.data(next)
				if got != "old" && got != c.done || !died && got != c.done {
					t.Errorf("%s cut off at call %d (after it %t), which said %v: %q", name, n, after, err, got)
				}
				var want []string
				s.mu.Lock()
				if _, there := s.containers["ar-i-it"]; there {
					want = append(want, "ar-t-it-1")
				}
				s.mu.Unlock()
				if got != "none" {
					want = append(want, "ar-v-it")
				}
				s.settled(name, want...)
				if !died {
					if n < 10 {
						t.Errorf("%s makes only %d calls", name, n)
					}
					break
				}
			}
		}
	}
}

// The background may finish removing the old home at any moment, also while a call is looking for the home. It is not
// one of two homes then, nor the only one after a removal: Docker would make it again, without a label.
func TestOldHomeGoesMeanwhile(t *testing.T) {
	for content, home := range map[string]string{"new": "ar-v-it--new", "none": ""} {
		s := newServer(t)
		m := s.manager()
		must(t, m.discards.change("", "ar-v-it"))
		if home != "" {
			s.volumes[home] = content
		}
		s.listed = func() {
			delete(s.volumes, "ar-v-it")
			must(t, m.discards.change("ar-v-it"))
		}
		if got, err := m.home(t.Context(), "it"); got != home || err != nil {
			t.Errorf("%s: home %q, %v", content, got, err)
		}
	}
}

// Each restore replaces the one before it, and one that fails changes nothing.
func TestRestoreTwice(t *testing.T) {
	s := newServer(t)
	m := s.manager()
	for _, file := range []string{backupA, backupB, lost} {
		err := restore(t, m, file)
		if want := "all of " + strings.Replace(file, lost, backupB, 1); s.data(m) != want || (err == nil) != (file != lost) {
			t.Errorf("%s: %q, %v", file, s.data(m), err)
		}
		s.settled(file, "ar-v-it--")
	}
}

// A restore does not begin on a nearly full disk, and stops when the disk gets there. The data stays, and the instance
// is not even stopped for one that does not begin.
func TestRestoreOnFullDisk(t *testing.T) {
	s := newServer(t)
	s.containers["ar-i-it"].State.Status = container.StateRunning
	m := s.manager()
	var mu sync.Mutex
	free := int64(1 << 30)
	m.disk = func() (managerapi.Limits, error) {
		mu.Lock()
		defer mu.Unlock()
		return managerapi.Limits{DiskFree: free, DiskTotal: 1 << 40}, nil
	}
	refused := func(what string) {
		t.Helper()
		var no *managerapi.Error
		if err := restore(t, m, backupA); !errors.As(err, &no) || no.Code != managerapi.CodeDisk {
			t.Errorf("%s: %v", what, err)
		}
		if got := s.data(m); got != "old" {
			t.Errorf("%s: %q", what, got)
		}
		s.settled(what, "ar-t-it-1", "ar-v-it")
	}
	refused("nearly full before")
	if s.containers["ar-i-it"].State.Status != container.StateRunning {
		t.Error("stopped for nothing")
	}
	free, s.hang = 1<<39, true
	time.AfterFunc(200*time.Millisecond, func() { mu.Lock(); defer mu.Unlock(); free = 1 << 30 })
	refused("nearly full meanwhile")
}

// Backups end while there is still room for starts: at 7 percent one does not begin, and one under way is stopped.
func TestBackupOnFullDisk(t *testing.T) {
	s := newServer(t)
	s.containers["ar-i-it"].State.Status = container.StateRunning
	m := s.manager()
	var free atomic.Int64
	free.Store(7 << 30)
	m.disk = func() (managerapi.Limits, error) {
		return managerapi.Limits{DiskFree: free.Load(), DiskTotal: 100 << 30}, nil
	}
	refused := func(what string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		var no *managerapi.Error
		if _, err := m.backup(ctx, "it"); !errors.As(err, &no) || no.Code != managerapi.CodeDisk {
			t.Errorf("%s: %v", what, err)
		}
		if err := m.diskFull(managerapi.StartLevel); err != nil {
			t.Errorf("%s: no instance starts: %v", what, err)
		}
	}
	refused("before")
	if s.containers["ar-i-it"].State.Status != container.StateRunning {
		t.Error("stopped for nothing")
	}
	s.containers["ar-i-it"].State.Status = container.StateExited
	free.Store(50 << 30)
	s.hang = true
	time.AfterFunc(200*time.Millisecond, func() { free.Store(7 << 30) })
	refused("meanwhile")
	s.hang = false
	must(t, restore(t, m, backupA)) // has the level of starts
}

// Without its file, or with a damaged one, the manager still knows every home, except where it was lost in the middle of
// a change: that instance stays closed until a backup is restored.
func TestLostFile(t *testing.T) {
	for what, lose := range map[string]func(file string) error{
		"missing": os.Remove,
		"damaged": func(file string) error { return os.WriteFile(file, []byte(`["ar-v-`), 0o600) },
	} {
		s := newServer(t)
		m := s.manager()
		must(t, restore(t, m, backupA))
		s.settled(what, "ar-v-it--")
		must(t, lose(s.file))
		m = s.manager()
		must(t, m.takeOver(t.Context()))
		if got := s.data(m); got != "all of "+backupA {
			t.Errorf("%s: %q", what, got)
		}
		s.settled(what, "ar-v-it--")

		s = newServer(t)
		m = s.manager()
		must(t, m.discards.change("", "ar-v-it--new"))
		s.volumes["ar-v-it--new"] = "half"
		if got := s.data(m); got != "old" {
			t.Error("while it is filled:", got)
		}
		must(t, lose(s.file))
		m = s.manager()
		must(t, m.takeOver(t.Context()))
		if got := s.data(m); got != "closed" {
			t.Errorf("%s halfway: %q", what, got)
		}
		if _, err := m.ensure(t.Context(), "it"); err == nil {
			t.Error("opened")
		}
		if _, err := m.backup(t.Context(), "it"); err == nil {
			t.Error("backed up")
		}
		must(t, restore(t, m, backupB))
		if got := s.data(m); got != "all of "+backupB {
			t.Errorf("%s halfway, then restored: %q", what, got)
		}
		s.settled(what, "ar-v-it--")
	}
	// lost during a first restore, or a removal, there is only the one volume: what was at work on it tells
	for what, rw := range map[string]bool{"half": true, "old": false} { // a backup only reads
		s := newServer(t)
		s.volumes["ar-v-it"] = what
		s.add("ar-h-X", map[string]string{labelMeasure: "1"}, container.StateExited)
		s.containers["ar-h-X"].Mounts = []container.MountPoint{{Name: "ar-v-it", Destination: "/data", RW: rw}}
		for range 2 { // also for the manager after that, without the container
			m := s.manager()
			must(t, m.takeOver(t.Context()))
			if got := s.data(m); got != map[bool]string{true: "closed", false: "old"}[rw] {
				t.Errorf("%s: %q", what, got)
			}
			s.settled(what, map[bool][]string{true: {"ar-t-it-1", "ar-v-it", "ar-v-it--"}, false: {"ar-t-it-1", "ar-v-it"}}[rw]...)
		}
	}

	s := newServer(t)
	m := s.manager()
	must(t, os.Mkdir(s.file, 0o700)) // there, but it can't be read
	if err := m.takeOver(t.Context()); err == nil {
		t.Error("began without its list")
	}
}

// The manager starts also where it can't write its list, as on a full disk.
func TestStartWithoutWriting(t *testing.T) {
	s := newServer(t)
	must(t, os.WriteFile(s.file, []byte(`["ar-v-it--gone"]`), 0o600))
	m := s.manager()
	must(t, os.Mkdir(s.file+".tmp", 0o700)) // in the way of the new file
	must(t, m.takeOver(t.Context()))
	if got := s.data(m); got != "old" {
		t.Error(got)
	}
	s.settled("start", "ar-t-it-1", "ar-v-it")
}

// After a restore someone went back to a version until 2026-12, which knows no list and only the volume ar-v-it, and
// people worked in that. Nothing of it is deleted at the next update.
func TestOlderVersionUsedDiscardedVolume(t *testing.T) {
	s := newServer(t) // its container uses ar-v-it
	s.volumes["ar-v-it"], s.volumes["ar-v-it--new"] = "work since", "all of "+backupA
	must(t, os.WriteFile(s.file, []byte(`["ar-v-it"]`), 0o600))
	for range 2 {
		m := s.manager()
		must(t, m.takeOver(t.Context()))
		if got := s.data(m); got != "closed" {
			t.Errorf("%q", got)
		}
		s.settled("back and forward", "ar-t-it-1", "ar-v-it", "ar-v-it--new")
	}
	if s.volumes["ar-v-it"] != "work since" {
		t.Error("the work since is gone")
	}
}

// What versions until 2026-12 left when they were cut off by the update.
func TestTakeOverOldVersion(t *testing.T) {
	old := func(task, file string) *server {
		s := newServer(t)
		s.volumes["ar-v-it"] = "a mix"
		s.add("ar-h-it", map[string]string{labelInstance: "it", "agentruntime.helper": task, "agentruntime.file": file}, container.StateExited, "ar-v-it")
		return s
	}
	s := old("restore", backupA)
	m := s.manager()
	must(t, m.takeOver(t.Context()))
	if got := s.data(m); got == "a mix" {
		t.Error("half restored data was opened")
	}
	s.settled("restore", "ar-v-it--")
	if got := s.data(m); got != "all of "+backupA {
		t.Error("restore:", got)
	}

	// its backup is gone: closed, also for the next manager and without the container
	s = old("restore", lost)
	for range 2 {
		m = s.manager()
		must(t, m.takeOver(t.Context()))
		if got := s.data(m); got != "closed" {
			t.Error("restore of a lost backup:", got)
		}
		s.settled("lost", "ar-t-it-1", "ar-v-it", "ar-v-it--")
	}
	must(t, restore(t, m, backupB))
	if got := s.data(m); got != "all of "+backupB {
		t.Error("another backup:", got)
	}
	s.settled("another backup", "ar-v-it--")

	s = old("backup", backupA)
	m = s.manager()
	must(t, m.takeOver(t.Context()))
	s.settled("backup", "ar-t-it-1", "ar-v-it")
	if got := s.data(m); got != "a mix" {
		t.Error("backup:", got)
	}

	// a removal, begun or not
	for state, want := range map[container.ContainerState]string{container.StateExited: "none", container.StateCreated: "old"} {
		s = newServer(t)
		delete(s.volumes, "ar-t-it-1")
		s.add("ar-i-it", map[string]string{"agentruntime.remove": "ar-v-it"}, state)
		m = s.manager()
		must(t, m.takeOver(t.Context()))
		if got := s.data(m); got != want {
			t.Errorf("removal %s: %q", state, got)
		}
		s.settled("removal", slices.Repeat([]string{"ar-v-it"}, map[string]int{"none": 0, "old": 1}[want])...)
	}
}

// While one of these goes on, an instance that does not answer is no failure, and what was measured before is gone.
func TestVolumeCallsAreNotedAsChanges(t *testing.T) {
	for name, call := range map[string]func(*managerapi.Client) error{
		"backup":  func(c *managerapi.Client) error { _, err := c.Backup(t.Context(), "it"); return err },
		"restore": func(c *managerapi.Client) error { return c.Restore(t.Context(), "it", backupA) },
		"removal": func(c *managerapi.Client) error { return c.RemoveVolume(t.Context(), "it", "ar-v-it--other") },
	} {
		s := newServer(t)
		s.volumes["ar-v-it--other"] = "other"
		m := s.manager()
		m.secret = keys.Secret(strings.Repeat("s", 32))
		must(t, m.discards.change("", "ar-v-it--other")) // so that there is one home
		m.health.now = map[string]managerapi.Health{"it": {}}
		noted := false
		s.listed = func() {
			m.health.mu.Lock()
			defer m.health.mu.Unlock()
			noted = m.health.changes[change{"it", false}].After(time.Now()) && len(m.health.now) == 0
		}
		api := httptest.NewServer(m.handler())
		if err := call(&managerapi.Client{BaseURL: api.URL, Token: m.secret.Manager()}); err != nil || !noted {
			t.Errorf("%s: noted %t, %v", name, noted, err)
		}
		api.Close()
	}
}

func TestRemoveVolumeRefuses(t *testing.T) {
	s := newServer(t)
	m := s.manager()
	for name, why := range map[string]string{"ar-v-it": "uses it", "ar-v-other": "not a volume"} {
		if err := m.removeVolume(t.Context(), "it", name); err == nil || !strings.Contains(err.Error(), why) {
			t.Error(name, err)
		}
	}
	if got := s.data(m); got != "old" {
		t.Error(got)
	}
}

package manager

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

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

// An old volume has no limit of the filesystem's own, so the setting applies to it, and only edge acts on it.
func TestUsage(t *testing.T) {
	var args []string
	vol := func(name, id, size string) volume.Volume {
		v := volume.Volume{Name: name, Mountpoint: "/var/lib/docker/volumes/" + name + "/_data", Labels: map[string]string{labelInstance: id}}
		if size != "" {
			v.Options = map[string]string{"size": size}
		}
		return v
	}
	m := &manager{config: config{diskLimit: 2000, image: "i"}, docker: fakeDocker(t, map[string]http.HandlerFunc{
		"GET /volumes": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusOK, volume.ListResponse{Volumes: []volume.Volume{
				vol("ar-v-old", "old", ""), vol("ar-t-old-x1", "old", "1000"),
				vol("ar-v-new", "new", "1000"), vol("ar-v-other", "other", ""),
			}})
		},
		"POST /containers/create": func(w http.ResponseWriter, r *http.Request) {
			var in struct{ Cmd []string }
			json.NewDecoder(r.Body).Decode(&in)
			args = in.Cmd
			answer(w, http.StatusCreated, map[string]string{"Id": "c"})
		},
		"POST /containers/{id}/start": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"POST /containers/{id}/wait": func(w http.ResponseWriter, _ *http.Request) {
			answer(w, http.StatusOK, map[string]int{"StatusCode": 0})
		},
		"GET /containers/{id}/logs": func(w http.ResponseWriter, _ *http.Request) {
			// What the script prints: a volume with a limit that holds, two without, one not reached in time.
			out := "ar-v-old 0 3000\nar-t-old-x1 1 500\nar-v-new 1 -1\n"
			header := [8]byte{1}
			binary.BigEndian.PutUint32(header[4:], uint32(len(out)))
			w.Write(append(header[:], out...))
		},
		"DELETE /containers/{id}": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"GET /containers/json":    func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, []any{}) },
	})}
	got, err := m.usage(t.Context(), []string{"old", "new"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"soft", "ar-v-old:0", "ar-t-old-x1:1000", "ar-v-new:1000"}; !slices.Equal(args, want) {
		t.Error("measured:", args)
	}
	old := managerapi.Usage{
		Home: managerapi.VolumeUsage{Used: 3000, Limit: 2000},
		Tmp:  managerapi.VolumeUsage{Used: 500, Limit: 1000, Enforced: true},
	}
	if got["old"] != old || got["new"].Home != (managerapi.VolumeUsage{Used: -1, Limit: 1000, Enforced: true}) || len(got) != 2 {
		t.Errorf("%+v", got)
	}
	if v, over := got["old"].Over(); !over || v != old.Home {
		t.Error("an old volume over the setting is not over its limit")
	}
	if _, over := got["new"].Over(); over {
		t.Error("an enforced one is")
	}
}

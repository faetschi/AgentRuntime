package manager

import (
	"archive/tar"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfig(t *testing.T) {
	c, err := configFromEnv(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.maxRunning != 20 || c.memory != 4096<<20 || c.nanoCPUs != 2e9 || c.pids != 1024 || c.pool.String() != "10.200.0.0/16" || c.diskLimit != 20<<30 || c.image != "agentruntime-instance:dev" {
		t.Errorf("defaults: %+v", c)
	}
	c, err = configFromEnv(env(map[string]string{"AGENTRUNTIME_INSTANCE_CPUS": "0.5", "AGENTRUNTIME_INSTANCE_MEMORY_MB": "512"}))
	if err != nil || c.nanoCPUs != 5e8 || c.memory != 512<<20 {
		t.Errorf("limits: %+v %v", c, err)
	}
	if c, err = configFromEnv(env(map[string]string{"AGENTRUNTIME_INSTANCE_DISK_GB": "0"})); err != nil || c.diskLimit != 0 {
		t.Errorf("no disk limit: %d %v", c.diskLimit, err)
	}
	for name, bad := range map[string]string{
		"AGENTRUNTIME_INSTANCE_DISK_GB": "-1",
		"AGENTRUNTIME_MAX_RUNNING":      "0", "AGENTRUNTIME_INSTANCE_MEMORY_MB": "-1", "AGENTRUNTIME_INSTANCE_CPUS": "NaN",
		"AGENTRUNTIME_INSTANCE_PIDS": "x", "AGENTRUNTIME_SUBNET_POOL": "10.0.0.0/30", "AGENTRUNTIME_OPENCODE_PLAN": "max",
	} {
		if _, err := configFromEnv(env(map[string]string{name: bad})); err == nil {
			t.Errorf("%s=%s accepted", name, bad)
		}
	}
}

func TestDefaultModel(t *testing.T) {
	gateway := aikeys.Key{Provider: aikeys.Gateway, Use: []string{"openai", "ollama/llama3:8b"}}
	for _, tc := range []struct {
		want     string
		key      aikeys.Key
		provider string // "" for Pi Roam's own choice
	}{
		{"anthropic/claude-haiku-5-5", aikeys.Key{Provider: aikeys.Anthropic}, "pi.providers.anthropic:anthropic"},
		{"anthropic/claude-haiku-5-5", aikeys.Key{Provider: aikeys.OpenCode}, ""},
		{"anthropic/claude-haiku-5-5", aikeys.Key{}, ""},
		{"anthropic/claude-haiku-5-5", gateway, ""},
		{"openai/gpt-5", gateway, "pi.providers.openai:openai"},
		{"ollama/llama3:8b", gateway, "pi.providers.compatible:gw-ollama"},
		{"ollama/other", gateway, ""},
		{"gateway/x", gateway, ""},
	} {
		got := defaultModel(tc.want, tc.key)
		ok := strings.Contains(got, `{"thing":"`+tc.provider+`"}`)
		if tc.provider == "" {
			ok = strings.Contains(got, `"value":{"model":null}`)
		}
		if !ok {
			t.Errorf("%s with %+v: %s", tc.want, tc.key, got)
		}
	}
	for _, want := range []string{"", "anthropic/claude-haiku-5-5"} {
		cfg, _ := configFromEnv(env(map[string]string{"AGENTRUNTIME_DEFAULT_MODEL": want}))
		m := &manager{config: cfg, secret: keys.Secret("0123456789012345678901234567890123")}
		m.aiKeys.Dir = t.TempDir()
		files, err := m.files("it")
		if err != nil {
			t.Fatal(err)
		}
		written := slices.ContainsFunc(files, func(f file) bool { return f.path == "etc/pi/pi.d/default-model.json" })
		if written != (want != "") {
			t.Errorf("%q: drop-in written: %v", want, written)
		}
	}
	for _, bad := range []string{"claude-haiku-5-5", "anthropic", "anthropic/", "/x", "Anthropic/x", "anthropic/a b"} {
		if _, err := configFromEnv(env(map[string]string{"AGENTRUNTIME_DEFAULT_MODEL": bad})); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestFreeSubnet(t *testing.T) {
	pool := netip.MustParsePrefix("10.200.0.0/27")
	p := func(s ...string) (out []netip.Prefix) {
		for _, v := range s {
			out = append(out, netip.MustParsePrefix(v))
		}
		return out
	}
	for _, tc := range []struct {
		used []netip.Prefix
		want string
	}{
		{nil, "10.200.0.0/29"},
		{p("10.200.0.0/29", "172.17.0.0/16", "fd00::/64"), "10.200.0.8/29"},
		{p("10.200.0.0/28"), "10.200.0.16/29"},
		{p("10.200.0.10/32", "10.200.0.0/29"), "10.200.0.16/29"},
		{p("10.200.0.0/16"), ""},
	} {
		got, ok := freeSubnet(pool, tc.used)
		if ok != (tc.want != "") || (ok && got.String() != tc.want) {
			t.Errorf("used %v: got %v %v, want %q", tc.used, got, ok, tc.want)
		}
	}
}

func TestValidBackupFile(t *testing.T) {
	const stamp = "-20261228T101500.123Z.tar.gz"
	if !validBackupFile("it", "it"+stamp) {
		t.Error("own file refused")
	}
	for _, bad := range []string{
		"", "it", "legal" + stamp, "it-2" + stamp, "../it" + stamp, "/backup/it" + stamp,
		"it" + stamp + ".tmp", "it-../../etc/passwd", "it" + stamp + "\n",
	} {
		if validBackupFile("it", bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

// What tar said on a full volume, and for a path it can't unpack.
func TestDiskFullOutput(t *testing.T) {
	for output, want := range map[string]bool{
		"tar: ./more: Wrote only 3584 of 10240 bytes":    true,
		"gzip: stdout: No space left on device":          true,
		"tar: ./nnnn/f: Cannot open: File name too long": false,
	} {
		if got := (exitError{2, output}).diskFull(); got != want {
			t.Errorf("%q: %t", output, got)
		}
	}
}

func TestParseWorkers(t *testing.T) {
	for out, want := range map[string]int{
		"running\n  pid             7\n  workers         none\n  version         1\n": 0,
		"running\n  workers         41\n":                                             1,
		"running\n  workers         41 57 90\n":                                       3,
		"running\n  workers         unknown\n":                                        -1,
		"running\n  workers\n":                                                        -1,
		"not running\n":                                                               -1,
		"":                                                                            -1,
		"running\n  data directory  /x workers\n  workers 9\n":                        1,
	} {
		if got := parseWorkers(out); got != want {
			t.Errorf("%q: got %d, want %d", out, got, want)
		}
	}
}

func TestCountPrograms(t *testing.T) {
	titles := []string{"UID", "PID", "PPID", "C", "STIME", "TTY", "TIME", "CMD"}
	run := func(pid, parent, command string) []string {
		return []string{"1000", pid, parent, "0", "10:00", "?", "00:00:00", command}
	}
	idle := [][]string{run("1", "9", "/sbin/docker-init -- /usr/local/bin/agentruntime-start"), run("2", "1", "node /usr/local/bin/pi-roam server")}
	terminal := append(slices.Clone(idle), run("3", "2", "/opt/x/pi-env serve --token 12"), run("4", "1", "/opt/x/pi-env hold"))
	for name, c := range map[string]struct {
		more [][]string
		want int
	}{
		"none":                       {nil, 0},
		"a shell that waits":         {[][]string{run("5", "4", "-bash")}, 0},
		"with its path and options":  {[][]string{run("5", "4", "/bin/bash --login -i")}, 0},
		"a build in it":              {[][]string{run("5", "4", "-bash"), run("6", "5", "make")}, 2},
		"a script":                   {[][]string{run("5", "4", "bash build.sh")}, 1},
		"a command":                  {[][]string{run("5", "4", "bash -c while :; do :; done")}, 1},
		"a shell not in a terminal":  {[][]string{run("5", "1", "bash")}, 1},
		"a finished one":             {[][]string{run("5", "1", "[sleep] <defunct>")}, 0},
		"one finished in a terminal": {[][]string{run("5", "4", "-bash"), run("6", "5", "[make] <defunct>")}, 0},
		"another program":            {[][]string{run("5", "1", "vim")}, 1},
	} {
		if got := countPrograms(titles, append(slices.Clone(terminal), c.more...)); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	if got := countPrograms(titles, idle); got != 0 {
		t.Error("unused:", got)
	}
	// A ps with other columns: everything counts.
	if got := countPrograms([]string{"PID", "COMMAND"}, [][]string{{"1", "init"}, {"2", "node"}, {"3", "bash"}}); got != 1 {
		t.Error("other columns:", got)
	}
}

func TestSpecAndFiles(t *testing.T) {
	cfg, _ := configFromEnv(env(map[string]string{"AGENTRUNTIME_COMPANY_AI": "1", "AGENTRUNTIME_OPENCODE_PLAN": "go"}))
	m := &manager{config: cfg, secret: keys.Secret("0123456789012345678901234567890123")}
	m.aiKeys.Dir = t.TempDir()
	files := func(id string) []file {
		t.Helper()
		f, err := m.files(id)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	s := m.spec("it", "ar-v-it", "sha256:a", "n1")
	h := s.HostConfig
	if s.Name != "ar-i-it" || s.Config.User != "1000:1000" || h.CapDrop[0] != "ALL" || !slices.Contains(h.SecurityOpt, "no-new-privileges") ||
		!*h.Init || h.Memory != h.MemorySwap || *h.PidsLimit != 1024 || h.Privileged || h.PortBindings != nil {
		t.Errorf("hardening: %+v %+v", s.Config, h)
	}
	before := configHash(s, files("it"))
	if before != configHash(m.spec("it", "ar-v-it", "sha256:a", "n1"), files("it")) {
		t.Error("hash is not stable")
	}
	for _, other := range []string{
		configHash(m.spec("it", "ar-v-it", "sha256:b", "n1"), files("it")),
		configHash(m.spec("it", "ar-v-it", "sha256:a", "n2"), files("it")),
		configHash(m.spec("it", "ar-v-it--x", "sha256:a", "n1"), files("it")),
		configHash(s, files("legal")),
	} {
		if other == before {
			t.Error("hash missed a change")
		}
	}

	if err := m.aiKeys.Assign("legal", aikeys.None); err != nil {
		t.Fatal(err)
	}
	if len(files("legal")) != 2 || len(files("it")) != 3 || !strings.Contains(files("it")[2].content, "egress:3129/opencode-go") {
		t.Error("models.json does not follow the instance's AI key")
	}

	if err := errors.Join(
		m.aiKeys.Set("team", aikeys.Key{Provider: aikeys.Gateway, Secret: "sk-bf-virtual", Use: []string{"anthropic", "azure/gpt-x", "azure/gpt-y"}}),
		m.aiKeys.Assign("legal", "team"),
	); err != nil {
		t.Fatal(err)
	}
	want := `{"providers":{"anthropic":{"baseUrl":"http://egress:3129/gateway/anthropic","apiKey":"!cat /run/agentruntime/llm-token"},` +
		`"gw-azure":{"baseUrl":"http://egress:3129/gateway/openai","api":"openai-completions","apiKey":"!cat /run/agentruntime/llm-token",` +
		`"headers":{"x-model-provider":"azure"},"models":[{"id":"gpt-x"},{"id":"gpt-y"}]}}}` + "\n"
	if got := files("legal")[2].content; got != want {
		t.Error("models.json for a gateway key:", got)
	}
	if err := m.aiKeys.Assign("legal", aikeys.None); err != nil {
		t.Fatal(err)
	}

	r, err := archive(files("it"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tr := tar.NewReader(r); ; {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		want := int64(0o444)
		if hdr.Typeflag == tar.TypeDir {
			want = 0o755
		}
		if hdr.Uid != 0 || hdr.Gid != 0 || hdr.Mode != want {
			t.Errorf("%s: %d %d %o", hdr.Name, hdr.Uid, hdr.Gid, hdr.Mode)
		}
		names = append(names, hdr.Name)
	}
	if len(names) != 5 || names[4] != "etc/pi/models.json" {
		t.Errorf("files: %v", names)
	}
}

func TestAuth(t *testing.T) {
	m := &manager{secret: keys.Secret("0123456789012345678901234567890123")}
	h := m.handler()
	for _, tc := range []struct {
		path, auth string
		want       int
	}{
		{"/healthz", "", 200},
		{"/v1/instances/it", "", 401},
		{"/v1/instances/it", "Bearer x", 401},
		{"/v1/instances/A_b", "Bearer " + m.secret.Manager(), 400},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s: %d, want %d", tc.path, w.Code, tc.want)
		}
	}
}

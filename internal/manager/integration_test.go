//go:build integration

// Runs against the local Docker: go test -tags integration ./internal/manager/
package manager

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

var standIn = map[string]string{
	"Dockerfile": `FROM node:22-bookworm-slim
RUN userdel -r node && useradd -u 1000 -m -d /home/pi pi
COPY server.js /opt/server.js
COPY --chmod=755 pi-roam /usr/local/bin/pi-roam
COPY --chmod=755 find /opt/fake/find
USER pi
WORKDIR /home/pi
CMD ["node", "/opt/server.js"]
`,
	"server.js": `require('http').createServer((q, s) => {
  s.statusCode = q.headers.host === 'pi.agentruntime.internal' ? 200 : 403; s.end('ok')
}).listen(8799, '0.0.0.0')
process.on('SIGTERM', () => process.exit(0))
`,
	"pi-roam": "#!/bin/sh\nprintf 'running\\n  pid             1\\n  workers         %s\\n' \"$(cat /home/pi/workers 2>/dev/null || echo none)\"\n",
	"find":    "#!/bin/sh\nprintf \"$FOUND\"\nexit $EXIT\n",
}

// dial prints "open" or the error code of a TCP connection attempt.
const dial = `const s=require('net').connect({host:process.argv[1],port:+process.argv[2]});
const done=r=>{console.log(r);process.exit(0)};
s.on('connect',()=>done('open'));s.on('error',e=>done(e.code));setTimeout(()=>done('TIMEOUT'),3000)`

func TestIntegration(t *testing.T) {
	ctx := context.Background()
	docker, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer docker.Close()
	if _, err := docker.ContainerInspect(ctx, "agentruntime-manager", client.ContainerInspectOptions{}); err == nil {
		t.Fatal("AgentRuntime runs on this machine: its manager would attach its own edge and egress to the test's instances")
	}

	run := "zt" + strings.ToLower(rand.Text())[:6]
	image := run + "-image:test"
	dir := t.TempDir()
	for name, content := range standIn {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("docker", "build", "-q", "-t", image, dir).CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	m := &manager{
		docker: docker, places: make(chan struct{}, measuresAtOnce),
		secret: keys.Secret("integration-test-secret-0123456789"),
		config: config{
			image: image, backupVolume: run + "-backups", edge: run + "-edge", egress: run + "-egress",
			aiKeys: aikeys.Store{Dir: t.TempDir(), Default: aikeys.Key{Provider: aikeys.OpenCode, Secret: "1"}}, maxRunning: 10,
			memory: 256 << 20, nanoCPUs: 1e9, pids: 256, diskLimit: 1 << 30,
			pool: netip.MustParsePrefix("10.231.77.0/24"),
		},
	}
	ids := []string{run + "-a", run + "-b", run + "-c"}
	a, b, c := ids[0], ids[1], ids[2]
	hungry := run + "-d" // runs out of memory
	// goes waits until a volume of temporary files is removed, which nothing else waits for.
	goes := func(name string) {
		t.Helper()
		for range 60 {
			if _, err := docker.VolumeInspect(ctx, name, client.VolumeInspectOptions{}); err != nil {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		t.Error("the old /tmp volume is left: ", name)
	}
	t.Cleanup(func() {
		for _, id := range append(ids, hungry) {
			if err := m.remove(ctx, id); err != nil {
				t.Errorf("cleanup %s: %v", id, err)
			}
			tmp, _ := m.tmpVolumes(ctx, id)
			for _, v := range tmp {
				goes(v.Name)
			}
			left, _ := m.helpers(ctx, labelInstance+"="+id)
			for _, h := range left {
				docker.ContainerRemove(ctx, h.ID, client.ContainerRemoveOptions{Force: true})
			}
			docker.VolumeRemove(ctx, managerapi.VolumeName(id), client.VolumeRemoveOptions{})
		}
		for _, name := range []string{m.edge, m.egress} {
			docker.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true})
		}
		docker.VolumeRemove(ctx, m.backupVolume, client.VolumeRemoveOptions{})
		docker.ImageRemove(ctx, image, client.ImageRemoveOptions{})
	})

	// stand-ins for edge and egress, on the default bridge like services with a way out
	peer := func(name string) {
		t.Helper()
		docker.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true})
		// only Docker Desktop knows host.docker.internal by itself; the host targets below need it
		host := &container.HostConfig{ExtraHosts: []string{"host.docker.internal:host-gateway"}}
		if _, err := docker.ContainerCreate(ctx, client.ContainerCreateOptions{Name: name, Config: &container.Config{Image: image}, HostConfig: host}); err != nil {
			t.Fatal(err)
		}
		if _, err := docker.ContainerStart(ctx, name, client.ContainerStartOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	peer(m.edge)
	peer(m.egress)

	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	api := &managerapi.Client{BaseURL: srv.URL, Token: m.secret.Manager()}

	sh := func(name, script string) string {
		t.Helper()
		out, code, err := m.exec(ctx, name, 30*time.Second, "sh", "-c", script)
		if err != nil {
			t.Fatalf("exec %q: %v", script, err)
		}
		return strings.TrimSpace(out) + map[bool]string{true: "", false: fmt.Sprintf(" [exit %d]", code)}[code == 0]
	}
	connect := func(from, host string, port int) string {
		t.Helper()
		out, _, err := m.exec(ctx, from, 30*time.Second, "node", "-e", dial, host, fmt.Sprint(port))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	inspect := func(name string) *container.InspectResponse {
		t.Helper()
		i, err := m.inspect(ctx, name)
		if err != nil || i == nil {
			t.Fatalf("inspect %s: %v", name, err)
		}
		return i
	}
	ip := func(name, net string) string {
		t.Helper()
		ep := inspect(name).NetworkSettings.Networks[net]
		if ep == nil {
			t.Fatalf("%s is not on %s", name, net)
		}
		return ep.IPAddress.String()
	}
	ensure := func(id string) managerapi.Status {
		t.Helper()
		s, err := api.Ensure(ctx, id)
		if err != nil {
			t.Fatalf("ensure %s: %v", id, err)
		}
		return s
	}

	// a caller that goes away leaves nothing half made
	gone, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = api.Ensure(gone, a)
	cancel()
	t.Logf("abandoned ensure: %v", err)

	first := ensure(a)
	if first.State != managerapi.Running || first.StartedAt == "" || first.Workers != -1 {
		t.Fatalf("first ensure: %+v", first)
	}
	an := managerapi.ContainerName(a)
	id1 := inspect(an).ID
	if again := ensure(a); again.StartedAt != first.StartedAt || inspect(an).ID != id1 {
		t.Errorf("second ensure changed the instance: %+v", again)
	}
	ensure(b)
	bn := managerapi.ContainerName(b)

	i := inspect(an)
	if h := i.HostConfig; i.Config.User != "1000:1000" || h.CapDrop[0] != "ALL" || h.Memory != m.memory || h.MemorySwap != m.memory || h.NanoCPUs != m.nanoCPUs || *h.PidsLimit != m.pids || !*h.Init {
		t.Errorf("hardening: %+v", h)
	}
	if got := sh(an, `grep -E '^(CapEff|NoNewPrivs)' /proc/self/status | awk '{print $2}' | tr '\n' ' '; id -u; cat /proc/1/comm`); got != "0000000000000000 1 1000\ndocker-init" {
		t.Errorf("process: %q", got)
	}

	// health: real numbers, without the page cache
	watching, unwatch := context.WithCancel(ctx)
	defer unwatch()
	go m.watchHealth(watching)
	health := func(id string) managerapi.Health {
		t.Helper()
		if err := api.Answered(ctx, id, managerapi.Answer{OK: true, MS: 1}); err != nil {
			t.Fatal(err)
		}
		all, err := api.Health(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return all[id]
	}
	fresh := health(a)
	sh(an, "head -c 150M /dev/zero > /tmp/cached; cat /tmp/cached /tmp/cached /tmp/cached | wc -c")
	cached := health(a)
	sh(an, "rm /tmp/cached")
	if fresh.Memory < 1<<20 || fresh.MemoryLimit != m.memory || fresh.StartedAt != first.StartedAt || fresh.OutOfMemory != "" || cached.Memory > fresh.Memory+75<<20 {
		t.Errorf("health: %+v, with a file in the cache %+v", fresh, cached)
	}
	t.Logf("health: %+v, with a file in the cache %+v", fresh, cached)

	// A program runs out of memory. In an instance of its own: Linux 7.0 often kills the main process too.
	ensure(hungry)
	m.exec(ctx, managerapi.ContainerName(hungry), time.Minute, "sh", "-c",
		`echo 1000 > /proc/self/oom_score_adj; exec node -e 'const all = []; for (;;) all.push(Buffer.alloc(8 << 20, 1))'`)
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		m.health.mu.Lock()
		at := m.health.oom[hungry]
		m.health.mu.Unlock()
		if at != "" {
			t.Logf("out of memory %s, then %+v", at, inspect(managerapi.ContainerName(hungry)).State)
			break
		}
		if time.Now().After(deadline) {
			t.Error("nobody noticed that memory ran out")
			break
		}
	}
	if err := api.Remove(ctx, hungry); err != nil {
		t.Error(err)
	}

	// files
	files := "/run/agentruntime /run/agentruntime/bridge-key /run/agentruntime/llm-token /etc/pi /etc/pi/models.json"
	want := "0 0 755\n0 0 444\n0 0 444\n0 0 755\n0 0 444"
	if got := sh(an, "stat -c '%u %g %a' "+files); got != want {
		t.Errorf("files:\n%s", got)
	}
	if got := sh(an, `for f in /run/agentruntime/bridge-key /etc/pi/models.json; do (echo x >> $f) 2>/dev/null && echo W; rm -f $f 2>/dev/null && echo D; done; touch /etc/pi/x /run/agentruntime/x 2>/dev/null && echo C; true`); got != "" {
		t.Errorf("user could change files: %q", got)
	}
	if got := sh(an, "cat /run/agentruntime/llm-token"); got != m.secret.LLMToken(a) {
		t.Error("wrong token")
	}

	// /tmp is a volume of its own, made for this container and writable like any /tmp
	tmpOf := func(name string) string {
		t.Helper()
		for _, mnt := range inspect(name).Mounts {
			if mnt.Destination == "/tmp" {
				return mnt.Name
			}
		}
		t.Fatal(name, "has no /tmp volume")
		return ""
	}
	if got := sh(an, "stat -c %a /tmp; echo x > /tmp/t && cat /tmp/t"); got != "1777\nx" {
		t.Errorf("/tmp: %q", got)
	}
	tmp1 := tmpOf(an)
	if !strings.HasPrefix(tmp1, managerapi.TmpVolumeName(a)+"-") {
		t.Errorf("/tmp is %s", tmp1)
	}

	// seccomp: a file's owner may not change the project it counts for, and other ioctl commands work
	if runtime.GOOS == "linux" { // where the manager has the profile
		if got := sh(an, `perl -e 'open F, "."; for (0x401c5820, 0x40086602, 0x40046602, 0x5401) { $x = "\0" x 64; print ioctl(F, $_, $x) ? 0 : $!+0, " " }'`); got != "1 1 1 25" {
			t.Errorf("ioctl errors: %q", got)
		}
	}

	// measuring counts also what the user closed to others, a file with two names once, and says whether the server
	// holds the limit
	files0, err := strconv.ParseInt(sh(an, "find . | wc -l"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	sh(an, "mkdir hidden && head -c 5000000 /dev/urandom > hidden/f && ln hidden/f hidden/g && chmod 000 hidden; head -c 3000000 /dev/urandom > /tmp/big")
	home, err := docker.VolumeInspect(ctx, managerapi.VolumeName(a), client.VolumeInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	quota := home.Volume.Options["size"] != "" // only on XFS with pquota
	use, err := api.Usage(ctx, a, b, c)
	if err != nil {
		t.Fatal(err)
	}
	if u := use[a]; u.Home.Used < 5e6 || u.Home.Used > 6e6 || u.Home.Files != files0+2 || u.Tmp.Used < 3e6 || u.Home.Limit != 1<<30 || u.Home.Enforced != quota || u.Tmp.Enforced != quota {
		t.Errorf("use of a: %+v, quota %t", u, quota)
	}
	if _, has := use[c]; has || len(use) != 2 {
		t.Errorf("use: %+v", use)
	}
	// Docker limits no number of files. Counting ends with the first one over the limit.
	sh(an, "mkdir /tmp/many && cd /tmp/many && seq 140000 | xargs touch")
	if use, err = api.Usage(ctx, a); err != nil {
		t.Fatal(err)
	}
	if v, over := use[a].Over(); !over || v != use[a].Tmp || v.Files != 1<<30/managerapi.BytesPerFile+1 {
		t.Errorf("too many files: %+v", use)
	}
	// a count that broke off only counts if it is over the limit, which is 4 files or 32 KB here
	for _, c := range []struct{ found, exit, want string }{
		{`d 2 1:1 0\nf 1 1:2 8\n`, "0", "x 0 4096 2"},
		{`d 2 1:1 0\nf 1 1:2 8\n`, "1", "x 0 -1 -1"},
		{``, "1", "x 0 -1 -1"},
		{`d 2 1:1 0\nf 1 1:2 65\n`, "1", "x 0 33280 2"},
		{`d 2 1:1 0\nf 1 1:2 0\nf 1 1:3 0\nf 1 1:4 0\n`, "1", "x 0 -1 -1"},
		{`d 2 1:1 0\nf 1 1:2 0\nf 1 1:3 0\nf 1 1:4 0\nf 1 1:5 0\n`, "1", "x 0 0 5"},
		{`f 2 1:2 8\nf 2 1:2 8\nf 2 2:2 8\n`, "0", "x 0 8192 2"}, // two names of one file, and another btrfs subvolume's
	} {
		got, err := m.run(ctx, runOptions{name: "ar-du-", cmd: []string{"sh", "-c", measureScript, "sh", "x:0"}, env: []string{
			"LIMIT=32768", "BYTES_PER_FILE=8192", "FOUND=" + c.found, "EXIT=" + c.exit, "PATH=/opt/fake:/usr/bin:/bin"}})
		if err != nil || got != c.want+"\n" {
			t.Errorf("find printed %q and ended with %s: %q %v", c.found, c.exit, got, err)
		}
	}
	// what moves while it is counted holds still, and goes on after that
	sh(an, `mkdir -p mv/a/x mv/b && touch mv/a/x/f && (setsid sh -c 'while mv mv/a/x mv/b/x && mv mv/b/x mv/a/x; do echo >> mv/n; done' >/dev/null 2>&1 &)`)
	moves := func() bool {
		t.Helper()
		return sh(an, "n=$(stat -c %s mv/n); sleep 1; [ $(stat -c %s mv/n) = $n ] || echo moves") == "moves"
	}
	if u, err := api.UsageStill(ctx, a); err != nil || u.Unmeasured() || u.Busy || u.Home.Used < 5e6 {
		t.Errorf("held: %+v %v", u, err)
	}
	if !moves() {
		t.Error("the program does not go on")
	}
	// a manager that was cut off meanwhile left it held
	if _, err := docker.ContainerPause(ctx, an, client.ContainerPauseOptions{}); err != nil {
		t.Fatal(err)
	}
	if s, err := api.Status(ctx, a); err != nil || s.State != managerapi.Running || s.StartedAt != first.StartedAt {
		t.Errorf("state while held: %+v %v", s, err)
	}
	m.repair(ctx)
	if !moves() {
		t.Error("repair did not let it go on")
	}
	// opening it comes first: it is let go on too, and not replaced
	if _, err := docker.ContainerPause(ctx, an, client.ContainerPauseOptions{}); err != nil {
		t.Fatal(err)
	}
	if ensure(a); inspect(an).ID != id1 || !moves() {
		t.Error("opening one that was held did not let it go on")
	}
	sh(an, "mv mv gone; sleep 1; rm -rf gone")
	if left, err := docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", labelMeasure)}); err != nil || len(left.Items) != 0 {
		t.Error("a measuring container is left:", err)
	}
	sh(an, "chmod 700 hidden && rm -rf hidden /tmp/big /tmp/many")

	// isolation
	an4, bn4 := managerapi.NetworkName(a), managerapi.NetworkName(b)
	for _, target := range []string{m.edge, managerapi.EgressAlias} {
		if got := connect(an, target, 8799); got != "open" {
			t.Errorf("instance cannot reach %s: %s", target, got)
		}
	}
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	hostPort := listener.Addr().(*net.TCPAddr).Port
	// positive controls: the same targets answer from a container that has a way out
	t.Logf("control egress->host: %s, egress->internet: %s", connect(m.egress, "host.docker.internal", hostPort), connect(m.egress, "1.1.1.1", 443))
	hostIP := sh(m.egress, "getent ahostsv4 host.docker.internal | head -1 | cut -d' ' -f1")
	bridge := sh(m.egress, `awk '$2=="00000000"{g=$3; printf "%d.%d.%d.%d", "0x" substr(g,7,2), "0x" substr(g,5,2), "0x" substr(g,3,2), "0x" substr(g,1,2)}' /proc/net/route`)
	if bridge == "" || strings.Contains(bridge, "0.0.0.0") {
		bridge = "172.17.0.1"
	}
	targets := map[string]struct {
		host string
		port int
	}{
		"internet":              {"1.1.1.1", 443},
		"host by name":          {"host.docker.internal", hostPort},
		"host by address":       {hostIP, hostPort},
		"default bridge gw":     {bridge, hostPort},
		"other instance name":   {bn, 8799},
		"other instance":        {ip(bn, bn4), 8799},
		"edge on other network": {ip(m.edge, bn4), 8799},
		"edge public address":   {ip(m.edge, "bridge"), 8799},
		"metadata":              {"169.254.169.254", 80},
	}
	// every address of its own subnet that no container has must be dead: no host on the bridge
	subnetNet, err := docker.NetworkInspect(ctx, an4, client.NetworkInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	subnet := subnetNet.Network.IPAM.Config[0].Subnet
	for _, c := range subnetNet.Network.Containers {
		t.Logf("on %s: %s %s", subnet, c.Name, c.IPv4Address)
	}
	taken := map[string]bool{ip(an, an4): true, ip(m.edge, an4): true, ip(m.egress, an4): true}
	for addr := subnet.Addr().Next(); subnet.Contains(addr.Next()); addr = addr.Next() {
		if !taken[addr.String()] {
			targets["own subnet "+addr.String()] = struct {
				host string
				port int
			}{addr.String(), 2375}
		}
	}
	for what, target := range targets {
		got := connect(an, target.host, target.port)
		t.Logf("instance -> %-24s %s:%d  %s", what, target.host, target.port, got)
		if got == "open" || got == "ECONNREFUSED" {
			t.Errorf("isolation: %s is reachable (%s)", what, got)
		}
	}
	if got := sh(an, `awk '$2=="00000000"' /proc/net/route`); got != "" {
		t.Errorf("instance has a default route: %q", got)
	}
	if got := sh(an, `grep -v ' lo$' /proc/net/if_inet6 2>/dev/null; true`); got != "" {
		t.Errorf("instance has IPv6 addresses: %q", got)
	}
	t.Logf("instance resolves example.com: %q", sh(an, "getent ahostsv4 example.com | head -1; true"))
	t.Logf("egress resolves example.com: %q", sh(m.egress, "getent ahostsv4 example.com | head -1; true"))

	// repair after edge and egress were recreated
	peer(m.edge)
	peer(m.egress)
	m.repair(ctx)
	for _, id := range []string{a, b} {
		name := managerapi.ContainerName(id)
		for _, target := range []string{m.edge, managerapi.EgressAlias} {
			if got := connect(name, target, 8799); got != "open" {
				t.Errorf("after repair %s cannot reach %s: %s", id, target, got)
			}
		}
	}
	peer(m.egress)
	ensure(a)
	if got := connect(an, managerapi.EgressAlias, 8799); got != "open" {
		t.Errorf("after ensure no egress: %s", got)
	}

	on := func(container, id string) bool {
		t.Helper()
		return inspect(container).NetworkSettings.Networks[managerapi.NetworkName(id)] != nil
	}
	listed := func(id, state string) {
		t.Helper()
		all, err := api.List(ctx)
		if err != nil || all[id].ID != id || all[id].State != state {
			t.Errorf("list: %s should be %s: %+v %v", id, state, all, err)
		}
	}
	listed(a, managerapi.Running)

	// stop, workers, recreate with data kept
	sh(an, `echo '41 57' > workers; mkdir -p d && echo keep > d/f && chmod 600 d/f && ln -s d/f link`)
	if s, err := api.StatusWithWorkers(ctx, a); err != nil || s.Workers != 2 {
		t.Errorf("status: %+v %v", s, err)
	}
	m.repair(ctx) // the last egress is only on a's network so far
	began := time.Now()
	if s, err := api.Stop(ctx, a); err != nil || s.State != managerapi.Stopped || s.StartedAt != "" {
		t.Fatalf("stop: %+v %v", s, err)
	}
	t.Logf("stop took %s", time.Since(began))
	listed(a, managerapi.Stopped)
	listed(b, managerapi.Running)
	if on(m.edge, a) || on(m.egress, a) || !on(m.edge, b) || !on(m.egress, b) {
		t.Error("stopped instance: edge and egress should be off its network only")
	}
	m.repair(ctx)
	if on(m.edge, a) || on(m.egress, a) {
		t.Error("repair attached a stopped instance")
	}
	// twice the CPUs until it is ready, for one start at a time
	mostCPUs := func() (most int64) {
		t.Helper()
		ready := make(chan struct{})
		go func() { defer close(ready); api.Ensure(ctx, a) }()
		for {
			most = max(most, inspect(an).HostConfig.NanoCPUs)
			select {
			case <-ready:
				if h := inspect(an); !h.State.Running || h.HostConfig.NanoCPUs != m.nanoCPUs {
					t.Errorf("after the start: running %v, %d CPUs", h.State.Running, h.HostConfig.NanoCPUs)
				}
				if _, err := api.Stop(ctx, a); err != nil {
					t.Fatal(err)
				}
				return most
			default:
			}
		}
	}
	if got := mostCPUs(); got != 2*m.nanoCPUs {
		t.Errorf("a start had %d CPUs", got)
	}
	m.boost.Lock()
	if got := mostCPUs(); got != m.nanoCPUs {
		t.Errorf("a second start had %d CPUs", got)
	}
	m.boost.Unlock()
	// a manager that was cut off during a start leaves twice the CPUs
	if err := m.limitCPUs(ctx, bn, 2*m.nanoCPUs); err != nil {
		t.Fatal(err)
	}
	if h := inspect(bn).HostConfig; h.NanoCPUs != 2*m.nanoCPUs || h.Memory != m.memory || h.MemorySwap != m.memory || *h.PidsLimit != m.pids {
		t.Errorf("only the CPU limit should change: %+v", h.Resources)
	}
	m.repair(ctx)
	if h := inspect(bn).HostConfig; h.NanoCPUs != m.nanoCPUs {
		t.Errorf("repair left %d CPUs", h.NanoCPUs)
	}
	// more CPUs than any server has: Docker refuses the limit, and a running instance goes on
	cpus, runs := m.nanoCPUs, inspect(bn).State.StartedAt
	m.nanoCPUs = 1e15
	if s, err := api.Ensure(ctx, b); err != nil || s.StartedAt != runs {
		t.Errorf("a refused CPU limit touched a running instance: %+v %v", s, err)
	}
	m.nanoCPUs = cpus
	if restarted := ensure(a); restarted.StartedAt == first.StartedAt || inspect(an).ID != id1 {
		t.Errorf("restart: %+v", restarted)
	}
	m.pids = 200
	if ensure(a); inspect(an).ID != id1 {
		t.Error("a running instance was replaced")
	}
	if _, err := api.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	ensure(a)
	if i := inspect(an); i.ID == id1 || *i.HostConfig.PidsLimit != 200 {
		t.Error("not recreated after a settings change")
	}
	if got := sh(an, "ls /tmp"); got != "" || tmpOf(an) == tmp1 {
		t.Errorf("/tmp was kept for the new container: %q %s", got, tmpOf(an))
	}
	goes(tmp1)
	if got := sh(an, "cat link"); got != "keep" {
		t.Errorf("data lost on recreate: %q", got)
	}

	for _, target := range []string{m.edge, managerapi.EgressAlias} {
		if got := connect(an, target, 8799); got != "open" {
			t.Errorf("after stop and start cannot reach %s: %s", target, got)
		}
	}
	// stopped by itself
	if _, err := docker.ContainerStop(ctx, an, client.ContainerStopOptions{}); err != nil {
		t.Fatal(err)
	}
	m.repair(ctx)
	if on(m.edge, a) || on(m.egress, a) {
		t.Error("repair left a stopped instance attached")
	}
	ensure(a)

	// backup and restore
	owners := `find . -mindepth 1 \( -path ./d -o -path './d/*' -o -name link -o -name workers -o -name rootfile \) -exec stat -c '%n %u %g %a' {} + | sort`
	// a file of another owner, to prove owners survive
	if err := m.helper(ctx, a, restoring, `echo r > /data/rootfile && chown 0:5 /data/rootfile && chmod 640 /data/rootfile`, "x"); err != nil {
		t.Fatal(err)
	}
	before := sh(an, owners)
	saved, err := api.Backup(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := api.Status(ctx, a); s.State != managerapi.Running {
		t.Errorf("not running again after backup: %+v", s)
	}
	programs := func() int {
		t.Helper()
		s, err := api.StatusWithWorkers(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		return s.Programs
	}
	if n := programs(); n != 0 {
		t.Errorf("%d programs in an unused instance", n)
	}
	sh(an, "sleep 300 >/dev/null 2>&1 &")
	if n := programs(); n != 1 {
		t.Errorf("%d programs with one left running", n)
	}

	// a full backup volume: a clear refusal, nothing half-written, and the instance runs again
	small := m.backupVolume + "-small"
	if _, err := docker.VolumeCreate(ctx, client.VolumeCreateOptions{Name: small, Driver: "local",
		DriverOpts: map[string]string{"type": "tmpfs", "device": "tmpfs", "o": "size=64k"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { docker.VolumeRemove(ctx, small, client.VolumeRemoveOptions{}) })
	sh(an, "head -c 1000000 /dev/urandom > big")
	normal := m.backupVolume
	m.backupVolume = small
	_, err = api.Backup(ctx, a)
	m.backupVolume = normal
	var refused *managerapi.Error
	if !errors.As(err, &refused) || !strings.Contains(refused.Message, "disk space") {
		t.Errorf("backup to a full volume: %v", err)
	}
	if s, _ := api.Status(ctx, a); s.State != managerapi.Running {
		t.Errorf("not running again after a failed backup: %+v", s)
	}
	sh(an, "rm -rf big d link workers rootfile; echo new > added")
	if err := api.Restore(ctx, a, saved.File); err != nil {
		t.Fatal(err)
	}
	// also on a filesystem that can't reserve space
	if err := m.helper(ctx, a, restoring, "fallocate() { return 1; }\n"+restoreScript, saved.File); err != nil {
		t.Error("restore without fallocate:", err)
	}
	if s, _ := api.Status(ctx, a); s.State != managerapi.Stopped {
		t.Errorf("running after restore: %+v", s)
	}
	// A restore cut off at any point of the swap is finished by the next manager; cut off before, the data stays.
	listing := func() string {
		t.Helper()
		var out exitError
		if err := m.helper(ctx, a, saving, `cd /data && find . ! -name stale | sort | tr '\n' ' '; exit 7`, "x"); !errors.As(err, &out) || out.code != 7 {
			t.Fatal(err)
		}
		return out.output
	}
	leftOver := func(n int) []container.Summary {
		t.Helper()
		left, err := m.helpers(ctx, labelInstance+"="+a)
		if err != nil || len(left) != n {
			t.Fatalf("helpers left: %d, want %d; %v", len(left), n, err)
		}
		return left
	}
	complete := listing()
	unpack, swap, _ := strings.Cut(restoreScript, "echo clearing")
	lines := strings.SplitAfter("echo clearing"+swap, "\n")
	for cut := range len(lines) + 1 {
		script := unpack + "touch stale\n" + strings.Join(lines[:cut], "")
		if strings.Count(script, "then\n") > strings.Count(script, "fi\n") {
			script += ":\nfi\n"
		}
		if err := m.helper(ctx, a, restoring, script+"exit 9", saved.File); err == nil {
			t.Fatal("the cut script succeeded")
		}
		m.finishAll(ctx, leftOver(1))
		leftOver(0)
		if got := listing(); got != complete {
			t.Errorf("cut after line %d of the swap: %s\nwant %s", cut, got, complete)
		}
	}

	// One that can't be finished keeps its own instance closed, also for the next manager, and no other.
	if err := m.helper(ctx, a, restoring, unpack+lines[0]+`mkdir "$state.tmp"; exit 9`, saved.File); err == nil {
		t.Fatal("the cut script succeeded")
	}
	halfway := func(why string, err error) {
		t.Helper()
		var no *managerapi.Error
		if !errors.As(err, &no) || no.Code != managerapi.CodeRestore || no.Status != 503 {
			t.Errorf("%s with a half restored instance: %v", why, err)
		}
		leftOver(1)
	}
	if use, err := api.Usage(ctx, a); err != nil || !use[a].Busy {
		t.Errorf("a half restored instance is not busy: %+v %v", use, err)
	}
	for range 2 {
		m.finishAll(ctx, leftOver(1))
		_, err = api.Ensure(ctx, a)
		halfway("start", err)
		_, err = api.Backup(ctx, a)
		halfway("backup", err)
	}
	m.image = "zt-no-such-image" // the helper can't even be made
	_, err = api.Ensure(ctx, a)
	halfway("start without the image", err)
	m.image = image
	if s, _ := api.Status(ctx, a); s.State != managerapi.Stopped {
		t.Errorf("half restored and running: %+v", s)
	}
	ensure(b)
	// what was in the way is gone
	if err := m.helper(ctx, b, saving, `rmdir "/backup/.restore-$1.tmp"`, a); err != nil {
		t.Fatal(err)
	}
	ensure(a)
	leftOver(0)
	if _, err := api.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got := listing(); got != complete {
		t.Errorf("finished at the next start: %s\nwant %s", got, complete)
	}

	ensure(a)
	if after := sh(an, owners); after != before || !strings.Contains(after, "./rootfile 0 5 640") {
		t.Errorf("owners:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if got := sh(an, "cat link; ls added 2>/dev/null; true"); got != "keep" {
		t.Errorf("restored content: %q", got)
	}

	hostile(t, ctx, m, api, a, sh, ensure, listing)

	// a damaged or foreign backup changes nothing
	broken := a + "-20200101T000000.000Z.tar.gz"
	if err := m.helper(ctx, a, saving, `head -c 100 "/backup/`+saved.File+`" > "/backup/$1"`, broken); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{broken, a + "-20200101T000001.000Z.tar.gz", b + "-20200101T000000.000Z.tar.gz", "../x"} {
		var refusal *managerapi.Error
		if err := api.Restore(ctx, a, file); !errors.As(err, &refusal) || refusal.Code != managerapi.CodeInvalid {
			t.Errorf("restore %s: %v", file, err)
		}
	}
	ensure(a)
	if got := sh(an, "cat link"); got != "keep" {
		t.Errorf("data lost by a refused restore: %q", got)
	}

	// no network left: not the running limit, for which others would be stopped
	pool := m.pool
	m.pool = subnet
	var noNetwork *managerapi.Error
	if _, err := api.Ensure(ctx, c); !errors.As(err, &noNetwork) || noNetwork.Code != managerapi.CodeNetwork || noNetwork.Status != 503 {
		t.Errorf("without a free network: %v", err)
	}
	m.pool = pool

	// limit, also under concurrent calls
	for _, id := range []string{a, b} {
		if _, err := api.Stop(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	others, err := docker.ContainerList(ctx, client.ContainerListOptions{Filters: make(client.Filters).Add("label", labelConfig)})
	if err != nil {
		t.Fatal(err)
	}
	m.maxRunning = len(others.Items) + 1
	var wg sync.WaitGroup
	results := make([]error, len(ids))
	for n, id := range ids {
		wg.Go(func() { _, results[n] = api.Ensure(ctx, id) })
	}
	wg.Wait()
	ok, full := 0, 0
	for _, err := range results {
		var refusal *managerapi.Error
		switch {
		case err == nil:
			ok++
		case errors.As(err, &refusal) && refusal.Code == managerapi.CodeCapacity && refusal.Status == 503:
			full++
		default:
			t.Errorf("ensure at the limit: %v", err)
		}
	}
	if ok != 1 || full != 2 {
		t.Errorf("limit 1: %d started, %d refused", ok, full)
	}

	// one stopped for its backup keeps its place
	for _, id := range ids {
		if _, err := api.Stop(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	release := m.reserve(a)
	var noPlace *managerapi.Error
	if _, err := api.Ensure(ctx, b); !errors.As(err, &noPlace) || noPlace.Code != managerapi.CodeCapacity {
		t.Errorf("took the place of an instance in backup: %v", err)
	}
	ensure(a)
	release()
	if _, err := api.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	ensure(b)

	// delete keeps the volume, not the temporary files
	if _, err := api.Stop(ctx, b); err != nil { // it has the one place
		t.Fatal(err)
	}
	ensure(c)
	tmpC := tmpOf(managerapi.ContainerName(c))
	if err := api.Remove(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := api.Remove(ctx, c); err != nil {
		t.Errorf("second delete: %v", err)
	}
	goes(tmpC)
	if _, err := docker.VolumeInspect(ctx, managerapi.VolumeName(c), client.VolumeInspectOptions{}); err != nil {
		t.Errorf("volume gone: %v", err)
	}
	if _, err := docker.NetworkInspect(ctx, managerapi.NetworkName(c), client.NetworkInspectOptions{}); err == nil {
		t.Error("network left behind")
	}

	// the guide's way out of a restore that can't be finished: delete the helper, the container and the data volume,
	// which leaves the /tmp volume behind, and restore
	ensure(b)
	tmpB := tmpOf(bn)
	kept, err := api.Backup(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.helper(ctx, b, restoring, unpack+lines[0]+"exit 9", kept.File); err == nil {
		t.Fatal("the cut script succeeded")
	}
	stuck, err := m.helpers(ctx, labelInstance+"="+b)
	if err != nil || len(stuck) != 1 {
		t.Fatal("no half restore:", len(stuck), err)
	}
	for _, name := range []string{bn, stuck[0].ID} {
		if err := m.removeVolume(ctx, managerapi.VolumeName(b)); err == nil {
			t.Fatal("removed a home that is used")
		}
		if _, err := docker.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true}); err != nil {
			t.Fatal(err)
		}
		if c, err := m.inspect(ctx, bn); c != nil || err != nil {
			t.Fatal("a refused removal keeps the instance closed:", err)
		}
	}
	if err := m.removeVolume(ctx, managerapi.VolumeName(b)); err != nil {
		t.Fatal(err)
	}
	if err := api.Restore(ctx, b, kept.File); err != nil {
		t.Fatal(err)
	}
	ensure(b)
	if tmpOf(bn) == tmpB {
		t.Error("the new container has the old /tmp")
	}
	goes(tmpB)

	// removing a volume by command: not one that is used, nor one that is no instance's
	for _, name := range []string{managerapi.VolumeName(b), m.backupVolume} {
		if err := m.removeVolume(ctx, name); err == nil {
			t.Error("removed", name)
		}
	}
	// what an earlier manager did not get to, and not the one in use
	left := managerapi.TmpVolumeName(b) + "-0"
	if err := m.createVolume(ctx, b, left); err != nil {
		t.Fatal(err)
	}
	sh(bn, "touch /tmp/x")
	for _, id := range []string{a, b} { // not dropLeftTmp: that would see to every instance on this Docker
		old, err := m.leftTmp(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		m.dropTmp(ctx, old)
	}
	if _, err := docker.VolumeInspect(ctx, left, client.VolumeInspectOptions{}); err == nil {
		t.Error("the volume of an earlier manager is left")
	}
	if got := sh(bn, "ls /tmp"); !strings.Contains(got, "x") {
		t.Errorf("the /tmp in use was emptied: %q", got)
	}

	// while a home is being removed nothing else gets at it, also when the command is cut off, until it is all gone
	homeB := managerapi.VolumeName(b)
	removing := func() (cutOff context.CancelFunc, result chan error) {
		t.Helper()
		sh(bn, "mkdir many && cd many && seq 200000 | xargs touch")
		if _, err := api.Stop(ctx, b); err != nil {
			t.Fatal(err)
		}
		if _, err := docker.ContainerRemove(ctx, bn, client.ContainerRemoveOptions{}); err != nil {
			t.Fatal(err)
		}
		command, cutOff := context.WithCancel(ctx)
		result = make(chan error, 1)
		go func() { result <- m.removeVolume(command, homeB) }()
		for range 600 {
			if _, err := docker.ContainerPause(ctx, bn, client.ContainerPauseOptions{}); err == nil {
				return cutOff, result // held halfway
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("the emptying did not start")
		return
	}
	closed := func() {
		t.Helper()
		_, ensureErr := api.Ensure(ctx, b)
		_, backupErr := api.Backup(ctx, b)
		for what, err := range map[string]error{
			"start": ensureErr, "backup": backupErr, "restore": api.Restore(ctx, b, kept.File), "delete": api.Remove(ctx, b),
			// as if it had looked for the container just before that was made
			"helper": m.helper(ctx, b, restoring, "echo lost > /data/x", kept.File),
		} {
			var no *managerapi.Error
			if !errors.As(err, &no) || no.Code != managerapi.CodeRemoval || no.Status != 503 {
				t.Errorf("%s while the home is removed: %v", what, err)
			}
		}
		if left, err := m.helpers(ctx, labelInstance+"="+b); err != nil || len(left) != 0 {
			t.Error("a refused helper is left:", err)
		}
		if s, err := api.Status(ctx, b); err != nil || s.State != managerapi.Stopped {
			t.Errorf("state while the home is removed: %+v %v", s, err)
		}
		if all, err := api.List(ctx); err != nil || all[b].State == managerapi.Running {
			t.Errorf("listed while the home is removed: %+v %v", all[b], err)
		}
	}
	reopened := func() {
		t.Helper()
		if c, err := m.inspect(ctx, bn); c != nil || err != nil {
			t.Fatal("still closed:", err)
		}
		if err := api.Restore(ctx, b, kept.File); err != nil {
			t.Fatal(err)
		}
		ensure(b)
		if got := sh(bn, "ls -d many 2>/dev/null; echo new > new; sleep 2; cat new"); got != "new" {
			t.Errorf("after the removal: %q", got)
		}
	}

	cutOff, result := removing()
	closed()
	if err := m.removeVolume(ctx, homeB); err == nil {
		t.Error("two removals at once")
	}
	m.repair(ctx)
	if inspect(bn).Config.Labels[labelMeasure] != "" {
		t.Error("the next manager would remove the container")
	}
	cutOff() // the manager is restarted, and the command with it
	if err := <-result; err == nil {
		t.Error("the command was cut off without an error")
	}
	closed()
	if _, err := docker.ContainerUnpause(ctx, bn, client.ContainerUnpauseOptions{}); err != nil {
		t.Fatal(err)
	}
	cut, err := m.labelled(ctx, labelRemove)
	if err != nil || len(cut) != 1 { // others' would be seen to as well
		t.Fatal("removals:", len(cut), err)
	}
	m.finishRemovals(ctx, cut)
	reopened()

	// the container itself ends halfway, as when the server restarts
	_, result = removing()
	if _, err := docker.ContainerKill(ctx, bn, client.ContainerKillOptions{Signal: "KILL"}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err == nil {
		t.Error("half a removal without an error")
	}
	closed()
	if err := m.removeVolume(ctx, homeB); err != nil {
		t.Fatal(err)
	}
	reopened()
}

// hostile is a home folder made to trap the root helpers: our own names as a FIFO, a link and a folder, planted state,
// a huge sparse file and more files than one command line holds.
func hostile(t *testing.T, ctx context.Context, m *manager, api *managerapi.Client, a string,
	sh func(string, string) string, ensure func(string) managerapi.Status, listing func() string) {
	an := managerapi.ContainerName(a)
	const names = ".agentruntime-new .agentruntime-old .agentruntime-state .agentruntime-tmp"
	sh(an, `truncate -s 1T sparse && mkdir many && cd many && seq 3000 | sed "s/^/$(printf 'n%.0s' $(seq 200))/" | xargs touch`)
	sh(an, `node -e "require('net').createServer().listen('socket',()=>process.exit(0))"; echo safe > victim; mkfifo fifo`)
	// Links into the helper's view of the backups: following one would damage them.
	if err := m.helper(ctx, a, restoring, `echo safe > /backup/victim`, "x"); err != nil {
		t.Fatal(err)
	}
	for kind, plant := range map[string]string{
		"fifo":   `mkfifo $n`,
		"link":   `ln -s /backup/victim $n`,
		"folder": `mkdir -p $n/x && mkfifo $n/fifo && ln -s /backup/victim $n/link && ln -s /backup $n/all && chmod 000 $n/x`,
		"state":  `echo clearing > $n`,
	} {
		ensure(a)
		sh(an, "for n in "+names+"; do rm -rf $n 2>/dev/null; "+plant+" || exit 1; done")
		began := time.Now()
		saved, err := api.Backup(ctx, a)
		if err != nil {
			t.Fatal(kind, err)
		}
		if err := api.Restore(ctx, a, saved.File); err != nil {
			t.Fatal(kind, err)
		}
		t.Logf("%s: backup and restore took %s", kind, time.Since(began))
		// planted again, as if it appeared before a restore or a manager start
		ensure(a)
		sh(an, "for n in "+names+"; do rm -rf $n 2>/dev/null; "+plant+" || exit 1; done")
		if err := api.Restore(ctx, a, saved.File); err != nil {
			t.Fatal(kind, "over planted names:", err)
		}
		before := listing()
		if err := m.helper(ctx, a, restoring, resumeScript, saved.File); err != nil {
			t.Fatal(kind, "resume:", err)
		}
		if after := listing(); after != before {
			t.Errorf("%s: resume changed the data", kind)
		}
		ensure(a)
		got := sh(an, `ls -d .agentruntime-new .agentruntime-old 2>/dev/null; cat victim; ls many | wc -l; stat -c '%s %F' sparse fifo; [ $(stat -c %b sparse) -lt 1000 ] || echo dense`)
		if want := "safe\n3000\n1099511627776 regular file\n0 fifo"; got != want {
			t.Errorf("%s:\n%s", kind, got)
		}
		if err := m.helper(ctx, a, saving, `cat /backup/victim; ls /backup | grep -c restore; exit 7`, "x"); err == nil || !strings.Contains(err.Error(), "safe\n0\n") {
			t.Errorf("%s: the backup volume: %v", kind, err)
		}
		sh(an, "rm -rf "+names+" 2>/dev/null; true")
	}
	ensure(a)
	sh(an, "rm -rf sparse many socket victim fifo")

	// a helper that hangs is ended
	m.helperTime = 3 * time.Second
	defer func() { m.helperTime = 0 }()
	began := time.Now()
	if err := m.helper(ctx, a, saving, "sleep 600", "x"); err == nil || time.Since(began) > time.Minute {
		t.Errorf("stuck helper: %v after %s", err, time.Since(began))
	}
	if left, err := m.helpers(ctx, labelInstance+"="+a); err != nil || len(left) != 0 {
		t.Error("the stuck helper is still there", err)
	}
	// so is a backup, with what it had written
	sh(an, "head -c 600000000 /dev/urandom > big")
	if _, err := api.Backup(ctx, a); err == nil {
		t.Error("the backup did not take long enough to be cut off")
	}
	m.helperTime = 0
	if err := m.helper(ctx, a, saving, `ls /backup | grep tmp; exit 7`, "x"); err == nil || strings.Contains(err.Error(), "tmp") {
		t.Errorf("left by a backup that was cut off: %v", err)
	}
	sh(an, "rm big")
}

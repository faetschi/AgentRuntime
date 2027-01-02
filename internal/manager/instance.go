package manager

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	labelInstance = "agentruntime.instance"
	labelConfig   = "agentruntime.config" // hash of what the container was made from; only instance containers have it

	gatewayMode  = "com.docker.network.bridge.gateway_mode_ipv4"
	stopSeconds  = 90
	readySeconds = 300 // an upgrade may migrate data at the first start
)

// readyScript waits inside the instance, because the manager is not on its network.
// Pi Roam refuses localhost names, so it asks under the public host edge uses.
const readyScript = `const http=require('http'),end=Date.now()+1000*%d;
(function t(){const r=http.get({host:'127.0.0.1',port:%d,path:'/',agent:false,timeout:2000,headers:{host:'pi.agentruntime.internal'}},
s=>process.exit(s.statusCode<500?0:1));r.on('timeout',()=>r.destroy(new Error('timeout')));
r.on('error',()=>Date.now()>end?process.exit(1):setTimeout(t,250))})()`

type file struct{ path, content string }

func (m *manager) files(id string) ([]file, error) {
	files := []file{
		{"run/agentruntime/bridge-key", m.secret.Bridge(id)},
		{"run/agentruntime/llm-token", m.secret.LLMToken(id)},
	}
	_, key, ok, err := m.aiKeys.For(id)
	if err != nil {
		return nil, err
	}
	if ok {
		models := fmt.Sprintf(
			`{ "providers": { %q: { "baseUrl": "http://egress:3129/%s", "apiKey": %q } } }`+"\n",
			key.Provider, key.Provider, piKey)
		if key.Provider == aikeys.Gateway {
			if models, err = gatewayModels(key.Use); err != nil {
				return nil, err
			}
		}
		files = append(files, file{"etc/pi/models.json", models})
	}
	if m.defaultModel != "" {
		if !ok {
			key = aikeys.Key{} // the company's provider without its key offers nothing
		}
		files = append(files, file{"etc/pi/pi.d/default-model.json", defaultModel(m.defaultModel, key)})
	}
	return files, nil
}

const piKey = "!cat /run/agentruntime/llm-token"

// gatewayModels is models.json for a gateway key. anthropic, openai and google are Pi Roam's own providers, so it
// shows their whole list and the gateway refuses what the key may not use. Any other gateway provider shows exactly
// the models named, and the header tells the gateway which one is meant.
func gatewayModels(use []string) (string, error) {
	type model struct {
		ID string `json:"id"`
	}
	type provider struct {
		BaseURL string            `json:"baseUrl"`
		API     string            `json:"api,omitempty"`
		APIKey  string            `json:"apiKey"`
		Headers map[string]string `json:"headers,omitempty"`
		Models  []model           `json:"models,omitempty"`
	}
	providers := map[string]provider{}
	for _, u := range use {
		name, id, custom := strings.Cut(u, "/")
		if !custom {
			providers[name] = provider{BaseURL: "http://egress:3129/gateway/" + name, APIKey: piKey}
			continue
		}
		p, ok := providers["gw-"+name] // the prefix keeps it apart from Pi Roam's own providers, like azure
		if !ok {
			p = provider{BaseURL: "http://egress:3129/gateway/openai", API: "openai-completions", APIKey: piKey,
				Headers: map[string]string{"x-model-provider": name}}
		}
		p.Models = append(p.Models, model{id})
		providers["gw-"+name] = p
	}
	raw, err := json.Marshal(map[string]any{"providers": providers})
	return string(raw) + "\n", err
}

// defaultModel is a drop-in of pi.json that sets the model of new chats. Pi Roam takes a model that is not offered
// too, and such a chat gets no answer. So where the instance's key doesn't offer the provider it says null, Pi Roam's
// own choice, which also replaces a default written while another key was assigned.
func defaultModel(want string, key aikeys.Key) string {
	name, id, _ := strings.Cut(want, "/")
	kind, entry := name, name
	custom := slices.Contains(key.Use, want) // a gateway's own provider, as gatewayModels names it
	if custom {
		kind, entry = "compatible", "gw-"+name
	}
	var choice any
	if custom || slices.Contains(key.Use, name) || (key.Provider == name && name != aikeys.Gateway) {
		choice = map[string]any{
			"provider": map[string]string{"thing": "pi.providers." + kind + ":" + entry},
			"model":    id,
			"thinking": "medium",
		}
	}
	raw, err := json.Marshal(map[string]any{"kinds": map[string]any{"pi.sessions.defaults": map[string]any{"value": map[string]any{"model": choice}}}})
	if err != nil {
		panic(err) // plain data only
	}
	return string(raw) + "\n"
}

func archive(files []file) (io.Reader, error) {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	dirs := map[string]bool{}
	for _, f := range files {
		dir := f.path[:strings.LastIndex(f.path, "/")+1]
		if !dirs[dir] {
			dirs[dir] = true
			if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: dir, Mode: 0o755}); err != nil {
				return nil, err
			}
		}
		if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: f.path, Mode: 0o444, Size: int64(len(f.content))}); err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, f.content); err != nil {
			return nil, err
		}
	}
	return &buf, w.Close()
}

func (m *manager) spec(id, home, imageID, networkID string) client.ContainerCreateOptions {
	init, stopTimeout := true, stopSeconds
	pids := m.pids
	return client.ContainerCreateOptions{
		Name: managerapi.ContainerName(id),
		Config: &container.Config{
			Image:       imageID,
			User:        "1000:1000",
			Labels:      map[string]string{labelInstance: id},
			StopTimeout: &stopTimeout,
			Env: []string{
				"AGENTRUNTIME_INSTANCE=" + id,
				"HTTP_PROXY=http://egress:3128", "HTTPS_PROXY=http://egress:3128",
				"http_proxy=http://egress:3128", "https_proxy=http://egress:3128",
				"NO_PROXY=localhost,127.0.0.1,egress", "no_proxy=localhost,127.0.0.1,egress",
				"NODE_USE_ENV_PROXY=1",
			},
		},
		HostConfig: &container.HostConfig{
			NetworkMode: container.NetworkMode(managerapi.NetworkName(id)),
			CapDrop:     []string{"ALL"},
			SecurityOpt: append(seccompOptions(), "no-new-privileges"),
			Init:        &init,
			Mounts: []mount.Mount{
				{Type: mount.TypeVolume, Source: home, Target: "/home/pi"},
				// The source is completed when the container is made: the hash of the settings must not change with it.
				{Type: mount.TypeVolume, Source: managerapi.TmpVolumeName(id), Target: "/tmp"},
			},
			LogConfig: container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "10m", "max-file": "3"}},
			Resources: container.Resources{
				Memory: m.memory, MemorySwap: m.memory, NanoCPUs: m.nanoCPUs, PidsLimit: &pids,
			},
		},
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			managerapi.NetworkName(id): {NetworkID: networkID},
		}},
	}
}

func configHash(spec client.ContainerCreateOptions, files []file) string {
	raw, err := json.Marshal(spec)
	if err != nil {
		panic(err) // plain data only
	}
	h := sha256.New()
	h.Write(raw)
	for _, f := range files {
		fmt.Fprintf(h, "\x00%s\x00%s", f.path, f.content)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// inspect returns nil when there is no such container.
func (m *manager) inspect(ctx context.Context, name string) (*container.InspectResponse, error) {
	res, err := m.docker.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &res.Container, nil
}

// instance is inspect for an instance's container, refusing one the manager did not make.
func (m *manager) instance(ctx context.Context, id string) (*container.InspectResponse, error) {
	c, err := m.inspect(ctx, managerapi.ContainerName(id))
	if c != nil && c.Config.Labels[labelInstance] != id {
		return nil, fmt.Errorf("container %s exists and is not ours", managerapi.ContainerName(id))
	}
	return c, err
}

// running is true also while the instance is held to be measured.
func running(c *container.InspectResponse) bool {
	return c != nil && (c.State.Status == container.StateRunning || c.State.Status == container.StatePaused)
}

// createVolume makes a volume of the instance, limited to diskLimit where the server can do that. An existing one stays
// as it is, with the limit it was made with: none, if it is from before there were limits.
func (m *manager) createVolume(ctx context.Context, id, name string) error {
	opts := client.VolumeCreateOptions{Name: name, Labels: map[string]string{labelInstance: id}}
	if m.diskLimit == 0 {
		_, err := m.docker.VolumeCreate(ctx, opts)
		return err
	}
	opts.DriverOpts = map[string]string{"size": strconv.FormatInt(m.diskLimit, 10)}
	res, err := m.docker.VolumeCreate(ctx, opts)
	if err != nil && strings.Contains(err.Error(), "no quota support") {
		m.limitKind.Do(func() {
			slog.Warn("this server can't limit volumes (that needs XFS with pquota): an instance over its disk limit is only stopped when the disk runs low")
		})
		opts.DriverOpts = nil
		_, err = m.docker.VolumeCreate(ctx, opts)
		return err
	}
	if err == nil && res.Volume.Options["size"] != "" {
		m.limitKind.Do(func() { slog.Info("the server enforces the disk limit of each instance") })
	}
	return err
}

func (m *manager) ensure(ctx context.Context, id string) (managerapi.Status, error) {
	var none managerapi.Status
	home, err := m.home(ctx, id)
	if err != nil {
		return none, err
	}
	if home == "" {
		home = newHome(id)
		if err := m.createVolume(ctx, id, home); err != nil {
			// Docker may still make it later, and with two homes the instance would stay closed.
			return none, errors.Join(fmt.Errorf("volume: %w", err), m.discards.change("", home))
		}
	}
	image, err := m.docker.ImageInspect(ctx, m.image)
	if err != nil {
		return none, fmt.Errorf("instance image %s: %w", m.image, err)
	}
	networkID, err := m.ensureNetwork(ctx, id)
	if err != nil {
		return none, err
	}

	files, err := m.files(id)
	if err != nil {
		return none, err
	}
	spec := m.spec(id, home, image.ID, networkID)
	hash := configHash(spec, files)
	name := spec.Name
	c, err := m.instance(ctx, id)
	if err != nil {
		return none, err
	}
	if c != nil && c.State.Paused { // left by a manager that was cut off; people's programs are in it
		if _, err := m.docker.ContainerUnpause(ctx, c.ID, client.ContainerUnpauseOptions{}); err != nil {
			return none, fmt.Errorf("let it go on: %w", err)
		}
		c.State.Status = container.StateRunning
	}
	if c != nil {
		s := c.State.Status
		usable := s == container.StateExited || s == container.StateCreated
		// A running one is never replaced: people are working in it.
		if s != container.StateRunning && (!usable || c.Config.Labels[labelConfig] != hash) {
			slog.Info("recreating container", "instance", id, "state", s)
			if err := m.removeContainer(ctx, id); err != nil {
				return none, err
			}
			c = nil
		}
	}
	isRunning := running(c)
	if c == nil {
		spec.Config.Labels[labelConfig] = hash
		// /tmp starts empty in every new container.
		defer m.tidy(ctx, id)
		tmp := newTmp(id)
		if err := m.createVolume(ctx, id, tmp); err != nil {
			return none, fmt.Errorf("temporary files: %w", err)
		}
		spec.HostConfig.Mounts[1].Source = tmp
		if _, err := m.docker.ContainerCreate(ctx, spec); err != nil {
			return none, fmt.Errorf("create container: %w", err)
		}
	}
	if err := m.attach(ctx, id); err != nil {
		return none, err
	}
	if !isRunning {
		// Twice the CPUs until it is ready: Pi Roam builds its page at every start, and someone waits for that. One
		// instance at a time: with more threads than CPUs, several take longer.
		cpus := m.nanoCPUs
		if m.boost.TryLock() {
			defer m.boost.Unlock()
			cpus *= 2
		}
		if err := m.start(ctx, name, files, cpus); err != nil {
			return none, err
		}
	}

	_, code, err := m.exec(ctx, name, (readySeconds+10)*time.Second,
		"node", "-e", fmt.Sprintf(readyScript, readySeconds, managerapi.InstancePort))
	if err != nil || code != 0 {
		err = fmt.Errorf("Pi Roam did not answer (exit %d): %w", code, errors.Join(err, errors.New("not ready")))
	} else if err = m.limitCPUs(ctx, name, m.nanoCPUs); err != nil && isRunning { // before anyone gets in
		slog.Error("CPU limit of a running instance", "instance", id, "error", err) // people are working in it
		err = nil
	}
	if err != nil {
		// Stopping frees the slot and lets the next call start afresh. In one that ran before, people are working: it goes
		// on until an admin restarts it or the idle stop comes.
		if !isRunning {
			ctx, cancel := cleanup(ctx)
			defer cancel()
			if stopErr := m.stop(ctx, id); stopErr != nil {
				slog.Error("stop after failed start", "instance", id, "error", stopErr)
			}
		}
		return none, err
	}
	return m.status(ctx, id, false)
}

// limitCPUs changes the CPU limit of a container, running or not, and nothing else.
func (m *manager) limitCPUs(ctx context.Context, name string, nanoCPUs int64) error {
	_, err := m.docker.ContainerUpdate(ctx, name, client.ContainerUpdateOptions{Resources: &container.Resources{NanoCPUs: nanoCPUs}})
	if err != nil {
		return fmt.Errorf("limit CPUs: %w", err)
	}
	return nil
}

// reserve keeps the place of a running instance while it is stopped for a moment.
func (m *manager) reserve(id string) (release func()) {
	name := managerapi.ContainerName(id)
	m.startMu.Lock()
	defer m.startMu.Unlock()
	if m.reserved == nil {
		m.reserved = map[string]bool{}
	}
	m.reserved[name] = true
	return func() {
		m.startMu.Lock()
		defer m.startMu.Unlock()
		delete(m.reserved, name)
	}
}

// start copies the files in and starts the container, within the limit of running instances.
func (m *manager) start(ctx context.Context, name string, files []file, nanoCPUs int64) error {
	// Copied before every start, so a call that died between create and copy repairs itself.
	content, err := archive(files)
	if err != nil {
		return err
	}
	if _, err := m.docker.CopyToContainer(ctx, name, client.CopyToContainerOptions{DestinationPath: "/", Content: content}); err != nil {
		return fmt.Errorf("copy files: %w", err)
	}

	if err := m.diskFull(managerapi.StartLevel); err != nil {
		return err
	}

	m.startMu.Lock()
	defer m.startMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	list, err := m.docker.ContainerList(ctx, client.ContainerListOptions{Filters: make(client.Filters).Add("label", labelConfig)})
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	for _, c := range list.Items {
		taken[managerapi.ContainerName(c.Labels[labelInstance])] = true
	}
	maps.Copy(taken, m.reserved)
	delete(taken, name)
	if len(taken) >= m.maxRunning {
		return unavailable(managerapi.CodeCapacity, "too many running instances")
	}
	if err := m.limitCPUs(ctx, name, nanoCPUs); err != nil {
		slog.Debug("starting with the CPU limit it has", "container", name, "error", err) // the server has fewer CPUs
	}
	if _, err := m.docker.ContainerStart(ctx, name, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	return nil
}

func (m *manager) stop(ctx context.Context, id string) error {
	c, err := m.instance(ctx, id)
	if c == nil {
		return err
	}
	timeout := stopSeconds
	_, err = m.docker.ContainerStop(ctx, c.ID, client.ContainerStopOptions{Timeout: &timeout})
	if err != nil && !errdefs.IsNotModified(err) && !errdefs.IsNotFound(err) {
		return err
	}
	m.detach(ctx, id)
	return nil
}

func (m *manager) removeContainer(ctx context.Context, id string) error {
	c, err := m.instance(ctx, id)
	if c == nil {
		return err
	}
	if err := m.stop(ctx, id); err != nil {
		return fmt.Errorf("stop: %w", err)
	}
	_, err = m.docker.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true})
	if errdefs.IsNotFound(err) {
		return nil
	}
	return err
}

func (m *manager) status(ctx context.Context, id string, workers bool) (managerapi.Status, error) {
	s := managerapi.Status{ID: id, State: managerapi.Stopped, Workers: -1, Programs: -1}
	c, err := m.instance(ctx, id)
	if err != nil || !running(c) {
		return s, err
	}
	s.State, s.StartedAt = managerapi.Running, c.State.StartedAt
	if !workers {
		return s, nil
	}
	out, code, err := m.exec(ctx, c.ID, 15*time.Second, "pi-roam", "status")
	if err == nil && code == 0 {
		s.Workers = parseWorkers(out)
	}
	if s.Workers < 0 {
		slog.Warn("cannot read workers", "instance", id, "exit", code, "error", err)
	}
	if top, err := m.docker.ContainerTop(ctx, c.ID, client.ContainerTopOptions{}); err != nil {
		slog.Warn("cannot list programs", "instance", id, "error", err)
	} else {
		s.Programs = countPrograms(top.Titles, top.Processes)
	}
	return s, nil
}

// countPrograms counts what runs besides Docker's init and Pi Roam itself, from the output of ps -ef. Left out are pi-env,
// which Pi Roam leaves behind to hold terminals, and a terminal's shell that waits for input: pi-env started it with
// nothing to run, and it has started nothing. The column TTY is no help: the server does not know a container's terminals.
// shortcut: a loop typed into a shell that starts no program at all looks like one that waits, until ps shows states.
func countPrograms(titles []string, processes [][]string) int {
	pid, parent, command := slices.Index(titles, "PID"), slices.Index(titles, "PPID"), slices.Index(titles, "CMD")
	n := len(processes)
	if last := max(pid, parent, command); min(pid, parent, command) < 0 || slices.ContainsFunc(processes, func(p []string) bool { return len(p) <= last }) {
		return max(0, n-2)
	}
	name := func(p []string) string {
		program, _, _ := strings.Cut(p[command], " ")
		return strings.TrimPrefix(path.Base(program), "-")
	}
	// One that has ended and was not cleared away by the program that started it.
	processes = slices.DeleteFunc(processes, func(p []string) bool { return strings.HasSuffix(p[command], "<defunct>") })
	n = len(processes)
	busy, holder := map[string]bool{}, map[string]bool{} // by PID: has started something, and is pi-env
	for _, p := range processes {
		busy[p[parent]] = true
		holder[p[pid]] = name(p) == "pi-env"
	}
	for _, p := range processes {
		waits := holder[p[parent]] && !busy[p[pid]] && slices.Contains([]string{"bash", "sh", "dash", "zsh", "fish"}, name(p)) &&
			!slices.ContainsFunc(strings.Fields(p[command])[1:], func(a string) bool { return !slices.Contains([]string{"-l", "-i", "--login"}, a) })
		if holder[p[pid]] || waits {
			n--
		}
	}
	return max(0, n-2)
}

// parseWorkers reads the line "  workers         none" (or "… 41 57") of pi-roam status, or -1.
func parseWorkers(out string) int {
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "workers" {
			continue
		}
		if len(f) == 2 && f[1] == "none" {
			return 0
		}
		for _, pid := range f[1:] {
			if strings.Trim(pid, "0123456789") != "" {
				return -1
			}
		}
		return len(f) - 1
	}
	return -1
}

// exec runs a command in a container as its user and returns its standard output.
func (m *manager) exec(ctx context.Context, name string, timeout time.Duration, cmd ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	created, err := m.docker.ExecCreate(ctx, name, client.ExecCreateOptions{
		Cmd: cmd, Env: []string{"NODE_USE_ENV_PROXY=0"}, AttachStdout: true, AttachStderr: true,
	})
	if err != nil {
		return "", -1, err
	}
	att, err := m.docker.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return "", -1, err
	}
	defer att.Close()
	defer context.AfterFunc(ctx, att.Close)()
	var out bytes.Buffer
	// The instance chooses what it prints, so read only so much.
	if _, err := stdcopy.StdCopy(&out, io.Discard, io.LimitReader(att.Reader, 64<<10)); err != nil {
		return "", -1, errors.Join(ctx.Err(), err)
	}
	res, err := m.docker.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
	if err != nil || res.Running {
		return "", -1, errors.Join(ctx.Err(), err, errors.New("command did not finish"))
	}
	return out.String(), res.ExitCode, nil
}

// freeSubnet is the first /29 of the pool that overlaps none of the used ones.
func freeSubnet(pool netip.Prefix, used []netip.Prefix) (netip.Prefix, bool) {
	first := pool.Masked().Addr().As4()
	base := binary.BigEndian.Uint32(first[:])
next:
	for i := range 1 << (29 - pool.Bits()) {
		var a [4]byte
		binary.BigEndian.PutUint32(a[:], base+uint32(i)*8)
		subnet := netip.PrefixFrom(netip.AddrFrom4(a), 29)
		for _, u := range used {
			if u.IsValid() && u.Overlaps(subnet) {
				continue next
			}
		}
		return subnet, true
	}
	return netip.Prefix{}, false
}

func (m *manager) ensureNetwork(ctx context.Context, id string) (string, error) {
	name := managerapi.NetworkName(id)
	m.networkMu.Lock()
	defer m.networkMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()

	res, err := m.docker.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if err == nil {
		n := res.Network
		if n.Labels[labelInstance] != id || !n.Internal || n.Options[gatewayMode] != "isolated" || n.EnableIPv6 {
			return "", fmt.Errorf("network %s exists and is not an isolated network of ours", name)
		}
		return n.ID, nil
	}
	if !errdefs.IsNotFound(err) {
		return "", err
	}

	list, err := m.docker.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return "", err
	}
	var used []netip.Prefix
	for _, n := range list.Items {
		for _, c := range n.IPAM.Config {
			used = append(used, c.Subnet)
		}
	}
	off := false
	for {
		subnet, ok := freeSubnet(m.pool, used)
		if !ok {
			return "", unavailable(managerapi.CodeNetwork, "no free network in AGENTRUNTIME_SUBNET_POOL: delete instances or enlarge it")
		}
		created, err := m.docker.NetworkCreate(ctx, name, client.NetworkCreateOptions{
			Driver:     "bridge",
			Internal:   true,
			EnableIPv6: &off,
			IPAM:       &network.IPAM{Config: []network.IPAMConfig{{Subnet: subnet}}},
			Options:    map[string]string{gatewayMode: "isolated"},
			Labels:     map[string]string{labelInstance: id},
		})
		if err == nil {
			return created.ID, nil
		}
		// Someone else took it, or Docker knows a user of it that the list does not show.
		if !strings.Contains(err.Error(), "overlap") {
			return "", fmt.Errorf("create network: %w", err)
		}
		used = append(used, subnet)
	}
}

// attach puts edge and egress on the instance's network. One that does not exist is left out.
func (m *manager) attach(ctx context.Context, id string) error {
	name := managerapi.NetworkName(id)
	res, err := m.docker.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if err != nil {
		return err
	}
	for _, peer := range []struct {
		container string
		aliases   []string
	}{{m.edge, nil}, {m.egress, []string{managerapi.EgressAlias}}} {
		c, err := m.inspect(ctx, peer.container)
		if err != nil {
			return err
		}
		if c == nil {
			continue
		}
		if ep := c.NetworkSettings.Networks[name]; ep != nil {
			if ep.NetworkID == "" || ep.NetworkID == res.Network.ID {
				continue
			}
			// left over from a removed network of the same name
			if _, err := m.docker.NetworkDisconnect(ctx, ep.NetworkID, client.NetworkDisconnectOptions{Container: c.ID, Force: true}); err != nil {
				slog.Warn("disconnect stale network", "container", peer.container, "error", err)
			}
		}
		if _, err := m.docker.NetworkConnect(ctx, res.Network.ID, client.NetworkConnectOptions{
			Container:      c.ID,
			EndpointConfig: &network.EndpointSettings{Aliases: peer.aliases},
		}); err != nil {
			return fmt.Errorf("attach %s to %s: %w", peer.container, name, err)
		}
		slog.Info("attached", "container", peer.container, "instance", id)
	}
	return nil
}

// detach takes edge and egress off the instance's network, so a stopped instance costs them nothing.
func (m *manager) detach(ctx context.Context, id string) {
	for _, peer := range []string{m.edge, m.egress} {
		// Fails when not attached. The repair loop tries again what failed for another reason.
		_, _ = m.docker.NetworkDisconnect(ctx, managerapi.NetworkName(id), client.NetworkDisconnectOptions{Container: peer, Force: true})
	}
}

func (m *manager) list(ctx context.Context) (map[string]managerapi.Status, error) {
	list, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", labelConfig)})
	if err != nil {
		return nil, err
	}
	out := make(map[string]managerapi.Status, len(list.Items))
	for _, c := range list.Items {
		id := c.Labels[labelInstance]
		s := managerapi.Status{ID: id, State: managerapi.Stopped, Workers: -1, Programs: -1}
		if c.State == container.StateRunning || c.State == container.StatePaused {
			s.State = managerapi.Running
		}
		out[id] = s
	}
	return out, nil
}

// repair reattaches edge and egress to running instances after either was recreated, and takes them off instances that
// stopped by themselves.
func (m *manager) repair(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout) // the next round goes on with what is left
	defer cancel()
	all, err := m.list(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Error("list instances", "error", err)
		}
		return
	}
	joined := map[string]bool{} // networks edge or egress is on
	for _, peer := range []string{m.edge, m.egress} {
		if c, err := m.inspect(ctx, peer); err == nil && c != nil {
			for name := range c.NetworkSettings.Networks {
				joined[name] = true
			}
		}
	}
	for id, s := range all {
		if ctx.Err() != nil {
			return
		}
		if s.State != managerapi.Running && !joined[managerapi.NetworkName(id)] {
			continue
		}
		lock := m.lock(id)
		select {
		case lock <- struct{}{}:
		default: // the running call attaches, or the next round does
			continue
		}
		// Looked at again: a call may have started or stopped it since the list.
		c, err := m.instance(ctx, id)
		if err == nil && running(c) {
			if c.State.Paused { // left by a manager that was cut off
				m.unpause(ctx, id, c.ID)
			}
			err = m.attach(ctx, id)
			if c.HostConfig.NanoCPUs > m.nanoCPUs { // left by a manager that was cut off during a start
				err = errors.Join(err, m.limitCPUs(ctx, c.ID, m.nanoCPUs))
			}
		} else if err == nil {
			m.detach(ctx, id)
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("repair networks", "instance", id, "error", err)
		}
		<-lock
	}
}

func (m *manager) remove(ctx context.Context, id string) error {
	if err := m.removeContainer(ctx, id); err != nil {
		return err
	}
	m.tidy(ctx, id)
	name := managerapi.NetworkName(id)
	res, err := m.docker.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if errdefs.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if res.Network.Labels[labelInstance] != id {
		return fmt.Errorf("network %s is not ours", name)
	}
	m.detach(ctx, id) // NetworkRemove reports what matters
	_, err = m.docker.NetworkRemove(ctx, res.Network.ID, client.NetworkRemoveOptions{})
	return err
}

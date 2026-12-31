package manager

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	labelMeasure = "agentruntime.measure"
	// measureTime bounds the count of one instance.
	measureTime = 2 * time.Minute
	// roundTime is how long one call begins new counts: enough for 100 instances of 7 seconds each. The others are skipped.
	roundTime = 3 * time.Minute
	// measuresAtOnce is how many instances are counted at a time, for all calls together.
	measuresAtOnce = 4

	// Docker's own count leaves out volumes with options, which limited ones are. So this counts, read-only. df says
	// whether a limit holds: it then reports the limit as the size. A file with several names counts once; btrfs numbers
	// files per volume, so the device tells them apart too. The count ends once there are too many files, so nobody can
	// make it take for ever that way. One that broke off, because a folder was moved away before find got to it or because
	// find was killed, only counts if it is over the limit already.
	// Arguments: <volume>:<limit it was made with> each. Environment: LIMIT is the setting. Lines: <volume> <enforced>
	// <bytes> <files>, the last two -1 when not counted.
	measureScript = `printf '%s\n' "$@" | xargs -n 1 -P 4 sh -c '
name=${1%:*} limit=${1#*:} enforced=1
[ "$limit" != 0 ] && [ "$(df -B1 --output=size "/m/$name" | tail -1)" -eq "$limit" ] || { enforced=0 limit=$LIMIT; }
counted=$({ find "/m/$name" -printf "%y %n %D:%i %b\n" 2>/dev/null && echo end; } | awk -v limit="$limit" -v most=$((limit / BYTES_PER_FILE)) "
	/end/ { whole = 1; next }
	\$1 != \"d\" && \$2 > 1 && seen[\$3]++ { next }
	{ blocks += \$4; if (++files > most && most) exit }
	END { if (whole || most && (files > most || blocks * 512 > limit)) printf \"%.0f %.0f\", blocks * 512, files }")
echo "$name $enforced ${counted:--1 -1}"' sh`
)

// volumes returns the home and the /tmp of these instances, for each that has any.
func (m *manager) volumes(ctx context.Context, ids []string) (map[string][2]*volume.Volume, error) {
	list, err := m.docker.VolumeList(ctx, client.VolumeListOptions{Filters: make(client.Filters).Add("label", labelInstance)})
	if err != nil {
		return nil, err
	}
	volumes := map[string][2]*volume.Volume{}
	for _, v := range list.Items {
		id := v.Labels[labelInstance]
		of := volumes[id]
		switch {
		case !slices.Contains(ids, id):
			continue
		case v.Name == managerapi.VolumeName(id):
			of[0] = &v
		// An older one is only waiting to be removed.
		case strings.HasPrefix(v.Name, managerapi.TmpVolumeName(id)) && (of[1] == nil || of[1].Name < v.Name):
			of[1] = &v
		}
		volumes[id] = of
	}
	return volumes, nil
}

// place waits for one of the places for counting, which the caller gives back. Those who wait get one in the order they
// came, so a call that waits for one at a time never keeps another waiting for all its instances.
func (m *manager) place(ctx context.Context) bool {
	select {
	case m.places <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	if ctx.Err() != nil { // both were ready
		<-m.places
		return false
	}
	return true
}

// usage measures the volumes of these instances. It takes no instance's lock: nothing waits for it. Each instance has a
// container of its own, so its files can't use up the memory another one's count needs. They get their turn in the order
// of ids.
func (m *manager) usage(ctx context.Context, ids []string) (map[string]managerapi.Usage, error) {
	volumes, err := m.volumes(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]managerapi.Usage{}
	if len(volumes) == 0 {
		return out, nil
	}
	round, cancel := context.WithTimeout(ctx, roundTime)
	defer cancel()
	var mu sync.Mutex // guards out and errs
	var errs []error
	var wg sync.WaitGroup
	for _, id := range ids {
		of, ok := volumes[id]
		if !ok {
			continue
		}
		if !m.place(round) {
			mu.Lock()
			out[id] = managerapi.Usage{Skipped: true}
			mu.Unlock()
			continue
		}
		wg.Go(func() {
			defer func() { <-m.places }()
			measuring, cancel := context.WithTimeout(ctx, measureTime)
			defer cancel()
			u, err := m.measure(measuring, of)
			mu.Lock()
			defer mu.Unlock()
			out[id] = u
			if err != nil {
				slog.Warn("measuring an instance", "instance", id, "error", err)
				errs = append(errs, err)
			}
		})
	}
	wg.Wait()
	if len(errs) == len(volumes) {
		return nil, errors.Join(errs...)
	}

	// One of a backup that is there outside a call is only left over, and changes nothing in the volumes.
	helpers, err := m.helpers(ctx, labelHelper+"="+restoring)
	if err != nil {
		return nil, err
	}
	for id, u := range out {
		u.Busy = len(m.lock(id)) > 0 || slices.ContainsFunc(helpers, func(c container.Summary) bool { return c.Labels[labelInstance] == id })
		out[id] = u
	}
	return out, nil
}

// usageStill is usage for one instance that may not change meanwhile: its programs are held. It has the instance's lock.
func (m *manager) usageStill(ctx context.Context, id string) (managerapi.Usage, error) {
	c, err := m.instance(ctx, id)
	if err != nil {
		return managerapi.Usage{}, err
	}
	volumes, err := m.volumes(ctx, []string{id}) // before the programs are held: Docker may let this wait for long
	if err != nil || len(volumes) == 0 {
		return managerapi.Usage{}, err
	}
	if !m.place(ctx) { // before the programs are held too
		return managerapi.Usage{}, ctx.Err()
	}
	defer func() { <-m.places }()
	measuring, cancel := context.WithTimeout(ctx, measureTime)
	defer cancel()
	if running(c) {
		if _, err := m.docker.ContainerPause(ctx, c.ID, client.ContainerPauseOptions{}); err != nil {
			return managerapi.Usage{}, err
		}
		letGo := sync.OnceFunc(func() { m.unpause(ctx, id, c.ID) })
		defer letGo()
		context.AfterFunc(measuring, letGo) // whatever Docker still keeps the count waiting for then
	}
	return m.measure(measuring, volumes[id])
}

func (m *manager) unpause(ctx context.Context, id, container string) {
	if _, err := m.docker.ContainerUnpause(context.WithoutCancel(ctx), container, client.ContainerUnpauseOptions{}); err != nil {
		slog.Error("letting an instance go on", "instance", id, "error", err) // repair tries again
	}
}

// measure runs measureScript over an instance's home and /tmp. What it could not count is -1.
func (m *manager) measure(ctx context.Context, volumes [2]*volume.Volume) (managerapi.Usage, error) {
	var u managerapi.Usage
	of := map[string]*managerapi.VolumeUsage{}
	made := map[string]int64{} // the limit it was made with
	o := runOptions{
		name: "ar-du-", cmd: []string{"sh", "-c", measureScript, "sh"},
		env:  []string{"LIMIT=" + strconv.FormatInt(m.diskLimit, 10), "BYTES_PER_FILE=" + strconv.Itoa(managerapi.BytesPerFile)},
		caps: []string{"DAC_READ_SEARCH"}, // a user can't hide files from the count by closing a folder
	}
	for i, v := range volumes {
		if v == nil {
			continue
		}
		of[v.Name] = [2]*managerapi.VolumeUsage{&u.Home, &u.Tmp}[i]
		*of[v.Name] = managerapi.VolumeUsage{Used: -1, Files: -1, Limit: m.diskLimit}
		made[v.Name], _ = strconv.ParseInt(v.Options["size"], 10, 64)
		o.cmd = append(o.cmd, v.Name+":"+strconv.FormatInt(made[v.Name], 10))
		// The folder and not the volume, so that nobody is kept from removing the volume meanwhile.
		o.mounts = append(o.mounts, mount.Mount{Type: mount.TypeBind, Source: v.Mountpoint, Target: "/m/" + v.Name, ReadOnly: true})
	}
	lines, err := m.run(ctx, o)
	var exit exitError
	if errors.As(err, &exit) || errors.Is(err, errRunTime) {
		slog.Warn("part of an instance stays unmeasured", "volumes", o.cmd[4:], "error", err)
	} else if err != nil {
		return u, err
	}
	for line := range strings.Lines(lines) {
		f := strings.Fields(line)
		if len(f) != 4 || of[f[0]] == nil {
			continue
		}
		v := of[f[0]]
		used, err1 := strconv.ParseInt(f[2], 10, 64)
		files, err2 := strconv.ParseInt(f[3], 10, 64)
		if err1 == nil && err2 == nil {
			v.Used, v.Files = used, files
		}
		if f[1] == "1" {
			v.Limit, v.Enforced = made[f[0]], true
		}
	}
	return u, nil
}

type runOptions struct {
	name           string // of the container, as it begins
	cmd, env, caps []string
	mounts         []mount.Mount
}

var errRunTime = errors.New("it took too long")

// run runs a program as root, without network, over folders of a user, who decides how much there is to do and to
// remember: so with a limit on memory, and on time by ctx. It returns what the program printed, also with an exitError
// and with errRunTime.
func (m *manager) run(ctx context.Context, o runOptions) (string, error) {
	name := o.name + rand.Text()
	if _, err := m.create(ctx, name, labelMeasure, "1", o); err != nil {
		return "", err
	}
	defer func() {
		if _, err := m.docker.ContainerRemove(context.WithoutCancel(ctx), name, client.ContainerRemoveOptions{Force: true}); err != nil {
			slog.Error("remove a container", "container", name, "error", err)
		}
	}()
	return m.await(ctx, name)
}

// create makes the container of run, with one label.
func (m *manager) create(ctx context.Context, name, label, value string, o runOptions) (id string, err error) {
	pids := int64(64)
	res, err := m.docker.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image: m.image, User: "0:0", Entrypoint: o.cmd[:1], Cmd: o.cmd[1:], Env: o.env,
			Labels: map[string]string{label: value}, NetworkDisabled: true,
		},
		HostConfig: &container.HostConfig{
			NetworkMode: "none", ReadonlyRootfs: true, CapDrop: []string{"ALL"}, CapAdd: o.caps,
			SecurityOpt: []string{"no-new-privileges"},
			Mounts:      o.mounts,
			Resources:   container.Resources{Memory: 1 << 30, MemorySwap: 1 << 30, PidsLimit: &pids},
		},
	})
	return res.ID, err
}

// await starts the container, unless it runs already, and returns what run does.
func (m *manager) await(ctx context.Context, name string) (string, error) {
	if _, err := m.docker.ContainerStart(ctx, name, client.ContainerStartOptions{}); err != nil {
		return "", err
	}
	var code int64
	wait := m.docker.ContainerWait(ctx, name, client.ContainerWaitOptions{})
	select {
	case err := <-wait.Error:
		if ctx.Err() == nil {
			return "", err
		}
	case res := <-wait.Result:
		code = res.StatusCode
	}
	logs, err := m.docker.ContainerLogs(context.WithoutCancel(ctx), name, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return "", err
	}
	defer logs.Close()
	var out, errs strings.Builder
	_, err = stdcopy.StdCopy(&out, &errs, io.LimitReader(logs, 64<<10))
	switch {
	case ctx.Err() != nil:
		return out.String(), errRunTime
	case code != 0:
		return out.String(), exitError{code, errs.String()}
	}
	return out.String(), err
}

// removeMeasures removes the containers of run that a manager left when it was cut off.
func (m *manager) removeMeasures(ctx context.Context, left []container.Summary) {
	for _, c := range left {
		if _, err := m.docker.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true}); err != nil {
			slog.Error("remove a measuring container", "error", err)
		}
	}
}

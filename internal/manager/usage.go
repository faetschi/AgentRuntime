package manager

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	labelMeasure = "agentruntime.measure"
	// measureTime bounds one measurement. What it did not reach by then stays unmeasured.
	measureTime = 2 * time.Minute

	// Docker's own count leaves out volumes with options, which limited ones are. So du runs over them, read-only and
	// four at a time. df says whether a limit holds: it then reports the limit as the size.
	// Arguments: "soft" or "", then <volume>:<limit it was made with> each. Lines: <volume> <enforced> <bytes or -1>.
	measureScript = `soft=$1; shift
printf '%s\n' "$@" | xargs -n 1 -P 4 sh -c '
name=${1%:*} limit=${1#*:} enforced=0 used=
[ "$limit" = 0 ] || [ "$(df -B1 --output=size "/m/$name" | tail -1)" -ne "$limit" ] || enforced=1
[ "$0$enforced" = soft1 ] || used=$(du -s -B1 "/m/$name" 2>/dev/null | cut -f1)
echo "$name $enforced ${used:--1}"' "$soft"`
)

// usage measures the volumes of these instances. It takes no instance's lock: nothing waits for it.
func (m *manager) usage(ctx context.Context, ids []string, soft bool) (map[string]managerapi.Usage, error) {
	list, err := m.docker.VolumeList(ctx, client.VolumeListOptions{Filters: make(client.Filters).Add("label", labelInstance)})
	if err != nil {
		return nil, err
	}
	out := map[string]managerapi.Usage{}
	type volume struct {
		id   string
		home bool
		made int64 // the limit it was made with
	}
	volumes := map[string]volume{}
	of := func(u *managerapi.Usage, home bool) *managerapi.VolumeUsage {
		if home {
			return &u.Home
		}
		return &u.Tmp
	}
	args := []string{""}
	if soft {
		args[0] = "soft"
	}
	var mounts []mount.Mount
	for _, v := range list.Items {
		id := v.Labels[labelInstance]
		home := v.Name == managerapi.VolumeName(id)
		if !slices.Contains(ids, id) || !home && !strings.HasPrefix(v.Name, managerapi.TmpVolumeName(id)) {
			continue
		}
		made, _ := strconv.ParseInt(v.Options["size"], 10, 64)
		volumes[v.Name] = volume{id, home, made}
		u := out[id]
		*of(&u, home) = managerapi.VolumeUsage{Used: -1, Limit: m.diskLimit}
		out[id] = u
		args = append(args, v.Name+":"+strconv.FormatInt(made, 10))
		// The folder and not the volume, so that nobody is kept from removing the volume meanwhile.
		mounts = append(mounts, mount.Mount{Type: mount.TypeBind, Source: v.Mountpoint, Target: "/m/" + v.Name, ReadOnly: true})
	}
	if len(mounts) == 0 {
		return out, nil
	}
	lines, err := m.measure(ctx, args, mounts)
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(lines) {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		v, ok := volumes[f[0]]
		if !ok {
			continue
		}
		u := out[v.id]
		if used, err := strconv.ParseInt(f[2], 10, 64); err == nil {
			of(&u, v.home).Used = used
		}
		if f[1] == "1" {
			of(&u, v.home).Limit, of(&u, v.home).Enforced = v.made, true
		}
		out[v.id] = u
	}

	helpers, err := m.helpers(ctx)
	if err != nil {
		return nil, err
	}
	for id, u := range out {
		u.Busy = len(m.lock(id)) > 0 || slices.ContainsFunc(helpers, func(c container.Summary) bool { return c.Labels[labelInstance] == id })
		out[id] = u
	}
	return out, nil
}

// measure runs measureScript over the mounts and returns what it printed, also when its time ran out.
func (m *manager) measure(ctx context.Context, args []string, mounts []mount.Mount) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, measureTime)
	defer cancel()
	name := "ar-du-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := m.docker.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image: m.image, User: "0:0", Entrypoint: []string{"sh", "-c", measureScript, "sh"}, Cmd: args,
			Labels: map[string]string{labelMeasure: "1"}, NetworkDisabled: true,
		},
		HostConfig: &container.HostConfig{
			NetworkMode: "none", ReadonlyRootfs: true, CapDrop: []string{"ALL"},
			CapAdd:      []string{"DAC_READ_SEARCH"}, // a user can't hide files from the count by closing a folder
			SecurityOpt: []string{"no-new-privileges"},
			Mounts:      mounts,
		},
	}); err != nil {
		return "", err
	}
	after := context.WithoutCancel(ctx)
	defer func() {
		if _, err := m.docker.ContainerRemove(after, name, client.ContainerRemoveOptions{Force: true}); err != nil {
			slog.Error("remove the measuring container", "error", err)
		}
	}()
	if _, err := m.docker.ContainerStart(ctx, name, client.ContainerStartOptions{}); err != nil {
		return "", err
	}
	wait := m.docker.ContainerWait(ctx, name, client.ContainerWaitOptions{})
	select {
	case err := <-wait.Error:
		if ctx.Err() == nil {
			return "", err
		}
		slog.Warn("measuring the volumes took too long, some stay unmeasured", "after", measureTime)
	case <-wait.Result:
	}
	logs, err := m.docker.ContainerLogs(after, name, client.ContainerLogsOptions{ShowStdout: true})
	if err != nil {
		return "", err
	}
	defer logs.Close()
	var out strings.Builder
	_, err = stdcopy.StdCopy(&out, io.Discard, io.LimitReader(logs, 1<<20))
	return out.String(), err
}

// removeMeasures removes what a manager that was cut off left of its measurements.
func (m *manager) removeMeasures(ctx context.Context) {
	list, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", labelMeasure)})
	if err != nil {
		slog.Error("listing measuring containers", "error", err)
		return
	}
	for _, c := range list.Items {
		if _, err := m.docker.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true}); err != nil {
			slog.Error("remove a measuring container", "error", err)
		}
	}
}

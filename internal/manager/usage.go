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

	// Docker's own count leaves out volumes with options, which limited ones are. So this counts, read-only and four
	// volumes at a time. df says whether a limit holds: it then reports the limit as the size. A file with several names
	// counts once. The count ends once there are too many files, so nobody can make it take for ever that way.
	// Arguments: <volume>:<limit it was made with> each. Environment: LIMIT is the setting. Lines: <volume> <enforced>
	// <bytes> <files>, the last two -1 when not counted.
	measureScript = `printf '%s\n' "$@" | xargs -n 1 -P 4 sh -c '
name=${1%:*} limit=${1#*:} enforced=1
[ "$limit" != 0 ] && [ "$(df -B1 --output=size "/m/$name" | tail -1)" -eq "$limit" ] || { enforced=0 limit=$LIMIT; }
counted=$(find "/m/$name" -printf "%y %n %i %b\n" 2>/dev/null | awk -v most=$((limit / BYTES_PER_FILE)) "
	\$1 != \"d\" && \$2 > 1 && seen[\$3]++ { next }
	{ blocks += \$4; if (++files > most && most) exit }
	END { if (files) printf \"%.0f %.0f\", blocks * 512, files }")
echo "$name $enforced ${counted:--1 -1}"' sh`
)

// usage measures the volumes of these instances. It takes no instance's lock: nothing waits for it.
func (m *manager) usage(ctx context.Context, ids []string) (map[string]managerapi.Usage, error) {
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
	var args []string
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
		*of(&u, home) = managerapi.VolumeUsage{Used: -1, Files: -1, Limit: m.diskLimit}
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
		if len(f) != 4 {
			continue
		}
		v, ok := volumes[f[0]]
		if !ok {
			continue
		}
		u := out[v.id]
		used, err1 := strconv.ParseInt(f[2], 10, 64)
		files, err2 := strconv.ParseInt(f[3], 10, 64)
		if err1 == nil && err2 == nil {
			of(&u, v.home).Used, of(&u, v.home).Files = used, files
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
	pids := int64(64)
	if _, err := m.docker.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image: m.image, User: "0:0", Entrypoint: []string{"sh", "-c", measureScript, "sh"}, Cmd: args,
			Env:    []string{"LIMIT=" + strconv.FormatInt(m.diskLimit, 10), "BYTES_PER_FILE=" + strconv.Itoa(managerapi.BytesPerFile)},
			Labels: map[string]string{labelMeasure: "1"}, NetworkDisabled: true,
		},
		HostConfig: &container.HostConfig{
			NetworkMode: "none", ReadonlyRootfs: true, CapDrop: []string{"ALL"},
			CapAdd:      []string{"DAC_READ_SEARCH"}, // a user can't hide files from the count by closing a folder
			SecurityOpt: []string{"no-new-privileges"},
			Mounts:      mounts,
			// The members decide how much there is to count and to remember.
			Resources: container.Resources{Memory: 1 << 30, MemorySwap: 1 << 30, PidsLimit: &pids},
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

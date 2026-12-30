package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	// emptyTime bounds the emptying of one volume. What is left then goes the next time.
	emptyTime = time.Hour

	// emptyProgram, for node -e, empties the folders it is given. A user can nest millions of folders in seconds. rm and
	// find -delete then take hours or days, as each step back up costs more the deeper it is. Docker runs out of open
	// files and makes everyone else's volumes wait meanwhile. So this moves each folder's folders to the top first. Where
	// the disk is too full for that, it goes down instead, until something is deleted.
	// No single quotes: it is in a shell script too.
	emptyProgram = `
const fs = require("fs"), slash = Buffer.from("/"), tag = "." + crypto.randomUUID() + "-"
let moved = 0
function empty(dir, top) { // false if it was empty
	const entries = fs.opendirSync(dir, { encoding: "buffer" })
	let found = false
	for (let e; (e = entries.readSync()); found = true) {
		const path = Buffer.concat([dir, slash, e.name])
		if (!e.isDirectory()) {
			fs.unlinkSync(path)
			continue
		}
		if (dir !== top) try {
			fs.renameSync(path, Buffer.concat([top, slash, Buffer.from(tag + moved++)]))
			continue
		} catch {}
		while (empty(path, top)) {}
		fs.rmdirSync(path)
	}
	entries.closeSync()
	return found
}
for (const name of process.argv.slice(1)) {
	const top = Buffer.from(name)
	if (fs.lstatSync(top, { throwIfNoEntry: false })?.isDirectory()) while (empty(top, top)) {}
}`
)

// tmpVolumes lists the instance's volumes of temporary files. The newest is its container's, if it has one.
func (m *manager) tmpVolumes(ctx context.Context, id string) ([]volume.Volume, error) {
	list, err := m.docker.VolumeList(ctx, client.VolumeListOptions{Filters: make(client.Filters).Add("label", labelInstance+"="+id)})
	if err != nil {
		return nil, err
	}
	var out []volume.Volume
	for _, v := range list.Items {
		if strings.HasPrefix(v.Name, managerapi.TmpVolumeName(id)) {
			out = append(out, v)
		}
	}
	return out, nil
}

// dropTmp removes volumes of temporary files that no container uses any more. It takes as long as their users made it
// take, so nothing waits for it.
func (m *manager) dropTmp(ctx context.Context, volumes []volume.Volume) {
	for _, v := range volumes {
		if err := m.dropVolume(ctx, v); err != nil {
			slog.Error("temporary files still take up disk space; the instance's next new container or the manager's next start tries again",
				"volume", v.Name, "error", err)
		}
	}
}

// dropLeftTmp removes the volumes of temporary files that were left when removing them failed or was cut off.
func (m *manager) dropLeftTmp(ctx context.Context) {
	list, err := m.docker.VolumeList(ctx, client.VolumeListOptions{Filters: make(client.Filters).Add("label", labelInstance)})
	if err != nil {
		slog.Error("listing volumes", "error", err)
		return
	}
	seen := map[string]bool{}
	for _, v := range list.Items {
		id := v.Labels[labelInstance]
		if seen[id] {
			continue
		}
		seen[id] = true
		left, err := m.leftTmp(ctx, id)
		if err != nil {
			slog.Error("looking for old temporary files", "instance", id, "error", err)
		}
		m.dropTmp(ctx, left)
	}
}

// leftTmp lists what of the instance's temporary files is not its container's.
func (m *manager) leftTmp(ctx context.Context, id string) ([]volume.Volume, error) {
	// A volume that was just made has no container yet.
	lock := m.lock(id)
	lock <- struct{}{}
	defer func() { <-lock }()
	c, err := m.inspect(ctx, managerapi.ContainerName(id))
	if err != nil {
		return nil, err
	}
	volumes, err := m.tmpVolumes(ctx, id)
	return slices.DeleteFunc(volumes, func(v volume.Volume) bool {
		return c != nil && slices.ContainsFunc(c.Mounts, func(p container.MountPoint) bool { return p.Name == v.Name })
	}), err
}

// dropVolume empties a volume that no container uses, and only then lets Docker remove it.
func (m *manager) dropVolume(ctx context.Context, v volume.Volume) error {
	if _, going := m.dropping.LoadOrStore(v.Name, true); going {
		return nil
	}
	defer m.dropping.Delete(v.Name)
	empty, cancel := context.WithTimeout(ctx, emptyTime)
	defer cancel()
	_, err := m.run(empty, runOptions{
		name: "ar-rm-", cmd: []string{"node", "-e", emptyProgram, "/data"},
		caps: []string{"DAC_OVERRIDE", "FOWNER"}, // the files are other users', and folders may be closed
		// The folder and not the volume, which can't be mounted on a server that no longer enforces its limit.
		mounts: []mount.Mount{{Type: mount.TypeBind, Source: v.Mountpoint, Target: "/data"}},
	})
	if err != nil {
		return fmt.Errorf("emptying: %w", err)
	}
	if _, err := m.docker.VolumeRemove(ctx, v.Name, client.VolumeRemoveOptions{}); !errdefs.IsNotFound(err) {
		return err
	}
	return nil
}

// RemoveVolume is the command that removes an instance's volume for good, in place of docker volume rm.
func RemoveVolume(ctx context.Context, name string) error {
	cfg, err := configFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	docker, err := client.New(client.FromEnv)
	if err != nil {
		return err
	}
	defer docker.Close()
	return (&manager{config: cfg, docker: docker}).removeVolume(ctx, name)
}

func (m *manager) removeVolume(ctx context.Context, name string) error {
	res, err := m.docker.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err != nil {
		return err
	}
	if res.Volume.Labels[labelInstance] == "" {
		return errors.New("not a volume of an instance")
	}
	used, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("volume", name)})
	if err != nil {
		return err
	}
	if len(used.Items) > 0 {
		return fmt.Errorf("container %s uses it", strings.Join(used.Items[0].Names, " "))
	}
	return m.dropVolume(ctx, res.Volume)
}

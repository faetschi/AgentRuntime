package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	// labelRemove, with the volume's name, is on the container that empties an instance's home before it is removed.
	labelRemove = "agentruntime.remove"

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
	if _, err := m.run(empty, emptying(v)); err != nil {
		return fmt.Errorf("emptying: %w", err)
	}
	if _, err := m.docker.VolumeRemove(ctx, v.Name, client.VolumeRemoveOptions{}); !errdefs.IsNotFound(err) {
		return err
	}
	return nil
}

func emptying(v volume.Volume) runOptions {
	return runOptions{
		name: "ar-rm-", cmd: []string{"node", "-e", emptyProgram, "/data"},
		caps: []string{"DAC_OVERRIDE", "FOWNER"}, // the files are other users', and folders may be closed
		// The folder and not the volume, which can't be mounted on a server that no longer enforces its limit.
		mounts: []mount.Mount{{Type: mount.TypeBind, Source: v.Mountpoint, Target: "/data"}},
	}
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
	id := res.Volume.Labels[labelInstance]
	if id == "" {
		return errors.New("not a volume of an instance")
	}
	if name != managerapi.VolumeName(id) {
		// A volume of temporary files whose container is gone never gets another one.
		if err := m.unused(ctx, name); err != nil {
			return err
		}
		return m.dropVolume(ctx, res.Volume)
	}

	// The container that empties the home has the name of the instance's own until the volume is gone. So nobody can open
	// the instance meanwhile, and whatever else would use the home finds it: see instance and helper.
	taken := managerapi.ContainerName(id)
	c, err := m.inspect(ctx, taken)
	if err != nil {
		return err
	}
	var remover string
	began := false
	if c != nil && c.Config.Labels[labelRemove] == name && !c.State.Running { // left by one that failed or was cut off
		remover, began = c.ID, c.State.Status != container.StateCreated
	} else if remover, err = m.create(ctx, taken, labelRemove, name, emptying(res.Volume)); errdefs.IsConflict(err) {
		return fmt.Errorf("container %s uses it, or is emptying it already", taken)
	} else if err != nil {
		return err
	}
	// Only now, so that a backup or restore either is seen here or sees the container.
	if err := m.unused(ctx, name); err != nil {
		if !began {
			// Without force: it stays if another call of the command has started it.
			_, removeErr := m.docker.ContainerRemove(context.WithoutCancel(ctx), remover, client.ContainerRemoveOptions{})
			err = errors.Join(err, removeErr)
		}
		return err
	}
	if err := m.removeHome(ctx, remover, name); err != nil {
		return fmt.Errorf("not finished, and the instance stays closed until it is; run the command again: %w", err)
	}
	return nil
}

// unused is an error if a container uses the volume.
func (m *manager) unused(ctx context.Context, name string) error {
	used, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("volume", name)})
	if err != nil {
		return err
	}
	if len(used.Items) > 0 {
		return fmt.Errorf("container %s uses it", strings.Join(used.Items[0].Names, " "))
	}
	return nil
}

// removeHome lets the container empty the home, or waits until it has, and removes the volume and then the container.
// If that fails the container stays, and with it the instance closed: nobody may work in half a home.
func (m *manager) removeHome(ctx context.Context, remover, name string) error {
	if _, err := m.docker.VolumeInspect(ctx, name, client.VolumeInspectOptions{}); err == nil {
		if _, err := m.await(ctx, remover); err != nil {
			return fmt.Errorf("emptying: %w", err)
		}
		if _, err := m.docker.VolumeRemove(ctx, name, client.VolumeRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
			return err
		}
	} else if !errdefs.IsNotFound(err) {
		return err
	}
	// By its ID: the instance may have a container of its own again.
	_, err := m.docker.ContainerRemove(context.WithoutCancel(ctx), remover, client.ContainerRemoveOptions{Force: true})
	if errdefs.IsNotFound(err) {
		return nil
	}
	return err
}

// labelled lists the containers with this label. When the manager starts, the calls and commands that made those that
// measure or empty volumes are cut off.
func (m *manager) labelled(ctx context.Context, label string) ([]container.Summary, error) {
	list, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", label)})
	return list.Items, err
}

// finishRemovals removes the homes whose removal was cut off, each on its own: one may take long.
func (m *manager) finishRemovals(ctx context.Context, left []container.Summary) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, c := range left {
		wg.Go(func() {
			name := c.Labels[labelRemove]
			var err error
			if c.State == container.StateCreated { // nothing is deleted yet, and perhaps the volume is used
				_, err = m.docker.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{})
			} else {
				slog.Warn("finishing the removal of a volume after an interruption", "volume", name)
				err = m.removeHome(ctx, c.ID, name)
			}
			if err != nil && ctx.Err() == nil {
				slog.Error("a volume is not removed, and its instance stays closed until it is; run agentruntime volume rm again",
					"volume", name, "error", err)
			}
		})
	}
}

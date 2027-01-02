package manager

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// emptyProgram, for node -e, empties /data. A user can nest millions of folders in seconds. rm and find -delete then
// take hours or days, as each step back up costs more the deeper it is. Docker runs out of open files and makes everyone
// else's volumes wait meanwhile. So this moves each folder's folders to the top first. Where the disk is too full for
// that, it goes down instead, until something is deleted.
const emptyProgram = `
const fs = require("fs"), slash = Buffer.from("/"), top = Buffer.from("/data"), tag = "." + crypto.randomUUID() + "-"
let moved = 0
function empty(dir) { // false if it was empty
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
		while (empty(path)) {}
		fs.rmdirSync(path)
	}
	entries.closeSync()
	return found
}
while (empty(top)) {}`

// discards is the manager's own state: the names of the volumes to be removed. A new home is one of them until it is
// complete. So at any time an instance's data is in the one home that is not listed here, and one write of the file
// replaces an old home with a new one.
type discards struct {
	path  string
	mu    sync.Mutex
	names []string
}

// load reads the file and forgets volumes that are gone, and those an instance's container uses: only an older version
// makes one for a volume on the list, so people may have worked in it since. Without a file, or with a damaged one, the
// list is empty and lost. That matters only for what was going on then, see takeOver and home.
func (d *discards) load(volumes []volume.Volume, instances []container.Summary) (lost bool, err error) {
	raw, err := os.ReadFile(d.path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		slog.Error("the list of volumes to remove is damaged; starting a new one", "file", d.path, "error", err)
		return true, nil
	}
	d.names = slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return !slices.ContainsFunc(volumes, func(v volume.Volume) bool { return v.Name == name }) ||
			slices.ContainsFunc(instances, func(c container.Summary) bool {
				return slices.ContainsFunc(c.Mounts, func(p container.MountPoint) bool { return p.Name == name })
			})
	})
	if len(d.names) < len(names) {
		if err := d.write(d.names); err != nil { // on a full disk; the next change writes it
			slog.Error("writing the list of volumes to remove", "error", err)
		}
	}
	return false, nil
}

// all is the list as it is now. Who looks for homes takes it before asking Docker for the volumes: the background removes
// a volume first and its name after that, so one that is gone meanwhile would else be taken for a home.
func (d *discards) all() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.names // replaced as a whole, never changed
}

func (d *discards) has(name string) bool { return slices.Contains(d.all(), name) }

// change takes keep from the list and adds the others, in one step.
func (d *discards) change(keep string, discard ...string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	names := slices.DeleteFunc(slices.Clone(d.names), func(name string) bool { return name == keep || slices.Contains(discard, name) })
	names = append(names, discard...)
	if slices.Equal(names, d.names) {
		return nil
	}
	return d.write(names)
}

func (d *discards) write(names []string) error {
	raw, err := json.Marshal(names)
	if err != nil {
		return err
	}
	tmp := d.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, d.path); err != nil {
		return err
	}
	d.names = names
	if runtime.GOOS == "windows" { // only in tests; it can't sync a folder
		return nil
	}
	dir, err := os.Open(filepath.Dir(d.path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// Each new volume gets a name none had before: Docker puts no limit on a volume with the name of a limited one it had
// since it started. No instance ID has two dashes in a row, so a home is never named like another instance's.
// It is random, as two may be made in one tick of the clock. A /tmp has the time in it: the newest one counts.
func newHome(id string) string {
	return managerapi.VolumeName(id) + "--" + strings.ToLower(rand.Text())
}
func newTmp(id string) string {
	return managerapi.TmpVolumeName(id) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func isTmp(id string, v volume.Volume) bool {
	return strings.HasPrefix(v.Name, managerapi.TmpVolumeName(id))
}

func (m *manager) instanceVolumes(ctx context.Context, id string) ([]volume.Volume, error) {
	list, err := m.docker.VolumeList(ctx, client.VolumeListOptions{Filters: make(client.Filters).Add("label", labelInstance+"="+id)})
	return list.Items, err
}

// homes names the volumes that may hold the instance's data.
func (m *manager) homes(ctx context.Context, id string) ([]string, error) {
	discards := m.discards.all()
	volumes, err := m.instanceVolumes(ctx, id)
	var names []string
	for _, v := range volumes {
		if !isTmp(id, v) && !slices.Contains(discards, v.Name) {
			names = append(names, v.Name)
		}
	}
	return names, err
}

// home names the volume with the instance's data, empty if there is none yet. There are several only when the list of
// discards was lost in the middle of a change, or see takeOver. Then nobody can tell which one is whole, so the instance
// stays closed.
func (m *manager) home(ctx context.Context, id string) (string, error) {
	homes, err := m.homes(ctx, id)
	if err != nil || len(homes) == 0 {
		return "", err
	}
	if len(homes) > 1 {
		return "", unavailable(managerapi.CodeRestore, fmt.Sprintf("a restore or removal was cut off, and it is not known which of these volumes has the whole data "+
			"of this instance: %s. Nothing was deleted; docs/troubleshooting.md says what to do", strings.Join(homes, ", ")))
	}
	return homes[0], nil
}

// tidy removes, in the background, the instance's volumes to be discarded and the /tmp of earlier containers. That takes
// as long as their users made it take, so nothing waits for it. The caller has the instance's lock.
func (m *manager) tidy(ctx context.Context, id string) {
	looking, cancel := cleanup(ctx)
	defer cancel()
	c, err := m.inspect(looking, managerapi.ContainerName(id))
	if err == nil {
		var volumes []volume.Volume
		volumes, err = m.instanceVolumes(looking, id)
		volumes = slices.DeleteFunc(volumes, func(v volume.Volume) bool {
			used := c != nil && slices.ContainsFunc(c.Mounts, func(p container.MountPoint) bool { return p.Name == v.Name })
			return !m.discards.has(v.Name) && (used || !isTmp(id, v))
		})
		go func() {
			ctx := context.WithoutCancel(ctx) // however long it takes
			for _, v := range volumes {
				if err := m.dropVolume(ctx, v); err != nil {
					slog.Error("a volume still takes up disk space; the instance's next change or the manager's next start tries again",
						"volume", v.Name, "error", err)
				}
			}
		}()
	}
	if err != nil {
		slog.Error("looking for volumes to remove", "instance", id, "error", err)
	}
}

// dropVolume empties a volume that no container uses, and only then lets Docker remove it.
func (m *manager) dropVolume(ctx context.Context, v volume.Volume) error {
	if _, going := m.dropping.LoadOrStore(v.Name, true); going {
		return nil
	}
	defer m.dropping.Delete(v.Name)
	if err := m.unused(ctx, v.Name); err != nil {
		return err
	}
	if _, err := m.run(ctx, runOptions{
		name: "ar-rm-", cmd: []string{"node", "-e", emptyProgram},
		caps: []string{"DAC_OVERRIDE", "FOWNER"}, // the files are other users', and folders may be closed
		// The folder and not the volume, which can't be mounted on a server that no longer enforces its limit.
		mounts: []mount.Mount{{Type: mount.TypeBind, Source: v.Mountpoint, Target: "/data"}},
	}); err != nil {
		return fmt.Errorf("emptying: %w", err)
	}
	if _, err := m.docker.VolumeRemove(ctx, v.Name, client.VolumeRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return err
	}
	return m.discards.change(v.Name)
}

// RemoveVolume is the command that removes an instance's volume for good, in place of docker volume rm. The running
// manager does it, in the instance's turn.
func RemoveVolume(ctx context.Context, name string) error {
	secret, err := keys.FromEnv()
	if err != nil {
		return err
	}
	docker, err := client.New(client.FromEnv)
	if err != nil {
		return err
	}
	defer docker.Close()
	res, err := docker.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err != nil {
		return err
	}
	id := res.Volume.Labels[labelInstance]
	if !keys.ValidInstanceID(id) {
		return errors.New("not a volume of an instance")
	}
	manager := managerapi.Client{BaseURL: "http://127.0.0.1:8081", Token: secret.Manager()}
	if err := manager.RemoveVolume(ctx, id, name); err != nil {
		return err
	}
	fmt.Println("The volume is being removed in the background. If that fails, the manager's log says so.")
	return nil
}

func (m *manager) removeVolume(ctx context.Context, id, name string) error {
	volumes, err := m.instanceVolumes(ctx, id)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(volumes, func(v volume.Volume) bool { return v.Name == name }) {
		return invalid("not a volume of this instance")
	}
	if err := m.unused(ctx, name); err != nil {
		return err
	}
	if err := m.discards.change("", name); err != nil {
		return err
	}
	m.tidy(ctx, id)
	return nil
}

// unused is an error if a container uses the volume.
func (m *manager) unused(ctx context.Context, name string) error {
	used, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("volume", name)})
	if err != nil {
		return err
	}
	if len(used.Items) > 0 {
		return invalid(fmt.Sprintf("container %s uses it", strings.Join(used.Items[0].Names, " ")))
	}
	return nil
}

// labelled lists the containers with this label.
func (m *manager) labelled(ctx context.Context, label string) ([]container.Summary, error) {
	list, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", label)})
	return list.Items, err
}

// takeOver follows a manager that may have been cut off anywhere. When it returns, nothing half done can be taken for an
// instance's data any more; clearing up goes on in the background, so one instance's trouble does not keep the others
// waiting.
func (m *manager) takeOver(ctx context.Context) error {
	left, err := m.labelled(ctx, labelMeasure)
	if err != nil {
		return fmt.Errorf("docker: %w", err)
	}
	instances, err := m.labelled(ctx, labelConfig)
	if err != nil {
		return fmt.Errorf("docker: %w", err)
	}
	list, err := m.docker.VolumeList(ctx, client.VolumeListOptions{Filters: make(client.Filters).Add("label", labelInstance)})
	if err != nil {
		return fmt.Errorf("docker: %w", err)
	}
	lost, err := m.discards.load(list.Items, instances)
	if err != nil {
		return fmt.Errorf("list of volumes to remove: %w", err)
	}
	for _, v := range list.Items {
		id := v.Labels[labelInstance]
		if lost && !isTmp(id, v) && slices.ContainsFunc(left, func(c container.Summary) bool {
			return slices.ContainsFunc(c.Mounts, func(p container.MountPoint) bool {
				return p.Destination == "/data" && p.RW && (p.Name == v.Name || p.Source == v.Mountpoint)
			})
		}) { // it was being filled or emptied, so the instance must stay closed: see takeOverOld
			if err := m.createVolume(ctx, id, newHome(id)); err != nil {
				return err
			}
		}
	}
	old, restores, err := m.takeOverOld(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(backupTime)
	go func() {
		m.removeContainers(ctx, append(left, old...))
		if _, err := m.helper(ctx, "", false, unfinishedScript, now); err != nil {
			slog.Error("delete unfinished backups", "error", err)
		}
		for id, file := range restores {
			go m.restoreAgain(ctx, id, file)
		}
		seen := map[string]bool{}
		for _, v := range list.Items {
			if id := v.Labels[labelInstance]; !seen[id] {
				seen[id] = true
				lock := m.lock(id)
				lock <- struct{}{}
				m.tidy(ctx, id)
				<-lock
			}
		}
	}()
	return nil
}

// takeOverOld sees to what versions until 2026-12 left: they restored inside the home, in a container that told of it,
// and removed a home in a container with the name of the instance's. It returns the containers to remove, and the backup
// to restore again for each instance whose restore was cut off. It can go once no server has such a version.
func (m *manager) takeOverOld(ctx context.Context) (left []container.Summary, restores map[string]string, err error) {
	helpers, err := m.labelled(ctx, "agentruntime.helper")
	removals, err2 := m.labelled(ctx, "agentruntime.remove")
	if err := errors.Join(err, err2); err != nil {
		return nil, nil, fmt.Errorf("docker: %w", err)
	}
	restores = map[string]string{}
	for _, c := range helpers {
		if c.Labels["agentruntime.helper"] == "restore" {
			id := c.Labels[labelInstance]
			restores[id] = c.Labels["agentruntime.file"]
			// The home may be a mix. A second one keeps the instance closed until a restore has replaced both.
			if err := m.createVolume(ctx, id, newHome(id)); err != nil {
				return nil, nil, err
			}
		}
	}
	for _, c := range removals {
		if c.State != container.StateCreated { // else nothing is deleted yet, and perhaps the volume is used
			if err := m.discards.change("", c.Labels["agentruntime.remove"]); err != nil {
				return nil, nil, err
			}
		}
	}
	return append(helpers, removals...), restores, nil
}

func (m *manager) restoreAgain(ctx context.Context, id, file string) {
	lock := m.lock(id)
	lock <- struct{}{}
	defer func() { <-lock }()
	slog.Warn("restoring again after an interruption", "instance", id, "file", file)
	if err := m.restore(ctx, id, file); err != nil {
		slog.Error("the instance stays closed until a backup is restored", "instance", id, "error", err)
	}
}

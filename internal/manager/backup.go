package manager

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	backupTime = "20060102T150405.000Z"
	// exit codes of restoreScript
	unreadable = 3
	noSpace    = 4

	// The instance user controls everything in /data. Only the two folders of a restore are ours there.
	backupScript = `set -e
umask 077
trap 'rm -f "/backup/$1.tmp"' EXIT
tar -C /data --sparse --anchored --exclude=./.agentruntime-new --exclude=./.agentruntime-old -czf "/backup/$1.tmp" . || exit 4
mv "/backup/$1.tmp" "/backup/$1"
sync`

	// Unpacked beside the current data and then swapped by renames. Running out of space or being interrupted while
	// unpacking leaves the current data as it was. The state file says how far the swap got, so resumeScript can finish it.
	// It is on the backup volume, out of the user's reach.
	restoreScript = `set -e
` + restoreNames + `
tar -tzf "/backup/$1" >/dev/null || exit 3
rm -rf $new $old
mkdir $new $old
tar -C $new -xzpf "/backup/$1" && sync || { rm -rf $new $old; exit 4; }
echo clearing >"$state.tmp" && mv "$state.tmp" "$state" && sync || exit 5
` + swapScript

	resumeScript = `set -e
` + restoreNames + `
[ -e "$state" ] || { rm -rf $new $old; exit 0; }
` + swapScript

	restoreNames = `cd /data
new=.agentruntime-new old=.agentruntime-old state="/backup/.restore-$2"`

	// Each step can be repeated.
	swapScript = `if [ "$(cat "$state")" = clearing ]; then
	find . -mindepth 1 -maxdepth 1 ! -name $new ! -name $old -exec mv -t $old {} +
	echo placing >"$state.tmp" && mv "$state.tmp" "$state" && sync || exit 5
fi
if [ -d $new ]; then
	find $new -mindepth 1 -maxdepth 1 -exec mv -t . {} +
	chown --reference=$new . && chmod --reference=$new .
fi
sync
rm -rf $new $old
rm -f "$state"
sync`
)

var backupStamp = regexp.MustCompile(`^\d{8}T\d{6}\.\d{3}Z\.tar\.gz$`)

// validBackupFile reports whether file is a plain name of a backup of this instance.
func validBackupFile(id, file string) bool {
	stamp, ok := strings.CutPrefix(file, id+"-")
	return ok && backupStamp.MatchString(stamp)
}

func (m *manager) backup(ctx context.Context, id string) (managerapi.BackupFile, error) {
	var none managerapi.BackupFile
	if _, err := m.docker.VolumeInspect(ctx, managerapi.VolumeName(id), client.VolumeInspectOptions{}); errdefs.IsNotFound(err) {
		return none, invalid("the instance has no data yet")
	} else if err != nil {
		return none, err
	}
	c, err := m.instance(ctx, id)
	if err != nil {
		return none, err
	}
	if err := m.diskFull(); err != nil {
		return none, err
	}
	if running(c) {
		defer m.reserve(id)()
	}
	if err := m.stop(ctx, id); err != nil {
		return none, err
	}
	file := id + "-" + time.Now().UTC().Format(backupTime) + ".tar.gz"
	err = m.helper(ctx, id, saving, backupScript, file)
	if running(c) {
		// A finished backup counts even if the instance does not come back; the next open starts it.
		if _, startErr := m.ensure(ctx, id); startErr != nil {
			slog.Error("start after backup", "instance", id, "error", startErr)
		}
	}
	var exit exitError
	if errors.As(err, &exit) && exit.code == noSpace {
		slog.Warn("backup failed", "instance", id, "error", err)
		return none, invalid("the backup could not be written, probably for lack of disk space; earlier backups are unchanged")
	}
	if err != nil {
		return none, fmt.Errorf("backup: %w", err)
	}
	return managerapi.BackupFile{File: file}, nil
}

func (m *manager) restore(ctx context.Context, id, file string) error {
	if !validBackupFile(id, file) {
		return invalid("not a backup file of this instance")
	}
	if err := m.stop(ctx, id); err != nil {
		return err
	}
	if err := m.createVolume(ctx, id); err != nil {
		return err
	}
	// Finishes an earlier restore that failed twice, before its folders are cleared away.
	if err := m.helper(ctx, id, restoring, resumeScript, file); err != nil {
		return err
	}
	err := m.helper(ctx, id, restoring, restoreScript, file)
	var exit exitError
	if errors.As(err, &exit) && exit.code == unreadable {
		slog.Warn("unreadable backup", "instance", id, "error", err)
		return invalid("the backup is missing or damaged; nothing was changed")
	}
	if errors.As(err, &exit) && exit.code == noSpace {
		slog.Warn("restore failed", "instance", id, "error", err)
		return invalid("the backup could not be unpacked, probably for lack of disk space; nothing was changed")
	}
	if err != nil {
		return errors.Join(err, m.helper(ctx, id, restoring, resumeScript, file))
	}
	return nil
}

// What a helper does, as its label.
const (
	saving    = "backup"
	restoring = "restore"
)

type exitError struct {
	code   int64
	output string
}

func (e exitError) Error() string { return fmt.Sprintf("exit %d: %s", e.code, e.output) }

// helperTimeout ends a helper that hangs, within opTimeout.
const helperTimeout = 5 * time.Hour

// helper runs a script as root, without network, over the instance volume (/data) and the backups (/backup).
func (m *manager) helper(ctx context.Context, id, task, script, file string) error {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(m.helperTime, helperTimeout))
	defer cancel()
	// Created if missing; an existing one is left as it is.
	if _, err := m.docker.VolumeCreate(ctx, client.VolumeCreateOptions{Name: m.backupVolume}); err != nil {
		return err
	}
	name := "ar-h-" + id
	remove := func() error {
		_, err := m.docker.ContainerRemove(context.WithoutCancel(ctx), name, client.ContainerRemoveOptions{Force: true})
		if errdefs.IsNotFound(err) {
			return nil
		}
		return err
	}
	if err := remove(); err != nil {
		return err
	}
	_, err := m.docker.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image:           m.image,
			User:            "0:0",
			Entrypoint:      []string{"sh", "-c", script, "sh"},
			Cmd:             []string{file, id},
			Labels:          map[string]string{labelInstance: id, labelHelper: task, labelFile: file},
			NetworkDisabled: true,
		},
		HostConfig: &container.HostConfig{
			NetworkMode: "none",
			CapDrop:     []string{"ALL"},
			// what root needs to read, replace and give back other users' files
			CapAdd:      []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID"},
			SecurityOpt: []string{"no-new-privileges"},
			Mounts: []mount.Mount{
				{Type: mount.TypeVolume, Source: managerapi.VolumeName(id), Target: "/data", ReadOnly: task == saving},
				{Type: mount.TypeVolume, Source: m.backupVolume, Target: "/backup"},
			},
		},
	})
	if err != nil {
		return err
	}
	defer func() {
		if err := remove(); err != nil {
			slog.Error("remove helper", "instance", id, "error", err)
		}
	}()
	if _, err := m.docker.ContainerStart(ctx, name, client.ContainerStartOptions{}); err != nil {
		return err
	}
	wait := m.docker.ContainerWait(ctx, name, client.ContainerWaitOptions{})
	select {
	case err := <-wait.Error:
		return err
	case res := <-wait.Result:
		if res.StatusCode == 0 {
			return nil
		}
		var out strings.Builder
		if logs, err := m.docker.ContainerLogs(ctx, name, client.ContainerLogsOptions{ShowStderr: true, ShowStdout: true, Tail: "20"}); err == nil {
			defer logs.Close()
			_, _ = stdcopy.StdCopy(&out, &out, io.LimitReader(logs, 8<<10))
		}
		return exitError{res.StatusCode, out.String()}
	}
}

// removeHelpers ends helpers a previous manager left behind, before anything else touches their volumes. A restore that
// was already swapping is finished, and an unfinished backup is deleted.
func (m *manager) removeHelpers(ctx context.Context) error {
	list, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", labelHelper)})
	if err != nil {
		return err
	}
	for _, c := range list.Items {
		id, file := c.Labels[labelInstance], c.Labels[labelFile]
		slog.Warn("cleaning up after an interruption", "instance", id, "task", c.Labels[labelHelper])
		// Stopped first, but removed only by the next helper, which has the same name: another interruption here
		// still leaves its label to find.
		if _, err := m.docker.ContainerKill(ctx, c.ID, client.ContainerKillOptions{}); err != nil && !errdefs.IsConflict(err) && !errdefs.IsNotFound(err) {
			return err
		}
		script := resumeScript
		if c.Labels[labelHelper] == saving {
			script = `rm -f "/backup/$1.tmp"`
		}
		if err := m.helper(ctx, id, c.Labels[labelHelper], script, file); err != nil {
			return fmt.Errorf("finish the interrupted %s of %s: %w", c.Labels[labelHelper], id, err)
		}
	}
	return nil
}

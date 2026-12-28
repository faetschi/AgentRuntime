package manager

import (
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

	backupScript = `set -e
umask 077
trap 'rm -f "/backup/$1.tmp"' EXIT
tar -C /data --exclude='./.agentruntime-*' -czf "/backup/$1.tmp" .
mv "/backup/$1.tmp" "/backup/$1"
sync`

	// Unpacked beside the current data and then swapped by renames, so running out of space or being
	// interrupted while unpacking leaves the current data as it was.
	restoreScript = `set -e
cd /data
new=.agentruntime-new old=.agentruntime-old
tar -tzf "/backup/$1" >/dev/null || exit 3
rm -rf $new $old
mkdir $new $old
tar -C $new -xzpf "/backup/$1" && sync || { rm -rf $new $old; exit 4; }
find . -mindepth 1 -maxdepth 1 ! -name $new ! -name $old -exec mv -t $old {} +
find $new -mindepth 1 -maxdepth 1 -exec mv -t . {} +
chown --reference=$new . && chmod --reference=$new .
rm -rf $new $old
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
	if err := m.stop(ctx, id); err != nil {
		return none, err
	}
	file := id + "-" + time.Now().UTC().Format(backupTime) + ".tar.gz"
	err = m.helper(ctx, id, true, backupScript, file)
	if running(c) {
		// A finished backup counts even if the instance does not come back; the next open starts it.
		if _, startErr := m.ensure(ctx, id); startErr != nil {
			slog.Error("start after backup", "instance", id, "error", startErr)
		}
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
	err := m.helper(ctx, id, false, restoreScript, file)
	var exit exitError
	if errors.As(err, &exit) && exit.code == unreadable {
		slog.Warn("unreadable backup", "instance", id, "error", err)
		return invalid("the backup is missing or damaged; nothing was changed")
	}
	if errors.As(err, &exit) && exit.code == noSpace {
		slog.Warn("restore failed", "instance", id, "error", err)
		return invalid("the backup could not be unpacked, probably for lack of disk space; nothing was changed")
	}
	return err
}

type exitError struct {
	code   int64
	output string
}

func (e exitError) Error() string { return fmt.Sprintf("exit %d: %s", e.code, e.output) }

// helper runs a script as root, without network, over the instance volume (/data) and the backups (/backup).
func (m *manager) helper(ctx context.Context, id string, saving bool, script, file string) error {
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
			Cmd:             []string{file},
			Labels:          map[string]string{labelInstance: id, labelHelper: "1"},
			NetworkDisabled: true,
		},
		HostConfig: &container.HostConfig{
			NetworkMode: "none",
			CapDrop:     []string{"ALL"},
			// what root needs to read, replace and give back other users' files
			CapAdd:      []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID"},
			SecurityOpt: []string{"no-new-privileges"},
			Mounts: []mount.Mount{
				{Type: mount.TypeVolume, Source: managerapi.VolumeName(id), Target: "/data", ReadOnly: saving},
				{Type: mount.TypeVolume, Source: m.backupVolume, Target: "/backup", ReadOnly: !saving},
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

// removeHelpers ends helpers a previous manager left behind, before anything else touches their volumes.
func (m *manager) removeHelpers(ctx context.Context) error {
	list, err := m.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", labelHelper)})
	if err != nil {
		return err
	}
	for _, c := range list.Items {
		if _, err := m.docker.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
			return err
		}
	}
	return nil
}

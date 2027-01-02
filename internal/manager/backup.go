package manager

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

const (
	backupTime = "20060102T150405.000Z"
	// exit codes of the scripts
	unreadable = 3
	tooDeep    = 4

	// tar saves a path of any length, but can't unpack one that Linux does not take at once: 4095 bytes with the "./".
	// So that is looked for first. Many more folders in each other make tar crash.
	backupScript = `set -e
find /data -printf '%P\0' | tr '\n\0' '?\n' | awk 'length > 4093 { print substr($0, 1, 200) >"/dev/stderr"; exit 1 }' || exit 4
umask 077
trap 'rm -f "/backup/$1.tmp"' EXIT
tar -C /data --sparse --anchored --exclude=./.agentruntime-spare -czf "/backup/$1.tmp" .
sync "/backup/$1.tmp"
mv "/backup/$1.tmp" "/backup/$1"
sync`

	restoreScript = `tar -tzf "/backup/$1" >/dev/null || exit 3
tar -C /data -xzpf "/backup/$1" && sync`

	// What backups before this time had written when they were cut off, and the restore states of versions until 2026-12.
	unfinishedScript = `cd /backup && rm -f .restore-*
for f in *.tar.gz.tmp; do
	t=${f%.tar.gz.tmp}
	[ "${t##*-}" \< "$1" ] && rm -f "$f"
done
true`
)

var backupStamp = regexp.MustCompile(`^\d{8}T\d{6}\.\d{3}Z\.tar\.gz$`)

// validBackupFile reports whether file is a plain name of a backup of this instance.
func validBackupFile(id, file string) bool {
	stamp, ok := strings.CutPrefix(file, id+"-")
	return ok && backupStamp.MatchString(stamp)
}

func (m *manager) backup(ctx context.Context, id string) (managerapi.BackupFile, error) {
	var none managerapi.BackupFile
	home, err := m.home(ctx, id)
	if err != nil {
		return none, err
	}
	if home == "" {
		return none, invalid("the instance has no data yet")
	}
	c, err := m.instance(ctx, id)
	if err != nil {
		return none, err
	}
	if err := m.diskFull(managerapi.BackupLevel); err != nil {
		return none, err
	}
	if running(c) {
		defer m.reserve(id)()
	}
	if err := m.stop(ctx, id); err != nil {
		return none, err
	}
	file := id + "-" + time.Now().UTC().Format(backupTime) + ".tar.gz"
	_, err = m.helper(ctx, home, true, backupScript, file)
	if err != nil { // the script cleans up itself, but not when it was killed, by the timeout for one
		if _, err := m.helper(ctx, "", false, `rm -f "/backup/$1.tmp"`, file); err != nil {
			slog.Error("delete an unfinished backup", "instance", id, "file", file, "error", err)
		}
	}
	if running(c) {
		// A finished backup counts even if the instance does not come back; the next open starts it.
		if _, startErr := m.ensure(ctx, id); startErr != nil {
			slog.Error("start after backup", "instance", id, "error", startErr)
		}
	}
	var exit exitError
	if errors.As(err, &exit) {
		slog.Warn("backup failed", "instance", id, "error", err)
		switch {
		case exit.code == tooDeep:
			return none, invalid("no backup was made, as it could not be restored: the instance has folders so deep in each other that a path is longer than 4,093 bytes. " +
				"Delete or move them in the instance. The path begins with " + strings.TrimSpace(exit.output))
		case exit.diskFull():
			return none, invalid("the backup does not fit on the disk; earlier backups are unchanged")
		}
	}
	if err != nil {
		return none, fmt.Errorf("backup: %w", err)
	}
	return managerapi.BackupFile{File: file}, nil
}

// restore fills a new volume and, once that is complete, makes it the instance's home in place of the old one. Until
// then the old data stays as it was.
func (m *manager) restore(ctx context.Context, id, file string) error {
	if !validBackupFile(id, file) {
		return invalid("not a backup file of this instance")
	}
	if err := m.diskFull(managerapi.StartLevel); err != nil {
		return err
	}
	if err := m.stop(ctx, id); err != nil {
		return err
	}
	home := newHome(id)
	if err := m.discards.change("", home); err != nil {
		return err
	}
	defer m.tidy(ctx, id) // of the old home, or of the new one if this failed
	if err := m.createVolume(ctx, id, home); err != nil {
		return err
	}
	_, err := m.helper(ctx, home, false, restoreScript, file)
	var exit exitError
	if errors.As(err, &exit) {
		slog.Warn("restore failed", "instance", id, "error", err)
		switch {
		case exit.code == unreadable:
			return invalid("the backup is missing or damaged; nothing was changed")
		case exit.diskFull():
			return invalid("the backup does not fit into the instance's disk limit (AGENTRUNTIME_INSTANCE_DISK_GB) or on the disk; nothing was changed")
		}
		return invalid("the backup could not be unpacked, the manager's log says why; nothing was changed")
	}
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	old, err := m.homes(ctx, id)
	if err != nil {
		return err
	}
	if err := m.removeContainer(ctx, id); err != nil { // it uses the old home
		return err
	}
	return m.discards.change(home, old...)
}

type exitError struct {
	code   int64
	output string
}

func (e exitError) Error() string {
	return fmt.Sprintf("exit %d: %s", e.code, e.output[:min(len(e.output), 2000)])
}

// diskFull knows how tar says it: the second is for a file of which a part still fitted.
func (e exitError) diskFull() bool {
	return strings.Contains(e.output, "No space left on device") || strings.Contains(e.output, ": Wrote only ")
}

// helperTimeout ends a helper that hangs, within opTimeout.
const helperTimeout = 5 * time.Hour

// helper runs a script as root over the backups (/backup) and, if named, an instance's home (/data). One with a home
// writes much, so it is stopped when the disk gets nearly full.
func (m *manager) helper(ctx context.Context, home string, readOnly bool, script string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(m.helperTime, helperTimeout))
	defer cancel()
	// Created if missing; an existing one is left as it is.
	if _, err := m.docker.VolumeCreate(ctx, client.VolumeCreateOptions{Name: m.backupVolume}); err != nil {
		return "", err
	}
	o := runOptions{
		name: "ar-h-", cmd: append([]string{"sh", "-c", script, "sh"}, args...),
		memory: 4 << 30, // tar remembers every file with a second name, and every folder
		// what root needs to read, replace and give back other users' files
		caps:   []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID"},
		mounts: []mount.Mount{{Type: mount.TypeVolume, Source: m.backupVolume, Target: "/backup"}},
	}
	if home == "" {
		return m.run(ctx, o)
	}
	o.mounts = append(o.mounts, mount.Mount{Type: mount.TypeVolume, Source: home, Target: "/data", ReadOnly: readOnly})
	level := managerapi.StartLevel
	if readOnly { // a backup
		level = managerapi.BackupLevel
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go func() {
		for ctx.Err() == nil {
			if err := m.diskFull(level); err != nil {
				stop(err)
			}
			time.Sleep(time.Second)
		}
	}()
	out, err := m.run(ctx, o)
	if errors.Is(err, errRunTime) {
		err = context.Cause(ctx)
	}
	return out, err
}

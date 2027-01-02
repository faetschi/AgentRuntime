// Package managerapi is the manager's HTTP API: its types, names and client. docs/contracts.md describes it.
package managerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Names shared by the services and docker-compose.yml.
const (
	EdgeContainer    = "agentruntime-edge"
	ManagerContainer = "agentruntime-manager"
	EgressContainer  = "agentruntime-egress"
	EgressAlias      = "egress"
	// EgressAdminAlias is egress's name on the network only it and edge share.
	EgressAdminAlias = "egress-admin"
	InstancePort     = 8799
)

// ContainerName is the instance's container, and its host name for edge and egress.
func ContainerName(id string) string { return "ar-i-" + id }

// VolumeName begins the name of the volume with the instance's data. Each restore makes a new one, and docs/contracts.md
// says which one it is. Until 2026-12 this was the whole name.
func VolumeName(id string) string { return "ar-v-" + id }

// TmpVolumeName begins the name of the instance's temporary files (/tmp). Each new container gets a volume of its own:
// Docker puts no limit on a volume with the name of one it had before.
func TmpVolumeName(id string) string { return "ar-t-" + id }

// NetworkName is the instance's own network.
func NetworkName(id string) string { return "ar-n-" + id }

// Instance states.
const (
	Running = "running"
	Stopped = "stopped" // also when it was never started
)

// Status is what the manager knows about one instance.
type Status struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// StartedAt changes with every start. Empty unless running.
	StartedAt string `json:"startedAt,omitempty"`
	// Workers is the number of running Pi Roam session workers, or -1 when not asked for or not readable.
	Workers int `json:"workers"`
	// Programs is the number of other processes, workers among them, or -1 like Workers. Shells that only wait for input
	// in a terminal do not count.
	Programs int `json:"programs"`
}

// Limits are the manager's settings that others may show.
type Limits struct {
	MaxRunning int `json:"maxRunning"`
	// DiskFree and DiskTotal are bytes of the disk all data is on, both 0 when not known.
	DiskFree  int64 `json:"diskFree"`
	DiskTotal int64 `json:"diskTotal"`
	// FilesFree and FilesTotal are how many files that disk can hold, both 0 when not known or not limited (btrfs).
	// XFS makes room for files as needed, so there the total shrinks with the free space.
	FilesFree  int64 `json:"filesFree"`
	FilesTotal int64 `json:"filesTotal"`
}

// BytesPerFile turns a limit in bytes into one for the number of files, which Docker can't set, and a level of free
// bytes into one of free files. Real files take more on average: 10 KB in node_modules, 14 to 17 KB for Go, Python and
// all of the instance image. So normal work reaches its limit in bytes first.
const BytesPerFile = 8 << 10

// Level is how much of the disk must be free: one part in so many, but never more than most bytes.
type Level struct{ parts, most int64 }

// Backups end well before starts are refused, so that the nightly ones can't keep instances from starting.
// deploy/backup.sh has BackupLevel too, for its copies.
var (
	BackupLevel = Level{10, 10 << 30} // for backups; the admin overview warns here too
	StartLevel  = Level{20, 5 << 30}  // for starts and restores
)

// Least is the level in bytes on this disk.
func (l Limits) Least(level Level) int64 { return min(l.DiskTotal/level.parts, level.most) }

// Low reports whether less than the level is free, in bytes or files.
func (l Limits) Low(level Level) bool {
	return l.DiskTotal > 0 && l.DiskFree < l.Least(level) ||
		l.FilesTotal > 0 && l.FilesFree < min(l.FilesTotal/level.parts, level.most/BytesPerFile)
}

// Usage is how much of the disk an instance takes.
type Usage struct {
	Home VolumeUsage `json:"home"`
	Tmp  VolumeUsage `json:"tmp"`
	// Busy means a call for the instance is going on, a backup or restore among them, so the sizes may be halfway.
	Busy bool `json:"busy"`
	// Skipped means its turn did not come, which says nothing about the instance. The sizes are then empty.
	Skipped bool `json:"skipped,omitempty"`
}

// VolumeUsage is one of an instance's volumes.
type VolumeUsage struct {
	// Used is in bytes, and Files counts files and folders. Both are -1 when the count did not come to its end, and 0 when there is no such
	// volume. Counting ends with the first file over the limit, so then there may be more of both.
	Used  int64 `json:"used"`
	Files int64 `json:"files"`
	// Limit is in bytes, 0 when there is none.
	Limit int64 `json:"limit"`
	// Enforced means the filesystem itself stops writes at Limit.
	Enforced bool `json:"enforced"`
}

// FileLimit is how many files the volume may hold.
func (v VolumeUsage) FileLimit() int64 { return v.Limit / BytesPerFile }

// Share is how much of its limit the volume takes, in bytes or in files, whichever is more: 1 is all of it.
func (v VolumeUsage) Share() float64 {
	if v.Limit == 0 {
		return 0
	}
	return float64(max(v.Used, v.Files*BytesPerFile)) / float64(v.Limit)
}

// Over returns the volume that takes the larger share of its limit, and whether it is over it. An enforced one can be
// too: the filesystem does not limit the number of files, and counts only what it still takes for the instance's.
func (u Usage) Over() (VolumeUsage, bool) {
	v := u.Home
	if u.Tmp.Share() > v.Share() {
		v = u.Tmp
	}
	return v, v.Share() > 1
}

// Unmeasured reports whether the instance may be over a limit without anyone knowing.
func (u Usage) Unmeasured() bool {
	return u.Home.Used < 0 && u.Home.Limit > 0 || u.Tmp.Used < 0 && u.Tmp.Limit > 0
}

// Health is how a running instance does. The zero value means not measured yet. Of a stopped one it has only Ended and
// OutOfMemory, and there is none if it stopped for another reason.
type Health struct {
	CheckedAt   string `json:"checkedAt,omitempty"`  // RFC 3339, when it was last asked
	AnsweredAt  string `json:"answeredAt,omitempty"` // when Pi Roam last answered
	AnswerMS    int64  `json:"answerMs"`             // how long that answer took
	Memory      int64  `json:"memory"`               // bytes in use, without the page cache Linux can free
	MemoryLimit int64  `json:"memoryLimit"`
	StartedAt   string `json:"startedAt,omitempty"`
	OutOfMemory string `json:"outOfMemory,omitempty"` // when memory last ran out and something was killed, if known
	Ended       bool   `json:"ended,omitempty"`       // that ended the last run; says nothing once it runs again
}

// Answer is what edge found when it asked an instance's Pi Roam. The manager is not on the instances' networks.
type Answer struct {
	OK bool  `json:"ok"`
	MS int64 `json:"ms"` // how long the answer took, or the failure
}

// Error codes.
const (
	CodeCapacity = "capacity" // too many running instances
	CodeInvalid  = "invalid"
	CodeInternal = "internal"
	CodeDisk     = "disk"    // too little free disk space to start or back up
	CodeNetwork  = "network" // no free network in the pool; stopping instances frees none
	CodeRestore  = "restore" // a restore or removal was cut off, and it is not known where the data is whole
)

// Error is a refusal from the manager.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Client calls the manager.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// Ensure starts the instance if needed and returns once Pi Roam answers.
func (c *Client) Ensure(ctx context.Context, id string) (Status, error) {
	return call[Status](ctx, c, http.MethodPost, "/v1/instances/"+id+"/ensure", nil)
}

// Ready is Ensure for an instance that runs. It starts none: one that was stopped before its turn came stays stopped.
func (c *Client) Ready(ctx context.Context, id string) (Status, error) {
	return call[Status](ctx, c, http.MethodPost, "/v1/instances/"+id+"/ensure?running=1", nil)
}

// Stop stops the instance cleanly. Its data stays.
func (c *Client) Stop(ctx context.Context, id string) (Status, error) {
	return call[Status](ctx, c, http.MethodPost, "/v1/instances/"+id+"/stop", nil)
}

// Status reads the instance's state. It is quick and never waits for another call.
func (c *Client) Status(ctx context.Context, id string) (Status, error) {
	return call[Status](ctx, c, http.MethodGet, "/v1/instances/"+id, nil)
}

// StatusWithWorkers also counts the session workers, which runs a command in the instance.
func (c *Client) StatusWithWorkers(ctx context.Context, id string) (Status, error) {
	return call[Status](ctx, c, http.MethodGet, "/v1/instances/"+id+"?workers=1", nil)
}

// List returns every instance that has a container, by ID, with one look at Docker; one that is missing is stopped.
// StartedAt is always empty here and workers are not counted: use Status for those.
func (c *Client) List(ctx context.Context) (map[string]Status, error) {
	return call[map[string]Status](ctx, c, http.MethodGet, "/v1/instances", nil)
}

// Limits returns how many instances may run.
func (c *Client) Limits(ctx context.Context) (Limits, error) {
	return call[Limits](ctx, c, http.MethodGet, "/v1/limits", nil)
}

// Usage measures the volumes of these instances, those that have any. It reads every file, so it takes a while, and
// takes no instance's turn.
func (c *Client) Usage(ctx context.Context, ids ...string) (map[string]Usage, error) {
	return call[map[string]Usage](ctx, c, http.MethodGet, "/v1/usage?"+url.Values{"id": ids}.Encode(), nil)
}

// UsageStill is Usage for one instance whose programs are held meanwhile, so nothing can move away from the count. Like
// other calls it takes the instance's turn.
func (c *Client) UsageStill(ctx context.Context, id string) (Usage, error) {
	return call[Usage](ctx, c, http.MethodPost, "/v1/instances/"+id+"/usage", nil)
}

// Health returns how the running instances do, by ID, as measured last. It answers at once.
func (c *Client) Health(ctx context.Context) (map[string]Health, error) {
	return call[map[string]Health](ctx, c, http.MethodGet, "/v1/health", nil)
}

// Answered tells the manager how a running instance answered just now, and has its memory measured. It takes no
// instance's turn.
func (c *Client) Answered(ctx context.Context, id string, a Answer) error {
	_, err := call[struct{}](ctx, c, http.MethodPost, "/v1/instances/"+id+"/answer", a)
	return err
}

// Remove deletes the instance's container, network and temporary files. Its data stays.
func (c *Client) Remove(ctx context.Context, id string) error {
	_, err := call[struct{}](ctx, c, http.MethodDelete, "/v1/instances/"+id, nil)
	return err
}

// RemoveVolume removes one of the instance's volumes for good, in the background, unless a container uses it.
func (c *Client) RemoveVolume(ctx context.Context, id, name string) error {
	_, err := call[struct{}](ctx, c, http.MethodDelete, "/v1/instances/"+id+"/volumes/"+url.PathEscape(name), nil)
	return err
}

// BackupFile names one backup.
type BackupFile struct {
	File string `json:"file"`
}

// Backup stops the instance, saves its whole volume, and starts it again if it was running.
func (c *Client) Backup(ctx context.Context, id string) (BackupFile, error) {
	return call[BackupFile](ctx, c, http.MethodPost, "/v1/instances/"+id+"/backup", nil)
}

// Restore stops the instance and replaces its volume with a backup. It stays stopped.
func (c *Client) Restore(ctx context.Context, id, file string) error {
	_, err := call[struct{}](ctx, c, http.MethodPost, "/v1/instances/"+id+"/restore", BackupFile{File: file})
	return err
}

func call[T any](ctx context.Context, c *Client, method, path string, in any) (T, error) {
	var out T
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return out, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, &body)
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 6 * time.Hour} // backups of large volumes
	}
	res, err := client.Do(req)
	if err != nil {
		return out, fmt.Errorf("manager: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		e := &Error{Status: res.StatusCode, Code: CodeInternal, Message: res.Status}
		_ = json.NewDecoder(res.Body).Decode(e)
		return out, e
	}
	err = json.NewDecoder(res.Body).Decode(&out)
	return out, err
}

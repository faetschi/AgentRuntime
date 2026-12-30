package manager

import (
	"syscall"

	"github.com/faetschi/agentruntime/internal/managerapi"
)

// diskSpace of the filesystem dir is on, as an unprivileged writer sees it.
func diskSpace(dir string) (managerapi.Limits, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return managerapi.Limits{}, err
	}
	return managerapi.Limits{
		DiskFree: int64(s.Bavail) * int64(s.Bsize), DiskTotal: int64(s.Blocks) * int64(s.Bsize),
		FilesFree: int64(s.Ffree), FilesTotal: int64(s.Files),
	}, nil
}

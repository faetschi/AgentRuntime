//go:build unix

package aikeys

import (
	"os"
	"syscall"
)

// lockDir locks the folder itself, so there is no lock file whose owner could shut someone out.
func lockDir(dir string) (unlock func(), err error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX); err != nil {
		d.Close()
		return nil, err
	}
	return func() { d.Close() }, nil
}

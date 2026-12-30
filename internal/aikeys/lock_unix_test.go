//go:build unix

package aikeys

import (
	"testing"
	"time"
)

// Another process holds the lock the same way, so two opens of the folder stand in for two processes.
func TestLockBetweenProcesses(t *testing.T) {
	dir := t.TempDir()
	unlock, err := lockDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Store{Dir: dir}.Assign("it", None) }()
	select {
	case <-done:
		t.Fatal("changed while locked")
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

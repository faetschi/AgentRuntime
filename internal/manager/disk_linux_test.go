package manager

import "testing"

func TestDiskSpace(t *testing.T) {
	l, err := diskSpace(t.TempDir())
	if err != nil || l.DiskFree <= 0 || l.DiskFree > l.DiskTotal || l.FilesFree > l.FilesTotal {
		t.Fatal(l, err)
	}
	t.Logf("%+v", l)
}

package manager

import "testing"

func TestDiskSpace(t *testing.T) {
	free, total, err := diskSpace(t.TempDir())
	if err != nil || free <= 0 || free > total {
		t.Fatal(free, total, err)
	}
	t.Logf("%d of %d bytes free", free, total)
}

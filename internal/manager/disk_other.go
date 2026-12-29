//go:build !linux

package manager

// The manager only runs on Linux; elsewhere, as in tests, the space is unknown.
func diskSpace(string) (free, total int64, err error) { return 0, 0, nil }

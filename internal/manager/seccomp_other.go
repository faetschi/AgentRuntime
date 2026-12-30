//go:build !linux

package manager

// The manager only runs on Linux, and so does the package with Docker's profile; elsewhere, as in tests, Docker uses it.
func seccompOptions() []string { return nil }

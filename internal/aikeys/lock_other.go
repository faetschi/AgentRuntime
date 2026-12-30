//go:build !unix

package aikeys

// The key file is only changed in the egress container; elsewhere the in-process lock is enough.
func lockDir(string) (unlock func(), err error) { return func() {}, nil }

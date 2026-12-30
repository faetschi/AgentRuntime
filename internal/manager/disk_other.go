//go:build !linux

package manager

import "github.com/faetschi/agentruntime/internal/managerapi"

// The manager only runs on Linux; elsewhere, as in tests, the space is unknown.
func diskSpace(string) (managerapi.Limits, error) { return managerapi.Limits{}, nil }

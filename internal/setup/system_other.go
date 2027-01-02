//go:build !windows

package setup

import (
	"errors"

	kitsetup "github.com/11ximi/lite-kit/setup"
)

// NewSystem returns nil on non-Windows hosts so lite-kit/setup uses its default POSIX backend.
func NewSystem(cfg kitsetup.Config) kitsetup.System {
	return nil
}

// IsElevated always returns true on non-Windows hosts.
func IsElevated() bool {
	return true
}

// EnsureElevatedForSetup is a no-op on non-Windows hosts.
func EnsureElevatedForSetup(argv0 string, args []string) (bool, int, error) {
	return false, 0, nil
}

// RunTSFSyncCLI handles the internal Windows TSF sync mode. It is unsupported
// on non-Windows hosts.
func RunTSFSyncCLI(argv0 string, args []string) (bool, int, error) {
	_, ok, err := ParseTSFSyncArgs(args)
	if !ok {
		return false, 0, nil
	}
	if err != nil {
		return true, 2, err
	}
	return true, 1, errors.New("TSF sync is only supported on Windows")
}

// SyncTSFIfNeeded is a no-op on non-Windows hosts.
func SyncTSFIfNeeded(exePath, installDir string) error {
	return nil
}

// RefreshUninstaller is a no-op on non-Windows hosts.
func RefreshUninstaller(exePath string) error {
	return nil
}

package setup

import (
	"errors"
	"strings"
)

// TSFSyncArgs holds the parsed arguments of the internal --sync-tsf mode used
// after a signed auto-update replaces the installed TSF DLLs.
type TSFSyncArgs struct {
	Dir string
}

// IsTSFSyncInvocation reports whether args request the internal TSF sync mode.
func IsTSFSyncInvocation(args []string) bool {
	for _, a := range args {
		if a == "--sync-tsf" {
			return true
		}
	}
	return false
}

// ParseTSFSyncArgs parses --sync-tsf --dir <install-dir>.
func ParseTSFSyncArgs(args []string) (TSFSyncArgs, bool, error) {
	if !IsTSFSyncInvocation(args) {
		return TSFSyncArgs{}, false, nil
	}
	var out TSFSyncArgs
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--sync-tsf":
		case a == "--dir":
			if i+1 >= len(args) {
				return out, true, errors.New("--dir requires a path")
			}
			i++
			out.Dir = args[i]
		case strings.HasPrefix(a, "--dir="):
			out.Dir = strings.TrimPrefix(a, "--dir=")
		default:
			return out, true, errors.New("unexpected argument: " + a)
		}
	}
	if strings.TrimSpace(out.Dir) == "" {
		return out, true, errors.New("--dir is required")
	}
	return out, true, nil
}

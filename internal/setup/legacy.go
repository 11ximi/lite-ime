package setup

import (
	"os"
	"path/filepath"
	"strings"
)

// ownedInstallNames are files created by Lite IME installations across
// versions. Cleanup/migration only removes these known files, leaving any
// unrelated or user-provided files in an old install directory untouched.
var ownedInstallNames = map[string]struct{}{
	"liteime.exe":             {},
	"uninstall.exe":           {},
	".mygo-files":             {},
	"lite-ime.lm":             {},
	"lite-ime-v2.lm":          {},
	"lite-ime-v3.lm":          {},
	"lite-ime-v4.lm":          {},
	"lite-ime-v5.lm":          {},
	"lite-ime-v6.lm":          {},
	"lite-ime-v8.lm":          {},
	"lite-ime-v9.lm":          {},
	"lite-ime-v10.lm":         {},
	"liteimetsf64.dll":        {},
	"liteimetsf32.dll":        {},
	"liteime.ico":             {},
	"license":                 {},
	"notice.md":               {},
	"third_party_notices.txt": {},
	"readme.md":               {},
	"register-tsf.ps1":        {},
	"unregister-tsf.ps1":      {},
}

func isOwnedInstallFile(name string) bool {
	lower := strings.ToLower(name)
	if _, ok := ownedInstallNames[lower]; ok {
		return true
	}
	return strings.HasPrefix(lower, "app-icon-") && strings.HasSuffix(lower, ".ico")
}

func cleanupOwnedInstallDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if isOwnedInstallFile(entry.Name()) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
	_ = os.Remove(dir)
}

func uninstallerNeedsRefresh(srcPath, dstPath string) (bool, error) {
	src, err := os.Stat(srcPath)
	if err != nil {
		return false, err
	}
	dst, err := os.Stat(dstPath)
	if err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, err
	}
	if !dst.Mode().IsRegular() || src.Size() != dst.Size() {
		return true, nil
	}
	return dst.ModTime().Before(src.ModTime()), nil
}

package setup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupOwnedInstallDirPreservesUnknownFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"LiteIME.exe", "lite-ime-v10.lm", "app-icon-abc.ico", "README.md", "custom.lm", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cleanupOwnedInstallDir(dir)
	for _, name := range []string{"LiteIME.exe", "lite-ime-v10.lm", "app-icon-abc.ico", "README.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("expected owned file %s removed, err=%v", name, err)
		}
	}
	for _, name := range []string{"custom.lm", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("expected unknown file %s preserved: %v", name, err)
		}
	}

	ownedOnly := t.TempDir()
	if err := os.WriteFile(filepath.Join(ownedOnly, "LiteIME.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cleanupOwnedInstallDir(ownedOnly)
	if _, err := os.Stat(ownedOnly); !os.IsNotExist(err) {
		t.Fatalf("empty owned-only directory should be removed, err=%v", err)
	}
}

func TestUninstallerNeedsRefresh(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "LiteIME.exe")
	dst := filepath.Join(dir, "Uninstall.exe")
	if err := os.WriteFile(src, []byte("new-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	need, err := uninstallerNeedsRefresh(src, dst)
	if err != nil || !need {
		t.Fatalf("missing uninstaller should need refresh: need=%v err=%v", need, err)
	}
	if err := os.WriteFile(dst, []byte("new-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	newer := time.Now().Add(time.Second)
	if err := os.Chtimes(dst, newer, newer); err != nil {
		t.Fatal(err)
	}
	need, err = uninstallerNeedsRefresh(src, dst)
	if err != nil || need {
		t.Fatalf("newer same-size uninstaller should be current: need=%v err=%v", need, err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	need, err = uninstallerNeedsRefresh(src, dst)
	if err != nil || !need {
		t.Fatalf("different size uninstaller should need refresh: need=%v err=%v", need, err)
	}
}

package setup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	kitsetup "github.com/11ximi/lite-kit/setup"
)

type fakeSys struct {
	defaultDir  string
	existingDir string
	userDirs    []string
	regInfo     *kitsetup.RegistryInfo
	regRemoved  bool
	autoEnabled bool
	autoSilent  bool
	shortcuts   map[kitsetup.ShortcutKind]string
	createdLnks []string
}

func (f *fakeSys) DefaultInstallDir() string                                    { return f.defaultDir }
func (f *fakeSys) ExistingInstallDir() string                                   { return f.existingDir }
func (f *fakeSys) RunningProcesses([]string) ([]kitsetup.RunningProcess, error) { return nil, nil }
func (f *fakeSys) InstallRegistry(info kitsetup.RegistryInfo) error {
	cp := info
	f.regInfo = &cp
	f.existingDir = info.Dir
	return nil
}
func (f *fakeSys) RemoveRegistry() error {
	f.regRemoved = true
	f.existingDir = ""
	return nil
}
func (f *fakeSys) ShortcutPath(kind kitsetup.ShortcutKind) (string, error) {
	return f.shortcuts[kind], nil
}
func (f *fakeSys) LegacyShortcutPaths() []string { return nil }
func (f *fakeSys) CreateShortcut(lnk, target, workDir, iconPath, description string) error {
	f.createdLnks = append(f.createdLnks, lnk)
	return os.WriteFile(lnk, []byte(target), 0o644)
}
func (f *fakeSys) Launch(exe, dir string, args ...string) error   { return nil }
func (f *fakeSys) CopySelfToTemp(tag string) (string, error)      { return "", nil }
func (f *fakeSys) StartWorker(exe string, args []string) error    { return nil }
func (f *fakeSys) WaitProcessExit(pid int, timeout time.Duration) {}
func (f *fakeSys) ScheduleDelete(path string) error               { return nil }
func (f *fakeSys) UserDataDirs() []string                         { return f.userDirs }
func (f *fakeSys) ReadAutoStart() (bool, bool)                    { return f.autoEnabled, f.autoSilent }
func (f *fakeSys) SetAutoStart(exe string, enabled, silent bool) error {
	f.autoEnabled = enabled
	f.autoSilent = silent
	return nil
}

type fakeTSF struct {
	deployedDir string
	unregCalls  int
}

func (t *fakeTSF) DeployAndRegister(dir string) error {
	t.deployedDir = dir
	return nil
}

func (t *fakeTSF) UnregisterAndRemove() error {
	t.unregCalls++
	return nil
}

func TestInstallUpgradeAndUninstallWithTSFHooks(t *testing.T) {
	root := t.TempDir()
	payload := filepath.Join(root, "payload")
	installDir := filepath.Join(root, "ProgramFiles", "LiteIME")
	userData := filepath.Join(root, "AppData", "Lite IME")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(userData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userData, "userdict.json"), []byte(`{"entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate an existing v4 installation with legacy files that must be cleaned on upgrade.
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "lite-ime-v4.lm"), []byte("old-v4"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "lite-ime-v5.lm"), []byte("old-v5"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "lite-ime-v6.lm"), []byte("old-v6"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "lite-ime-v8.lm"), []byte("old-v8"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "lite-ime-v9.lm"), []byte("old-v9"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Populate payload directory.
	for _, name := range []string{AppExeName, ModelFileName, TSFDLL64Name, TSFDLL32Name, IconFileName, "LICENSE", "NOTICE.md", "THIRD_PARTY_NOTICES.txt", "README.md"} {
		if err := os.WriteFile(filepath.Join(payload, name), []byte("payload-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	baseSys := &fakeSys{
		defaultDir: installDir,
		userDirs:   []string{userData},
		shortcuts: map[kitsetup.ShortcutKind]string{
			kitsetup.ShortcutDesktop:   filepath.Join(root, "Desktop", "Lite IME.lnk"),
			kitsetup.ShortcutStartMenu: filepath.Join(root, "StartMenu", "Lite IME.lnk"),
		},
	}
	tsf := &fakeTSF{}
	sys := &HookedSystem{System: baseSys, TSF: tsf}
	eng := kitsetup.New(KitConfig("0.1.0"), sys)

	err := eng.Install(context.Background(), kitsetup.Options{
		Mode:            kitsetup.ModeInstall,
		Source:          payload,
		Dir:             installDir,
		Desktop:         true,
		StartMenu:       true,
		AutoStartSet:    true,
		AutoStart:       true,
		AutoStartSilent: true,
	}, nil)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	if tsf.deployedDir != installDir {
		t.Fatalf("expected TSF deployed from %q, got %q", installDir, tsf.deployedDir)
	}
	if baseSys.regInfo == nil || baseSys.regInfo.Dir != installDir {
		t.Fatalf("registry install info missing or wrong: %+v", baseSys.regInfo)
	}
	if !baseSys.autoEnabled || !baseSys.autoSilent {
		t.Fatalf("expected silent autostart enabled, got enabled=%v silent=%v", baseSys.autoEnabled, baseSys.autoSilent)
	}
	for _, legacy := range []string{"lite-ime-v4.lm", "lite-ime-v5.lm", "lite-ime-v6.lm", "lite-ime-v8.lm", "lite-ime-v9.lm"} {
		if _, err := os.Stat(filepath.Join(installDir, legacy)); !os.IsNotExist(err) {
			t.Fatalf("expected legacy %s to be removed on upgrade", legacy)
		}
	}
	for _, want := range []string{AppExeName, ModelFileName, TSFDLL64Name, TSFDLL32Name, kitsetup.DefaultUninstallExeName} {
		if _, err := os.Stat(filepath.Join(installDir, want)); err != nil {
			t.Fatalf("expected installed file %s: %v", want, err)
		}
	}

	// Uninstall keeping user data first -> userdict.json must remain!
	if err := eng.Uninstall(context.Background(), kitsetup.Options{
		Mode:           kitsetup.ModeUninstall,
		Dir:            installDir,
		RemoveUserData: false,
	}, nil); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if tsf.unregCalls != 1 {
		t.Fatalf("expected 1 TSF unregister call, got %d", tsf.unregCalls)
	}
	if !baseSys.regRemoved {
		t.Fatalf("expected registry removal on uninstall")
	}
	if _, err := os.Stat(filepath.Join(userData, "userdict.json")); err != nil {
		t.Fatalf("userdict.json should be preserved when RemoveUserData=false: %v", err)
	}
}

func TestParseTSFSyncArgs(t *testing.T) {
	if _, ok, err := ParseTSFSyncArgs([]string{"--minimized"}); ok || err != nil {
		t.Fatalf("normal launch should not be a sync invocation: ok=%v err=%v", ok, err)
	}
	got, ok, err := ParseTSFSyncArgs([]string{"--sync-tsf", "--dir", `C:\Users\me\AppData\Local\Programs\LiteIME`})
	if !ok || err != nil || got.Dir == "" {
		t.Fatalf("valid sync args: got=%+v ok=%v err=%v", got, ok, err)
	}
	if _, ok, err := ParseTSFSyncArgs([]string{"--sync-tsf"}); !ok || err == nil {
		t.Fatalf("missing --dir should fail: ok=%v err=%v", ok, err)
	}
}

func TestIsSetupInvocation(t *testing.T) {
	if !IsSetupInvocation(`C:\Program Files\LiteIME\Uninstall.exe`, nil) {
		t.Fatalf("expected Uninstall.exe argv0 to be detected")
	}
	if !IsSetupInvocation("LiteIME.exe", []string{"--setup", "--source", `C:\tmp`}) {
		t.Fatalf("expected --setup to be detected")
	}
	if IsSetupInvocation("LiteIME.exe", []string{"--minimized"}) {
		t.Fatalf("--minimized is normal app launch, not setup")
	}
}

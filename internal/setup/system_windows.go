//go:build windows

package setup

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	kitplatform "github.com/11ximi/lite-kit/platform"
	kitsetup "github.com/11ximi/lite-kit/setup"
)

// NewSystem creates Lite IME's Windows per-user app install + System32/SysWOW64
// TSF setup backend. The app files live in the user's LocalAppData so signed
// MyGo updates can replace them without elevation; only TSF registration and
// the System32/SysWOW64 DLL copies require an elevated helper.
func NewSystem(cfg kitsetup.Config) kitsetup.System {
	return &HookedSystem{
		System: &winTSFSystem{cfg: cfg},
		TSF:    windowsTSFOps{},
	}
}

// IsElevated reports whether the current process holds an elevated Administrator token.
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// EnsureElevatedForSetup relaunches the current executable with UAC elevation
// ("runas") when invoked in setup/uninstall mode without Administrator privileges.
// It waits for the elevated child and returns its exit code, so a thin NSIS
// self-extractor never removes the payload before the elevated installer ends.
func EnsureElevatedForSetup(argv0 string, args []string) (bool, int, error) {
	if !IsSetupInvocation(argv0, args) || IsElevated() {
		return false, 0, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return false, 0, err
	}
	code, err := shellExecuteRunAsAndWait(exe, args, filepath.Dir(exe), windows.SW_SHOWNORMAL)
	if err != nil {
		return false, 0, err
	}
	return true, code, nil
}

// RunTSFSyncCLI handles the internal elevated TSF deployment mode.
func RunTSFSyncCLI(argv0 string, args []string) (bool, int, error) {
	parsed, ok, err := ParseTSFSyncArgs(args)
	if !ok {
		return false, 0, nil
	}
	if err != nil {
		return true, 2, err
	}
	if !IsElevated() {
		exe, err := os.Executable()
		if err != nil {
			return true, 1, err
		}
		code, err := shellExecuteRunAsAndWait(exe, args, filepath.Dir(exe), windows.SW_HIDE)
		if err != nil {
			return true, 1, err
		}
		return true, code, nil
	}
	if err := (windowsTSFOps{}).DeployAndRegister(parsed.Dir); err != nil {
		return true, 1, err
	}
	return true, 0, nil
}

// SyncTSFIfNeeded compares the installed TSF DLLs with the copies in
// System32/SysWOW64 and launches the elevated sync helper only when they differ.
func SyncTSFIfNeeded(exePath, installDir string) error {
	if strings.TrimSpace(exePath) == "" || strings.TrimSpace(installDir) == "" {
		return nil
	}
	if !IsElevated() && !strings.EqualFold(filepath.Clean(filepath.Dir(exePath)), filepath.Clean(installDir)) {
		return nil
	}
	sys := &winTSFSystem{cfg: KitConfig("")}
	if installed := sys.ExistingInstallDir(); installed == "" || !strings.EqualFold(filepath.Clean(installed), filepath.Clean(installDir)) {
		return nil
	}
	differ, err := tsfFilesDiffer(installDir)
	if err != nil {
		return err
	}
	if !differ {
		return nil
	}
	if IsElevated() {
		return (windowsTSFOps{}).DeployAndRegister(installDir)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	code, err := shellExecuteRunAsAndWait(exe, []string{"--sync-tsf", "--dir", installDir}, filepath.Dir(exe), windows.SW_HIDE)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("TSF sync helper exited with code %d", code)
	}
	return nil
}

// RefreshUninstaller replaces a stale Uninstall.exe with the current
// executable after signed auto-updates (the updater intentionally preserves
// Uninstall.exe as an unlisted file, so RepairInstallation alone leaves the
// previous version's uninstaller behind).
func RefreshUninstaller(exePath string) error {
	exePath = strings.TrimSpace(exePath)
	if exePath == "" {
		return nil
	}
	exePath = filepath.Clean(exePath)
	dir := filepath.Dir(exePath)
	sys := &winTSFSystem{cfg: KitConfig("")}
	installed := sys.ExistingInstallDir()
	if installed == "" || !strings.EqualFold(filepath.Clean(installed), dir) {
		return nil
	}
	target := filepath.Join(dir, kitsetup.DefaultUninstallExeName)
	need, err := uninstallerNeedsRefresh(exePath, target)
	if err != nil || !need {
		return err
	}
	in, err := os.Open(exePath)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dir, ".uninstaller-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	_ = tmp.Chmod(0o755)
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(tmpName)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return fmt.Errorf("replacing %s: %w", target, err)
	}
	return nil
}

func tsfFilesDiffer(installDir string) (bool, error) {
	winDir := windowsRootDir()
	src64, src32 := PayloadTSFPaths(installDir)
	dst64 := filepath.Join(winDir, "System32", "LiteImeTSF.dll")
	dst32 := filepath.Join(winDir, "SysWOW64", "LiteImeTSF.dll")
	src, err := os.ReadFile(src64)
	if err != nil {
		return false, fmt.Errorf("reading installed 64-bit TSF module: %w", err)
	}
	dst, err := os.ReadFile(dst64)
	if err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, fmt.Errorf("reading registered 64-bit TSF module: %w", err)
	}
	if !bytes.Equal(src, dst) {
		return true, nil
	}
	src32Data, err := os.ReadFile(src32)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	syswow := filepath.Join(winDir, "SysWOW64")
	if fi, err := os.Stat(syswow); err != nil || !fi.IsDir() {
		return false, nil
	}
	dst32Data, err := os.ReadFile(dst32)
	if err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, err
	}
	return !bytes.Equal(src32Data, dst32Data), nil
}

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
)

type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           windows.Handle
	lpVerb         uintptr
	lpFile         uintptr
	lpParameters   uintptr
	lpDirectory    uintptr
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        uintptr
	hkeyClass      windows.Handle
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

func shellExecuteRunAsAndWait(exe string, args []string, workDir string, showCmd int32) (int, error) {
	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return 0, err
	}
	exePtr, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return 0, err
	}
	paramStr := joinWinArgs(args)
	var paramPtr *uint16
	if paramStr != "" {
		paramPtr, err = windows.UTF16PtrFromString(paramStr)
		if err != nil {
			return 0, err
		}
	}
	dirPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return 0, err
	}
	sei := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess | seeMaskNoAsync,
		lpVerb:       uintptr(unsafe.Pointer(verbPtr)),
		lpFile:       uintptr(unsafe.Pointer(exePtr)),
		lpParameters: uintptr(unsafe.Pointer(paramPtr)),
		lpDirectory:  uintptr(unsafe.Pointer(dirPtr)),
		nShow:        showCmd,
	}
	sei.cbSize = uint32(unsafe.Sizeof(sei))
	ret, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if ret == 0 {
		if callErr == windows.ERROR_CANCELLED || errors.Is(callErr, windows.ERROR_CANCELLED) {
			return 0, ErrElevationRequired
		}
		if callErr != nil && callErr != syscall.Errno(0) {
			return 0, fmt.Errorf("%w: %v", ErrElevationRequired, callErr)
		}
		return 0, ErrElevationRequired
	}
	if sei.hProcess == 0 {
		return 0, errors.New("elevated process handle unavailable")
	}
	defer windows.CloseHandle(sei.hProcess)
	if _, err := windows.WaitForSingleObject(sei.hProcess, 0xFFFFFFFF); err != nil {
		return 0, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &code); err != nil {
		return 0, err
	}
	return int(code), nil
}

func joinWinArgs(args []string) string {
	quoted := make([]string, 0, len(args))
	for _, a := range args {
		quoted = append(quoted, syscall.EscapeArg(a))
	}
	return strings.Join(quoted, " ")
}

type winTSFSystem struct {
	cfg kitsetup.Config
}

func (s *winTSFSystem) DefaultInstallDir() string {
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
	if err != nil || strings.TrimSpace(base) == "" {
		base = os.Getenv("LOCALAPPDATA")
	}
	if strings.TrimSpace(base) == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "Programs", s.cfg.InstallDirName)
}

func (s *winTSFSystem) ExistingInstallDir() string {
	locations := s.registryInstallLocations()
	if len(locations) == 0 {
		return ""
	}
	return locations[0]
}

// registryInstallLocations returns all distinct install directories recorded
// in current and legacy HKCU/HKLM uninstall entries. Order prefers the current
// per-user entry, then legacy entries, then old machine-wide entries.
func (s *winTSFSystem) registryInstallLocations() []string {
	primary := s.cfg.UninstallKey()
	legacy := s.cfg.LegacyUninstallKeys()
	type keySpec struct {
		root registry.Key
		path string
	}
	specs := make([]keySpec, 0, 1+2*len(legacy)+1)
	specs = append(specs, keySpec{registry.CURRENT_USER, primary})
	for _, path := range legacy {
		specs = append(specs, keySpec{registry.CURRENT_USER, path})
	}
	for _, path := range legacy {
		specs = append(specs, keySpec{registry.LOCAL_MACHINE, path})
	}
	specs = append(specs, keySpec{registry.LOCAL_MACHINE, primary})
	out := make([]string, 0, len(specs))
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		k, err := registry.OpenKey(spec.root, spec.path, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err != nil {
			continue
		}
		dir, _, err := k.GetStringValue("InstallLocation")
		_ = k.Close()
		if err != nil || strings.TrimSpace(dir) == "" {
			continue
		}
		dir = filepath.Clean(strings.TrimSpace(dir))
		key := strings.ToLower(dir)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, dir)
	}
	return out
}

func (s *winTSFSystem) UserDataDirs() []string {
	return kitsetup.DefaultUserDataDirs(s.cfg.DisplayName)
}

func (s *winTSFSystem) ShortcutPath(kind kitsetup.ShortcutKind) (string, error) {
	folder := windows.FOLDERID_Desktop
	if kind == kitsetup.ShortcutStartMenu {
		folder = windows.FOLDERID_Programs
	}
	dir, err := windows.KnownFolderPath(folder, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, s.cfg.DisplayName+".lnk"), nil
}

func (s *winTSFSystem) LegacyShortcutPaths() []string {
	var paths []string
	for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Desktop, windows.FOLDERID_Programs} {
		dir, err := windows.KnownFolderPath(folder, windows.KF_FLAG_DEFAULT)
		if err != nil {
			continue
		}
		for _, name := range s.cfg.LegacyShortcutNames {
			if name != "" {
				paths = append(paths, filepath.Join(dir, name))
			}
		}
	}
	if s.cfg.StartMenuSubdir {
		if programs, err := windows.KnownFolderPath(windows.FOLDERID_Programs, windows.KF_FLAG_DEFAULT); err == nil {
			sub := filepath.Join(programs, s.cfg.DisplayName)
			paths = append(paths,
				filepath.Join(sub, s.cfg.DisplayName+".lnk"),
				filepath.Join(sub, "卸载 "+s.cfg.DisplayName+".lnk"),
				filepath.Join(sub, "Uninstall "+s.cfg.DisplayName+".lnk"),
			)
		}
	}
	return paths
}

// RunningProcesses automatically stops running background LiteIME.exe daemons in
// the target install directory so upgrades and uninstalls succeed smoothly. Any
// process that refuses to exit is returned so setupui can surface a clear error.
func (s *winTSFSystem) RunningProcesses(paths []string) ([]kitsetup.RunningProcess, error) {
	watched := append([]string{}, paths...)
	for _, dir := range s.registryInstallLocations() {
		watched = append(watched,
			filepath.Join(dir, s.cfg.AppExeName),
			filepath.Join(dir, s.cfg.UninstallExeName),
		)
	}
	found, err := scanMatchingProcesses(watched)
	if err != nil || len(found) == 0 {
		return found, err
	}
	for _, proc := range found {
		stopProcessByPID(proc.PID, 3*time.Second)
	}
	return scanMatchingProcesses(watched)
}

func scanMatchingProcesses(paths []string) ([]kitsetup.RunningProcess, error) {
	want := make(map[string]bool, len(paths))
	names := make(map[string]bool, len(paths))
	for _, p := range paths {
		clean := strings.ToLower(filepath.Clean(p))
		want[clean] = true
		names[strings.ToLower(filepath.Base(clean))] = true
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	self := windows.GetCurrentProcessId()
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var found []kitsetup.RunningProcess
	err = windows.Process32First(snap, &entry)
	for err == nil {
		pid := entry.ProcessID
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		if pid != self && names[name] {
			if full, ok := processImagePath(pid); ok && want[strings.ToLower(filepath.Clean(full))] {
				found = append(found, kitsetup.RunningProcess{PID: pid, Path: full})
			}
		}
		err = windows.Process32Next(snap, &entry)
	}
	if err != nil && !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return found, nil
	}
	return found, nil
}

func stopProcessByPID(pid uint32, timeout time.Duration) {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_ = windows.TerminateProcess(h, 0)
	_, _ = windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
}

func processImagePath(pid uint32) (string, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return "", false
	}
	return windows.UTF16ToString(buf[:size]), true
}

func (s *winTSFSystem) InstallRegistry(info kitsetup.RegistryInfo) error {
	if !IsElevated() {
		return ErrElevationRequired
	}
	oldDirs := s.registryInstallLocations()
	// The app itself is per-user (LocalAppData) so MyGo signed updates can swap
	// files without UAC; HKCU also lets MyGo refresh DisplayVersion after update.
	k, _, err := registry.CreateKey(registry.CURRENT_USER, s.cfg.UninstallKey(), registry.WRITE)
	if err != nil {
		return err
	}
	defer k.Close()
	icon := info.Icon
	if icon == "" {
		icon = info.Exe
	}
	uninstExe := filepath.Join(info.Dir, s.cfg.UninstallExeName)
	values := map[string]string{
		"DisplayName":          s.cfg.DisplayName,
		"DisplayVersion":       info.Version,
		"Publisher":            s.cfg.Publisher,
		"InstallLocation":      info.Dir,
		"DisplayIcon":          icon,
		"UninstallString":      `"` + uninstExe + `"`,
		"QuietUninstallString": `"` + uninstExe + `" --silent`,
	}
	for name, value := range values {
		if err := k.SetStringValue(name, value); err != nil {
			return err
		}
	}
	size := info.SizeKB
	if size > uint64(^uint32(0)) {
		size = uint64(^uint32(0))
	}
	_ = k.SetDWordValue("EstimatedSize", uint32(size))
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	// Remove the old machine-wide entry and legacy identifiers after migration.
	_ = registry.DeleteKey(registry.LOCAL_MACHINE, s.cfg.UninstallKey())
	for _, legacy := range append(s.cfg.LegacyUninstallKeys(), s.cfg.LegacyRegistryKeys...) {
		_ = registry.DeleteKey(registry.LOCAL_MACHINE, legacy)
		_ = registry.DeleteKey(registry.CURRENT_USER, legacy)
	}
	// Remove files of an older install at a different directory so only one
	// version remains and old launch/Uninstall.exe paths cannot conflict.
	for _, dir := range oldDirs {
		if dir == "" || strings.EqualFold(filepath.Clean(dir), filepath.Clean(info.Dir)) {
			continue
		}
		cleanupOwnedInstallDir(dir)
	}
	return nil
}

func (s *winTSFSystem) UpdateRegistryIcon(iconPath string) error {
	if strings.TrimSpace(iconPath) == "" {
		return nil
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, s.cfg.UninstallKey(), registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer k.Close()
	return k.SetStringValue("DisplayIcon", iconPath)
}

func (s *winTSFSystem) RemoveRegistry() error {
	oldDirs := s.registryInstallLocations()
	var firstErr error
	if err := registry.DeleteKey(registry.CURRENT_USER, s.cfg.UninstallKey()); err != nil && !errors.Is(err, registry.ErrNotExist) {
		firstErr = err
	}
	keys := append([]string{}, s.cfg.LegacyUninstallKeys()...)
	keys = append(keys, s.cfg.LegacyRegistryKeys...)
	for _, key := range keys {
		_ = registry.DeleteKey(registry.CURRENT_USER, key)
		_ = registry.DeleteKey(registry.LOCAL_MACHINE, key)
	}
	_ = registry.DeleteKey(registry.LOCAL_MACHINE, s.cfg.UninstallKey())
	for _, dir := range oldDirs {
		cleanupOwnedInstallDir(dir)
	}
	return firstErr
}

func (s *winTSFSystem) ReadAutoStart() (bool, bool) {
	return kitplatform.ReadAutoStart(s.cfg.DisplayName, s.cfg.AutoStartSilentFlag)
}

func (s *winTSFSystem) SetAutoStart(exe string, enabled, silent bool) error {
	var args []string
	if silent && s.cfg.AutoStartSilentFlag != "" {
		args = append(args, s.cfg.AutoStartSilentFlag)
	}
	return kitplatform.SetAutoStart(s.cfg.DisplayName, exe, enabled, args...)
}

var (
	ole32               = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInst    = ole32.NewProc("CoCreateInstance")
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procSHChangeNotify  = shell32.NewProc("SHChangeNotify")
	procShellExecuteExW = shell32.NewProc("ShellExecuteExW")
)

const (
	shcneUpdateItem   = 0x00002000
	shcneAssocChanged = 0x08000000
	shcnfIDList       = 0x0000
	shcnfPathW        = 0x0005
	shcnfFlushNoWait  = 0x2000
)

func (s *winTSFSystem) NotifyIconChange(paths ...string) {
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if ptr, err := windows.UTF16PtrFromString(p); err == nil {
			_, _, _ = procSHChangeNotify.Call(
				shcneUpdateItem,
				shcnfPathW|shcnfFlushNoWait,
				uintptr(unsafe.Pointer(ptr)),
				0,
			)
		}
	}
	_, _, _ = procSHChangeNotify.Call(
		shcneAssocChanged,
		shcnfIDList|shcnfFlushNoWait,
		0,
		0,
	)
}

var (
	clsidShellLink = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = windows.GUID{Data1: 0x000214F9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = windows.GUID{Data1: 0x0000010b, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

func comVtable(obj unsafe.Pointer, index int, args ...uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(index)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

func (s *winTSFSystem) CreateShortcut(lnk, target, workDir, iconPath, description string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initErr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	if initErr == nil || initErr == syscall.Errno(1) {
		defer windows.CoUninitialize()
	} else if initErr != syscall.Errno(0x80010106) {
		return initErr
	}
	var link unsafe.Pointer
	hr, _, _ := procCoCreateInst.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1,
		uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&link)),
	)
	if int32(hr) < 0 || link == nil {
		return fmt.Errorf("CoCreateInstance(ShellLink): 0x%08x", uint32(hr))
	}
	release := func(obj unsafe.Pointer) {
		if obj != nil {
			comVtable(obj, 2)
		}
	}
	defer release(link)
	str := func(v string) (*uint16, error) { return windows.UTF16PtrFromString(v) }
	targetPtr, err := str(target)
	if err != nil {
		return err
	}
	if hr := comVtable(link, 20, uintptr(unsafe.Pointer(targetPtr))); int32(hr) < 0 {
		return fmt.Errorf("IShellLink.SetPath: 0x%08x", uint32(hr))
	}
	if workPtr, err := str(workDir); err == nil {
		_ = comVtable(link, 9, uintptr(unsafe.Pointer(workPtr)))
	}
	if descPtr, err := str(description); err == nil {
		_ = comVtable(link, 7, uintptr(unsafe.Pointer(descPtr)))
	}
	if iconPath == "" {
		iconPath = target
	}
	if iconPtr, err := str(iconPath); err == nil {
		_ = comVtable(link, 17, uintptr(unsafe.Pointer(iconPtr)), 0)
	}
	var persist unsafe.Pointer
	hr = comVtable(link, 0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&persist)))
	if int32(hr) < 0 || persist == nil {
		return fmt.Errorf("QueryInterface(IPersistFile): 0x%08x", uint32(hr))
	}
	defer release(persist)
	lnkPtr, err := str(lnk)
	if err != nil {
		return err
	}
	if hr := comVtable(persist, 6, uintptr(unsafe.Pointer(lnkPtr)), 1); int32(hr) < 0 {
		return fmt.Errorf("IPersistFile.Save: 0x%08x", uint32(hr))
	}
	return nil
}

func (s *winTSFSystem) Launch(exe, dir string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	return cmd.Start()
}

func (s *winTSFSystem) CopySelfToTemp(tag string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	in, err := os.Open(self)
	if err != nil {
		return "", err
	}
	defer in.Close()
	prefix := s.cfg.InstallDirName
	if prefix == "" {
		prefix = "lite-ime"
	}
	f, err := os.CreateTemp(os.TempDir(), prefix+"-"+tag+"-*.exe")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := io.Copy(f, in); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func (s *winTSFSystem) StartWorker(exe string, args []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func (s *winTSFSystem) WaitProcessExit(pid int, timeout time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
}

func (s *winTSFSystem) ScheduleDelete(path string) error {
	if p, err := windows.UTF16PtrFromString(path); err == nil {
		_ = windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
	}
	clean := strings.ReplaceAll(path, `"`, "")
	script := `ping -n 3 127.0.0.1 >nul & del /f /q "` + clean + `"`
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
		CmdLine:       `cmd.exe /d /s /c "` + script + `"`,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// windowsTSFOps deploys, grants AppContainer/LPAC ACLs, and registers the
// 64-bit (System32) and 32-bit (SysWOW64) TSF DLLs. Because LiteIME.exe is a
// native 64-bit executable, System32 and SysWOW64 resolve without WOW64 redirection.
type windowsTSFOps struct{}

func windowsRootDir() string {
	if dir, err := windows.GetWindowsDirectory(); err == nil && strings.TrimSpace(dir) != "" {
		return dir
	}
	if dir := os.Getenv("WINDIR"); strings.TrimSpace(dir) != "" {
		return dir
	}
	return `C:\Windows`
}

func (windowsTSFOps) DeployAndRegister(installDir string) error {
	winDir := windowsRootDir()
	sys32 := filepath.Join(winDir, "System32")
	syswow := filepath.Join(winDir, "SysWOW64")
	icacls := filepath.Join(sys32, "icacls.exe")

	src64, src32 := PayloadTSFPaths(installDir)
	dst64 := filepath.Join(sys32, "LiteImeTSF.dll")
	dst32 := filepath.Join(syswow, "LiteImeTSF.dll")

	if _, err := os.Stat(src64); err != nil {
		return fmt.Errorf("missing 64-bit TSF module %s: %w", src64, err)
	}
	if err := deployOneTSFDLL(src64, dst64, icacls, filepath.Join(sys32, "regsvr32.exe")); err != nil {
		return fmt.Errorf("register 64-bit TSF: %w", err)
	}

	if _, err := os.Stat(src32); err == nil {
		if fi, serr := os.Stat(syswow); serr == nil && fi.IsDir() {
			if err := deployOneTSFDLL(src32, dst32, icacls, filepath.Join(syswow, "regsvr32.exe")); err != nil {
				return fmt.Errorf("register 32-bit TSF: %w", err)
			}
		}
	}
	return nil
}

func (windowsTSFOps) UnregisterAndRemove() error {
	winDir := windowsRootDir()
	sys32 := filepath.Join(winDir, "System32")
	syswow := filepath.Join(winDir, "SysWOW64")
	dst64 := filepath.Join(sys32, "LiteImeTSF.dll")
	dst32 := filepath.Join(syswow, "LiteImeTSF.dll")

	if _, err := os.Stat(dst64); err == nil {
		_ = runHidden(filepath.Join(sys32, "regsvr32.exe"), "/s", "/u", dst64)
		_ = removeOrDelayDelete(dst64)
	}
	if _, err := os.Stat(dst32); err == nil {
		_ = runHidden(filepath.Join(syswow, "regsvr32.exe"), "/s", "/u", dst32)
		_ = removeOrDelayDelete(dst32)
	}
	return nil
}

func deployOneTSFDLL(src, dst, icaclsExe, regsvrExe string) error {
	if err := removeOrDelayDelete(dst); err != nil {
		return fmt.Errorf("prepare %s: %w", dst, err)
	}
	if err := copyFileSimple(src, dst); err != nil {
		return fmt.Errorf("copy to %s: %w", dst, err)
	}
	// Grant ALL APPLICATION PACKAGES (UWP/AppContainer) and ALL RESTRICTED APPLICATION PACKAGES (Win11 SearchHost LPAC) RX access.
	_ = runHidden(icaclsExe, dst, "/grant", "*S-1-15-2-1:(RX)", "/Q")
	_ = runHidden(icaclsExe, dst, "/grant", "*S-1-15-2-2:(RX)", "/Q")
	if err := runHidden(regsvrExe, "/s", dst); err != nil {
		return fmt.Errorf("regsvr32 %s: %w", dst, err)
	}
	return nil
}

func removeOrDelayDelete(path string) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	if err := os.Remove(path); err == nil || os.IsNotExist(err) {
		return nil
	}
	// DLL is loaded in running apps (e.g. SearchHost, Explorer, Chrome). Rename aside
	// and schedule deletion on next reboot so the fresh DLL can take its place immediately.
	oldPath := fmt.Sprintf("%s.old.%d", path, time.Now().UnixNano())
	if err := os.Rename(path, oldPath); err != nil {
		return err
	}
	if ptr, err := windows.UTF16PtrFromString(oldPath); err == nil {
		_ = windows.MoveFileEx(ptr, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
	}
	return nil
}

func copyFileSimple(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func runHidden(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w (%s)", err, msg)
		}
		return err
	}
	return nil
}

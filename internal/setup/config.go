// Package setup implements Lite IME's Windows TSF-aware installer/uninstaller
// backend on top of github.com/11ximi/lite-kit/setup and github.com/11ximi/lite-ui/setupui.
package setup

import (
	"errors"
	"path/filepath"

	kitplatform "github.com/11ximi/lite-kit/platform"
	kitsetup "github.com/11ximi/lite-kit/setup"
)

const (
	AppDisplayName    = "Lite IME"
	AppExeName        = "LiteIME.exe"
	AppIdentifier     = "io.lite-ime.desktop"
	LegacyUninstallID = "LiteIME"
	InstallDirName    = "LiteIME"
	IconFileName      = "LiteIME.ico"
	ModelFileName     = "lite-ime-v10.lm"
	TSFDLL64Name      = "LiteImeTSF64.dll"
	TSFDLL32Name      = "LiteImeTSF32.dll"
)

// ErrElevationRequired indicates Administrator privileges are needed to install,
// register, or remove the Windows TSF input method service.
var ErrElevationRequired = errors.New("administrator privileges required")

// TSFOps abstracts Windows TSF DLL deployment and COM/TSF registration for testing.
type TSFOps interface {
	DeployAndRegister(installDir string) error
	UnregisterAndRemove() error
}

// KitConfig returns the canonical lite-kit/setup.Config for Lite IME.
func KitConfig(version string) kitsetup.Config {
	return kitsetup.Config{
		AppExeName:       AppExeName,
		UninstallExeName: kitsetup.DefaultUninstallExeName,
		DisplayName:      AppDisplayName,
		InstallDirName:   InstallDirName,
		Identifier:       AppIdentifier,
		Publisher:        AppDisplayName,
		Version:          version,
		IconFileName:     IconFileName,
		DefaultManifest: []string{
			AppExeName,
			ModelFileName,
			TSFDLL64Name,
			TSFDLL32Name,
			IconFileName,
			"LICENSE",
			"NOTICE.md",
			"THIRD_PARTY_NOTICES.txt",
			"README.md",
		},
		LegacyUninstallIDs:  []string{LegacyUninstallID},
		LegacyFiles:         []string{"lite-ime-v9.lm", "lite-ime-v8.lm", "lite-ime-v6.lm", "lite-ime-v5.lm", "lite-ime-v4.lm", "lite-ime-v3.lm", "register-tsf.ps1", "unregister-tsf.ps1"},
		StartMenuSubdir:     true,
		AutoStartSilentFlag: kitplatform.DefaultSilentFlag,
	}
}

// IsSetupInvocation reports whether argv0/args invoke the setup or uninstall flow.
func IsSetupInvocation(argv0 string, args []string) bool {
	if kitsetup.IsUninstallerNameFor(argv0, kitsetup.DefaultUninstallExeName) {
		return true
	}
	_, ok, err := kitsetup.Parse(args)
	return ok || err != nil
}

// HookedSystem wraps any kitsetup.System so InstallRegistry/RemoveRegistry also
// deploy/register or unregister/remove Lite IME's Windows TSF DLLs.
type HookedSystem struct {
	kitsetup.System
	TSF TSFOps
}

func (h *HookedSystem) InstallRegistry(info kitsetup.RegistryInfo) error {
	if err := h.System.InstallRegistry(info); err != nil {
		return err
	}
	if h.TSF != nil {
		if err := h.TSF.DeployAndRegister(info.Dir); err != nil {
			return err
		}
	}
	return nil
}

func (h *HookedSystem) RemoveRegistry() error {
	var firstErr error
	if h.TSF != nil {
		if err := h.TSF.UnregisterAndRemove(); err != nil {
			firstErr = err
		}
	}
	if err := h.System.RemoveRegistry(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// NotifyIconChange forwards optional IconCacheSystem notifications.
func (h *HookedSystem) NotifyIconChange(paths ...string) {
	if ic, ok := h.System.(kitsetup.IconCacheSystem); ok {
		ic.NotifyIconChange(paths...)
	}
}

// UpdateRegistryIcon forwards optional registry icon updates.
func (h *HookedSystem) UpdateRegistryIcon(iconPath string) error {
	if ic, ok := h.System.(interface{ UpdateRegistryIcon(string) error }); ok {
		return ic.UpdateRegistryIcon(iconPath)
	}
	return nil
}

// PayloadTSFPaths returns the expected 64-bit and 32-bit TSF DLL paths inside dir.
func PayloadTSFPaths(dir string) (dll64, dll32 string) {
	return filepath.Join(dir, TSFDLL64Name), filepath.Join(dir, TSFDLL32Name)
}

package desktop

import (
	"context"
	"fmt"
	"runtime"

	kitupdater "github.com/11ximi/lite-kit/updater"
	"github.com/11ximi/lite-ui/appkit"
	"github.com/11ximi/lite-ui/updateui"
	"github.com/egoist/mygo/ui"

	"github.com/11ximi/lite-ime/internal/i18n"
)

// UpdateController wraps lite-kit/updater.Controller with fine-grained MyGo
// signals for lite-ui/updateui.Section.
type UpdateController struct {
	st          *State
	provider    kitupdater.Provider
	ctrl        *kitupdater.Controller
	version     string
	arch        string
	snapSig     *ui.Signal[kitupdater.Snapshot]
	progressSig *ui.Signal[float64]
	stageSig    *ui.Signal[string]
	onRelaunch  func()
}

// NewUpdateController constructs an UpdateController using provider (typically
// appkit.NewMyGoUpdaterProvider in production or a test fake in unit tests).
func NewUpdateController(st *State, provider kitupdater.Provider, version, arch string, dispatch func(func()), onRelaunch func()) *UpdateController {
	if version == "" {
		version = AppVersion
	}
	if arch == "" {
		arch = runtime.GOARCH
	}
	u := &UpdateController{
		st:          st,
		provider:    provider,
		version:     version,
		arch:        arch,
		snapSig:     ui.NewSignalFunc(kitupdater.Snapshot{}, nil),
		progressSig: ui.NewSignal(-1.0),
		stageSig:    ui.NewSignal(""),
		onRelaunch:  onRelaunch,
	}
	formatDownloading := func(done, total int64) string {
		if total > 0 {
			return i18n.Tf("Downloading %s / %s…", formatBytes(done), formatBytes(total))
		}
		return i18n.T("Downloading…")
	}
	throttle := kitupdater.DefaultProgressThrottle
	if dispatch == nil {
		throttle = -1
	}
	u.ctrl = kitupdater.New(kitupdater.Options{
		Provider:         provider,
		AutoCheck:        st.AutoCheckUpdates.Peek(),
		AutoInstall:      st.AutoInstallUpdates.Peek(),
		FirstCheckDelay:  kitupdater.DefaultFirstCheckDelay,
		CheckInterval:    kitupdater.DefaultCheckInterval,
		ProgressThrottle: throttle,
		Dispatch:         dispatch,
		OnChange: func(s kitupdater.Snapshot) {
			appkit.SyncUpdateSignals(s, u.progressSig, u.stageSig, formatDownloading)
			if s.State == kitupdater.StateDownloading && s.Downloaded > 0 {
				return
			}
			u.snapSig.Set(s)
		},
		OnInstalled: func(s kitupdater.Snapshot) {
			st.ShowToast(i18n.Tf("Lite IME %s is ready after restart.", s.Version), false)
		},
		OnRelaunch: func() {
			if u.onRelaunch != nil {
				u.onRelaunch()
			}
		},
	})
	u.snapSig.Set(u.ctrl.Snapshot())
	return u
}

// Start begins periodic background update checks until ctx is canceled or Close is called.
func (u *UpdateController) Start(ctx context.Context) {
	if u != nil && u.ctrl != nil {
		u.ctrl.Start(ctx)
	}
}

// Close stops periodic update checks.
func (u *UpdateController) Close() {
	if u != nil && u.ctrl != nil {
		u.ctrl.Close()
	}
}

func (u *UpdateController) ProgressSig() *ui.Signal[float64] {
	if u == nil {
		return nil
	}
	return u.progressSig
}

func (u *UpdateController) StageSig() *ui.Signal[string] {
	if u == nil {
		return nil
	}
	return u.stageSig
}

// UIState builds the current lite-ui/updateui.State from the tracked snapshot signal.
func (u *UpdateController) UIState(st *State) updateui.State {
	autoCheck := st.AutoCheckUpdates.Get()
	autoInstall := st.AutoInstallUpdates.Get()
	if u == nil {
		return updateui.State{
			AppName:        "Lite IME",
			CurrentVersion: st.VersionText(),
			Arch:           runtime.GOARCH,
			AutoCheck:      autoCheck,
			AutoInstall:    autoInstall,
		}
	}
	snap := u.snapSig.Get()
	return appkit.SnapshotToUIState(snap, appkit.UpdateDisplayMeta{
		AppName:          "Lite IME",
		CurrentVersion:   u.version,
		Arch:             u.arch,
		AutoCheck:        autoCheck,
		AutoInstall:      autoInstall,
		UnsupportedError: i18n.T("Automatic updates are unavailable in this build."),
		FormatError: func(s kitupdater.Snapshot) string {
			if s.Err == nil {
				return ""
			}
			return i18n.Tf("Update failed: %s", s.Err.Error())
		},
		FormatDownloading: func(done, total int64) string {
			if total > 0 {
				return i18n.Tf("Downloading %s / %s…", formatBytes(done), formatBytes(total))
			}
			return i18n.T("Downloading…")
		},
	})
}

func (u *UpdateController) SetAutoCheck(enabled bool) {
	if u != nil && u.ctrl != nil {
		u.ctrl.SetAutoCheck(enabled)
	}
}

func (u *UpdateController) SetAutoInstall(enabled bool) {
	if u != nil && u.ctrl != nil {
		u.ctrl.SetAutoInstall(enabled)
	}
}

func (u *UpdateController) CheckManual() {
	if u == nil || u.ctrl == nil {
		return
	}
	if u.provider == nil || !u.provider.Enabled() {
		if u.st != nil {
			u.st.ShowToast(i18n.T("Automatic updates are unavailable in this build."), true)
		}
		return
	}
	u.ctrl.Check(true)
}

func (u *UpdateController) Download() {
	if u != nil && u.ctrl != nil {
		u.ctrl.Download()
	}
}

func (u *UpdateController) Install(forceNow bool) {
	if u != nil && u.ctrl != nil {
		u.ctrl.Install(forceNow)
	}
}

func formatBytes(n int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

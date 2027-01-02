package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/11ximi/lite-ime/internal/i18n"
	"github.com/11ximi/lite-ime/internal/ipc"
	"github.com/11ximi/lite-ime/internal/settings"
	"github.com/11ximi/lite-ime/internal/shuangpin"
)

const AppVersion = "0.3.15"

// CandidateItem is one rendered slot inside the fallback candidate popup.
type CandidateItem struct {
	Slot     int
	Text     string
	FromUser bool
}

// State holds all reactive MyGo 1.0 signals shared between Settings, Tray, and the IPC Manager.
// All signal writes MUST happen on the UI thread (via window.Update / UI event handlers).
type State struct {
	// Candidate popup reactive state (used on non-Windows fallback & headless tests)
	Preedit      *ui.Signal[string]
	Candidates   *ui.Signal[[]CandidateItem]
	SlotCount    *ui.Signal[int]
	SlotTexts    [9]*ui.Signal[string]
	Page         *ui.Signal[int]
	TotalPages   *ui.Signal[int]
	Highlight    *ui.Signal[int]
	Mode         *ui.Signal[string] // "zh" or "en"
	EnglishPunct *ui.Signal[bool]
	ModeBadge    *ui.Signal[string]
	LatencyMs    *ui.Signal[float64]

	// Settings navigation & reactive user preferences
	ActiveTab          *ui.Signal[string] // "general" | "appearance" | "dict"
	SchemeIdx          *ui.Signal[int]    // 0=全拼, 1=小鹤, 2=自然码, 3=微软
	LayoutIdx          *ui.Signal[int]    // 0=横排, 1=竖排
	PageSizeIdx        *ui.Signal[int]    // 0=5, 1=7, 2=9
	FontSizeIdx        *ui.Signal[int]    // 0=小, 1=中, 2=大
	ThemeMode          *ui.Signal[string] // "system" | "light" | "dark"
	Language           *ui.Signal[string] // "system" | "en" | "zh-CN"
	DisplayLang        *ui.Signal[string] // resolved active display language ("en" | "zh-CN")
	FuzzyOn            *ui.Signal[bool]
	CommaPeriodPage    *ui.Signal[bool]
	AppAwareMode       *ui.Signal[bool]
	LaunchAtStartup    *ui.Signal[bool]
	StartMinimized     *ui.Signal[bool]
	AutoCheckUpdates   *ui.Signal[bool]
	AutoInstallUpdates *ui.Signal[bool]

	// Voice input (optional offline ASR component downloaded from Settings)
	VoiceEnabled         *ui.Signal[bool]
	VoiceReady           *ui.Signal[bool]
	VoiceDownloading     *ui.Signal[bool]
	VoiceProgress        *ui.Signal[float64]
	VoiceStatus          *ui.Signal[string]
	VoiceRecording       *ui.Signal[bool]
	VoiceHotkey          *ui.Signal[string]
	VoiceHotkeyCapturing *ui.Signal[bool]
	// Floating voice status pill (bottom-center window)
	VoiceToastText *ui.Signal[string]
	VoiceToastKind *ui.Signal[string] // "listening" | "busy" | "done" | "error"

	// Revision counter to sync lite-ui widgets (ThemeModeRow, languageui.Row, startupui.Rows) without rebuilding view
	SettingsRev *ui.Signal[uint64]

	// Status, confirmation modal, and floating toast
	Version          string // runtime app version shown in Settings (set by cmd/lite-ime)
	ModelLoaded      *ui.Signal[bool]
	ModelError       *ui.Signal[string]
	ModelSummary     *ui.Signal[string]
	UserWords        *ui.Signal[int]
	LogPath          *ui.Signal[string]
	ConfirmClearOpen *ui.Signal[bool]
	Toast            *ui.Signal[string]
	ToastErr         *ui.Signal[bool]

	// Platform & app hooks wired by cmd/lite-ime
	SystemLanguages      []string // OS preferred UI languages (mygo.App.PreferredLanguages)
	Updater              *UpdateController
	SystemDark           func() bool
	OnCloseSettings      func()
	OnSelectCandidate    func(slot int)
	OnPrevPage           func()
	OnNextPage           func()
	OnToggleMode         func()
	OnTogglePunct        func()
	OnOpenSettings       func()
	OnQuit               func()
	OnSchemeChange       func(shuangpin.SchemeName)
	OnLayoutChange       func(vertical bool)
	OnPageSizeChange     func(size int)
	OnFontSizeChange     func(idx int)
	OnFuzzyChange        func(enabled bool)
	OnThemeChange        func(mode string)
	OnLanguageChange     func(code string)
	OnBehaviorChange     func()
	OnStartupChange      func(enabled, silent bool) error
	OnAutoCheckChange    func(enabled bool) error
	OnAutoInstallChange  func(enabled bool) error
	OnVoiceToggle        func(enabled bool) error
	OnVoiceDownload      func()
	OnToggleVoice        func()
	OnVoiceHotkeyCapture func()
	OnOpenURL            func(url string)
	OnShowToast          func(msg string, isErr bool)
	OnChooseModel        func()
	OnExportUserDict     func()
	OnImportUserDict     func()
	OnClearUserDict      func()
	OnOpenDataDir        func()
	OnOpenLogFile        func()
}

func NewState() *State {
	st := &State{
		Version:              AppVersion,
		Preedit:              ui.NewSignal(""),
		Candidates:           ui.NewSignalFunc([]CandidateItem(nil), nil),
		SlotCount:            ui.NewSignal(0),
		Page:                 ui.NewSignal(0),
		TotalPages:           ui.NewSignal(0),
		Highlight:            ui.NewSignal(0),
		Mode:                 ui.NewSignal("zh"),
		EnglishPunct:         ui.NewSignal(false),
		ModeBadge:            ui.NewSignal(""),
		LatencyMs:            ui.NewSignal(0.0),
		ActiveTab:            ui.NewSignal("general"),
		SchemeIdx:            ui.NewSignal(0),
		LayoutIdx:            ui.NewSignal(0),
		PageSizeIdx:          ui.NewSignal(0),
		FontSizeIdx:          ui.NewSignal(1),
		ThemeMode:            ui.NewSignal("system"),
		Language:             ui.NewSignal(i18n.System),
		DisplayLang:          ui.NewSignal(i18n.Language()),
		FuzzyOn:              ui.NewSignal(false),
		CommaPeriodPage:      ui.NewSignal(true),
		AppAwareMode:         ui.NewSignal(true),
		LaunchAtStartup:      ui.NewSignal(false),
		StartMinimized:       ui.NewSignal(true),
		AutoCheckUpdates:     ui.NewSignal(true),
		AutoInstallUpdates:   ui.NewSignal(false),
		VoiceEnabled:         ui.NewSignal(false),
		VoiceReady:           ui.NewSignal(false),
		VoiceDownloading:     ui.NewSignal(false),
		VoiceProgress:        ui.NewSignal(-1.0),
		VoiceStatus:          ui.NewSignal(""),
		VoiceRecording:       ui.NewSignal(false),
		VoiceHotkey:          ui.NewSignal("RCtrl"),
		VoiceHotkeyCapturing: ui.NewSignal(false),
		VoiceToastText:       ui.NewSignal(""),
		VoiceToastKind:       ui.NewSignal(""),
		SettingsRev:          ui.NewSignal(uint64(0)),
		ModelLoaded:          ui.NewSignal(true),
		ModelError:           ui.NewSignal(""),
		ModelSummary:         ui.NewSignal("v10 (63.4 MB)"),
		UserWords:            ui.NewSignal(0),
		LogPath:              ui.NewSignal(""),
		ConfirmClearOpen:     ui.NewSignal(false),
		Toast:                ui.NewSignal(""),
		ToastErr:             ui.NewSignal(false),
	}
	for i := range st.SlotTexts {
		st.SlotTexts[i] = ui.NewSignal("")
	}
	return st
}

// VersionText returns the runtime app version, falling back to the compile-time
// default for tests and standalone usage.
func (st *State) VersionText() string {
	if st != nil {
		if v := strings.TrimSpace(st.Version); v != "" {
			return v
		}
	}
	return AppVersion
}

// ShowToast delegates to the host app's auto-dismissing toast handler when wired,
// or updates Toast signals directly in headless tests.
func (st *State) ShowToast(msg string, isErr bool) {
	if st.OnShowToast != nil {
		st.OnShowToast(msg, isErr)
		return
	}
	st.ToastErr.Set(isErr)
	st.Toast.Set(msg)
}

// ApplyConfig populates signals from persisted settings.Config before windows mount.
func (st *State) ApplyConfig(cfg settings.Config) {
	cfg = cfg.Normalize()
	st.SchemeIdx.Set(IndexFromScheme(cfg.Scheme))
	if cfg.Vertical {
		st.LayoutIdx.Set(1)
	} else {
		st.LayoutIdx.Set(0)
	}
	st.PageSizeIdx.Set(IndexFromPageSize(cfg.PageSize))
	st.FontSizeIdx.Set(IndexFromFontSize(cfg.FontSize))
	st.ThemeMode.Set(cfg.Theme)
	st.Language.Set(cfg.Language)
	resolvedLang := i18n.Resolve(cfg.Language, st.SystemLanguages)
	i18n.SetLanguage(resolvedLang)
	st.DisplayLang.Set(resolvedLang)
	st.FuzzyOn.Set(cfg.Fuzzy)
	st.CommaPeriodPage.Set(cfg.CommaPeriodPage)
	st.EnglishPunct.Set(cfg.EnglishPunctInZh)
	st.AppAwareMode.Set(cfg.AppAwareMode)
	st.LaunchAtStartup.Set(cfg.LaunchAtStartup)
	st.StartMinimized.Set(cfg.StartMinimized)
	st.AutoCheckUpdates.Set(cfg.AutoCheckUpdates)
	st.AutoInstallUpdates.Set(cfg.AutoInstallUpdates)
	st.VoiceEnabled.Set(cfg.VoiceEnabled)
	st.VoiceHotkey.Set(cfg.VoiceHotkey)
	st.SettingsRev.Update(func(v uint64) uint64 { return v + 1 })
}

// ToConfig captures current UI signal values into settings.Config for persistence.
func (st *State) ToConfig() settings.Config {
	return settings.Config{
		Scheme:             string(SchemeFromIndex(st.SchemeIdx.Peek())),
		Fuzzy:              st.FuzzyOn.Peek(),
		Vertical:           st.LayoutIdx.Peek() == 1,
		PageSize:           PageSizeFromIndex(st.PageSizeIdx.Peek()),
		Theme:              st.ThemeMode.Peek(),
		Language:           st.Language.Peek(),
		FontSize:           FontSizeFromIndex(st.FontSizeIdx.Peek()),
		CommaPeriodPage:    st.CommaPeriodPage.Peek(),
		EnglishPunctInZh:   st.EnglishPunct.Peek(),
		CtrlSpaceToggle:    true,
		AppAwareMode:       st.AppAwareMode.Peek(),
		LaunchAtStartup:    st.LaunchAtStartup.Peek(),
		StartMinimized:     st.StartMinimized.Peek(),
		AutoCheckUpdates:   st.AutoCheckUpdates.Peek(),
		AutoInstallUpdates: st.AutoInstallUpdates.Peek(),
		VoiceEnabled:       st.VoiceEnabled.Peek(),
		VoiceHotkey:        st.VoiceHotkey.Peek(),
	}.Normalize()
}

// ApplySnapshot updates popup signals from an IPC UISnapshot. Must be called on the UI thread.
func (st *State) ApplySnapshot(snap ipc.UISnapshot) {
	st.Preedit.Set(snap.Preedit)
	items := make([]CandidateItem, len(snap.Candidates))
	for i, txt := range snap.Candidates {
		fu := i < len(snap.FromUser) && snap.FromUser[i]
		items[i] = CandidateItem{Slot: i, Text: txt, FromUser: fu}
	}
	st.Candidates.Set(items)
	n := len(snap.Candidates)
	if n > len(st.SlotTexts) {
		n = len(st.SlotTexts)
	}
	st.SlotCount.Set(n)
	for i := 0; i < len(st.SlotTexts); i++ {
		if i < n {
			st.SlotTexts[i].Set(snap.Candidates[i])
		} else {
			st.SlotTexts[i].Set("")
		}
	}
	st.Page.Set(snap.Page)
	st.TotalPages.Set(snap.TotalPages)
	st.Highlight.Set(snap.Highlight)
	if snap.Mode != "" {
		st.Mode.Set(snap.Mode)
	}
	st.EnglishPunct.Set(snap.EnglishPunct)
	st.ModeBadge.Set(snap.ModeBadge)
	st.LatencyMs.Set(snap.LatencyMs)
}

func SchemeFromIndex(idx int) shuangpin.SchemeName {
	switch idx {
	case 1:
		return shuangpin.SchemeXiaohe
	case 2:
		return shuangpin.SchemeZRM
	case 3:
		return shuangpin.SchemeMS
	default:
		return shuangpin.SchemeFull
	}
}

func IndexFromScheme(sc string) int {
	switch sc {
	case string(shuangpin.SchemeXiaohe):
		return 1
	case string(shuangpin.SchemeZRM):
		return 2
	case string(shuangpin.SchemeMS):
		return 3
	default:
		return 0
	}
}

func PageSizeFromIndex(idx int) int {
	switch idx {
	case 1:
		return 7
	case 2:
		return 9
	default:
		return 5
	}
}

func IndexFromPageSize(n int) int {
	switch n {
	case 7:
		return 1
	case 9:
		return 2
	default:
		return 0
	}
}

func FontSizeFromIndex(idx int) string {
	switch idx {
	case 0:
		return "compact"
	case 2:
		return "large"
	default:
		return "normal"
	}
}

func IndexFromFontSize(f string) int {
	switch f {
	case "compact":
		return 0
	case "large":
		return 2
	default:
		return 1
	}
}

func CandidateFontPx(idx int) float32 {
	switch idx {
	case 0:
		return 14
	case 2:
		return 17
	default:
		return 15.5
	}
}

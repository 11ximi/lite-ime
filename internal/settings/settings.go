package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/11ximi/lite-kit/atomicfile"
	kiti18n "github.com/11ximi/lite-kit/i18n"

	"github.com/11ximi/lite-ime/internal/voice"
)

const maxSettingsBytes = 1 << 20

// Candidate window themes. The persisted values are stable identifiers; adding
// a new style only needs a theme entry in internal/desktop/candidate_theme.go
// and the matching id here.
const (
	CandidateThemeDefault = "wechat"
	CandidateThemeClassic = "classic"
	CandidateThemeMono    = "minimal"
)

// Config holds all persisted Lite IME user preferences (saved atomically to settings.json).
type Config struct {
	Scheme               string `json:"scheme"`                  // "full" | "xiaohe" | "zrm" | "ms"
	Fuzzy                bool   `json:"fuzzy"`                   // common fuzzy pinyin
	Vertical             bool   `json:"vertical"`                // false=horizontal, true=vertical
	PageSize             int    `json:"page_size"`               // 5, 7, or 9
	Theme                string `json:"theme"`                   // "system" | "light" | "dark"
	CandidateTheme       string `json:"candidate_theme"`         // "wechat" | "classic" | "minimal"
	AccentColor          string `json:"accent_color"`            // "" = theme default, else #rrggbb
	FontFamily           string `json:"font_family"`             // "" = built-in stack
	Language             string `json:"language"`                // "system" | "en" | "zh-CN"
	FontSize             string `json:"font_size"`               // "compact" | "normal" | "large"
	CommaPeriodPage      bool   `json:"comma_period_page"`       // allow ',' / '.' to flip pages while composing
	EnglishPunctInZh     bool   `json:"english_punct_in_zh"`     // use half-width ASCII punctuation in Chinese mode
	CtrlSpaceToggle      bool   `json:"ctrl_space_toggle"`       // kept for backward config compatibility
	AppAwareMode         bool   `json:"app_aware_mode"`          // remember Chinese/English mode per host app
	LaunchAtStartup      bool   `json:"launch_at_startup"`       // start automatically on Windows sign-in
	StartMinimized       bool   `json:"start_minimized"`         // stay in system tray on startup
	AutoCheckUpdates     bool   `json:"auto_check_updates"`      // check signed GitHub releases automatically
	AutoInstallUpdates   bool   `json:"auto_install_updates"`    // download and install updates automatically
	VoiceEnabled         bool   `json:"voice_enabled"`           // voice input switch (requires downloaded offline ASR model)
	VoiceHotkey          string `json:"voice_hotkey"`            // global toggle hotkey spec, e.g. "RCtrl" or "Ctrl+Alt+V"
	VoiceCopyToClipboard bool   `json:"voice_copy_to_clipboard"` // also overwrite the clipboard after a successful transcript
}

func Default() Config {
	return Config{
		Scheme:             "full",
		Fuzzy:              false,
		Vertical:           false,
		PageSize:           5,
		Theme:              "system",
		CandidateTheme:     CandidateThemeDefault,
		Language:           kiti18n.System,
		FontSize:           "normal",
		CommaPeriodPage:    true,
		EnglishPunctInZh:   false,
		CtrlSpaceToggle:    true,
		AppAwareMode:       true,
		LaunchAtStartup:    false,
		StartMinimized:     true,
		AutoCheckUpdates:   true,
		AutoInstallUpdates: false,
		VoiceHotkey:        voice.DefaultHotkeySpec,
	}
}

func (c Config) Normalize() Config {
	switch strings.ToLower(strings.TrimSpace(c.Scheme)) {
	case "xiaohe", "zrm", "ms":
		c.Scheme = strings.ToLower(strings.TrimSpace(c.Scheme))
	default:
		c.Scheme = "full"
	}
	if c.PageSize != 5 && c.PageSize != 7 && c.PageSize != 9 {
		c.PageSize = 5
	}
	switch strings.ToLower(strings.TrimSpace(c.Theme)) {
	case "light", "dark":
		c.Theme = strings.ToLower(strings.TrimSpace(c.Theme))
	default:
		c.Theme = "system"
	}
	switch strings.ToLower(strings.TrimSpace(c.CandidateTheme)) {
	case CandidateThemeClassic, CandidateThemeMono:
		c.CandidateTheme = strings.ToLower(strings.TrimSpace(c.CandidateTheme))
	default:
		c.CandidateTheme = CandidateThemeDefault
	}
	c.AccentColor = strings.TrimSpace(c.AccentColor)
	c.FontFamily = strings.TrimSpace(c.FontFamily)
	c.Language = kiti18n.NormalizeSetting(c.Language)
	switch strings.ToLower(strings.TrimSpace(c.FontSize)) {
	case "compact", "large":
		c.FontSize = strings.ToLower(strings.TrimSpace(c.FontSize))
	default:
		c.FontSize = "normal"
	}
	if hk, err := voice.ParseHotkey(c.VoiceHotkey); err == nil {
		c.VoiceHotkey = hk.Format()
	} else {
		c.VoiceHotkey = voice.DefaultHotkeySpec
	}
	return c
}

type Store struct {
	path string
}

func NewStore(dataDir string) *Store {
	if dataDir == "" {
		return &Store{}
	}
	return &Store{path: filepath.Join(dataDir, "settings.json")}
}

func (s *Store) Path() string { return s.path }

func (s *Store) Load() (Config, error) {
	cfg := Default()
	if s.path == "" {
		return cfg, nil
	}
	b, err := atomicfile.ReadLimited(s.path, maxSettingsBytes)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		_, _ = atomicfile.BackupCorrupt(s.path)
		return Default(), err
	}
	return cfg.Normalize(), nil
}

func (s *Store) Save(cfg Config) error {
	if s.path == "" {
		return nil
	}
	return atomicfile.WriteJSON(s.path, cfg.Normalize(), 0o600)
}

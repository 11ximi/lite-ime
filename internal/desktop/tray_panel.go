package desktop

import (
	"github.com/11ximi/lite-ui/trayui"

	"github.com/11ximi/lite-ime/internal/i18n"
)

// TrayStatusText returns the concise single-line status shared by the tray tooltip and Arc tray panel header.
func (st *State) TrayStatusText() string {
	if !st.ModelLoaded.Peek() {
		return i18n.T("Language model not loaded")
	}
	if st.Mode.Peek() == "en" {
		return i18n.T("English mode")
	}
	if st.EnglishPunct.Peek() {
		return i18n.T("Chinese · English punct")
	}
	return i18n.T("Chinese · Chinese punct")
}

// TrayPanel builds the shared Lite-family Arc glass tray flyout snapshot for Lite IME.
func (st *State) TrayPanel() trayui.Panel {
	isEn := st.Mode.Peek() == "en"
	enPunct := st.EnglishPunct.Peek()

	modeLabel := i18n.T("Switch to English")
	if isEn {
		modeLabel = i18n.T("Switch to Chinese")
	}
	punctLabel := i18n.T("Use English punctuation")
	if enPunct {
		punctLabel = i18n.T("Use Chinese punctuation")
	}

	modeRow := trayui.Row{
		Key:   "tray-toggle-mode",
		Icon:  "globe",
		Label: modeLabel,
		Hint:  "Shift",
		OnClick: func() {
			if st.OnToggleMode != nil {
				st.OnToggleMode()
			}
		},
	}
	punctRow := trayui.Row{
		Key:   "tray-toggle-punct",
		Icon:  "code",
		Label: punctLabel,
		Hint:  "Ctrl+.",
		OnClick: func() {
			if st.OnTogglePunct != nil {
				st.OnTogglePunct()
			}
		},
	}
	settingsRow := trayui.Row{
		Key:   "tray-open-settings",
		Icon:  "settings",
		Label: i18n.T("Preferences"),
		OnClick: func() {
			if st.OnOpenSettings != nil {
				st.OnOpenSettings()
			}
		},
	}
	quitRow := trayui.Row{
		Key:   "tray-quit",
		Icon:  "power",
		Label: i18n.T("Quit"),
		OnClick: func() {
			if st.OnQuit != nil {
				st.OnQuit()
			}
		},
	}

	return trayui.Panel{
		Sections: []trayui.Section{
			{Rows: []trayui.Row{modeRow, punctRow}},
			{Rows: []trayui.Row{settingsRow}},
			{Rows: []trayui.Row{quitRow}},
		},
	}
}

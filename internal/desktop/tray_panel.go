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
	voiceLabel := i18n.T("Start voice input")
	if st.VoiceRecording.Peek() {
		voiceLabel = i18n.T("Stop voice input")
	}
	voiceRow := trayui.Row{
		Key:   "tray-toggle-voice",
		Icon:  "mic",
		Label: voiceLabel,
		Hint:  VoiceHotkeyLabel(st.VoiceHotkey.Peek()),
		OnClick: func() {
			if st.OnToggleVoice != nil {
				st.OnToggleVoice()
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
			{Rows: []trayui.Row{voiceRow}},
			{Rows: []trayui.Row{settingsRow}},
			{Rows: []trayui.Row{quitRow}},
		},
	}
}

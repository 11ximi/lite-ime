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

// TrayPanel builds the shared Lite-family Arc glass tray flyout snapshot for
// Lite IME: Show window (the Settings window is the app's only window), the
// app-specific voice input toggle, and Quit. Settings… is omitted because
// Show window already opens the Settings window.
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

	return trayui.FamilyPanel(trayui.FamilyOptions{
		Labels: trayui.FamilyLabels{
			Show: i18n.T("Show window"),
			Quit: i18n.T("Quit"),
		},
		Show: func() {
			if st.OnOpenSettings != nil {
				st.OnOpenSettings()
			}
		},
		Quit: func() {
			if st.OnQuit != nil {
				st.OnQuit()
			}
		},
		Extra: []trayui.Section{{Rows: []trayui.Row{voiceRow}}},
	})
}

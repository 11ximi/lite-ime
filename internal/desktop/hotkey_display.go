package desktop

import (
	"strings"

	"github.com/11ximi/lite-ime/internal/i18n"
	"github.com/11ximi/lite-ime/internal/voice"
)

// voiceHotkeyKeycaps splits a hotkey spec ("RCtrl", "Ctrl+Alt+V") into the
// localized keycap labels shown in Settings and the tray panel.
func voiceHotkeyKeycaps(spec string) []string {
	h, err := voice.ParseHotkey(spec)
	if err != nil {
		return []string{spec}
	}
	parts := make([]string, 0, 5)
	if h.Mods&voice.ModControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if h.Mods&voice.ModAlt != 0 {
		parts = append(parts, "Alt")
	}
	if h.Mods&voice.ModShift != 0 {
		parts = append(parts, "Shift")
	}
	if h.Mods&voice.ModWin != 0 {
		parts = append(parts, "Win")
	}
	parts = append(parts, voiceKeyLabel(h.VK))
	return parts
}

// VoiceHotkeyLabel renders a hotkey spec as one string ("右 Ctrl", "Ctrl + Alt + V").
func VoiceHotkeyLabel(spec string) string {
	return strings.Join(voiceHotkeyKeycaps(spec), " + ")
}

func voiceKeyLabel(vk uint32) string {
	switch vk {
	case voice.VKRCtrl:
		return i18n.T("Right Ctrl")
	case voice.VKLCtrl:
		return i18n.T("Left Ctrl")
	case voice.VKRAlt:
		return i18n.T("Right Alt")
	case voice.VKLAlt:
		return i18n.T("Left Alt")
	case voice.VKRShift:
		return i18n.T("Right Shift")
	case voice.VKLShift:
		return i18n.T("Left Shift")
	}
	return voice.VKName(vk)
}

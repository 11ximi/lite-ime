package voice

import (
	"errors"
	"testing"
)

func TestParseHotkeyRoundtrip(t *testing.T) {
	cases := []struct{ spec, want string }{
		{"RCtrl", "RCtrl"},
		{"rctrl", "RCtrl"},
		{"Ctrl+Alt+V", "Ctrl+Alt+V"},
		{"ctrl+shift+f9", "Ctrl+Shift+F9"},
		{"Alt+Space", "Alt+Space"},
		{"", "RCtrl"},
		{"LCtrl", "LCtrl"},
		{"F9", "F9"},
	}
	for _, c := range cases {
		h, err := ParseHotkey(c.spec)
		if err != nil {
			t.Fatalf("ParseHotkey(%q): %v", c.spec, err)
		}
		if got := h.Format(); got != c.want {
			t.Fatalf("ParseHotkey(%q).Format() = %q, want %q", c.spec, got, c.want)
		}
	}
}

func TestParseHotkeyRejectsBareTypingKeys(t *testing.T) {
	for _, spec := range []string{"V", "a", "1", "Ctrl+", "Ctrl+Nope", "Ctrl+Alt"} {
		if h, err := ParseHotkey(spec); err == nil {
			t.Fatalf("ParseHotkey(%q) = %+v, want error", spec, h)
		}
	}
}

func TestHotkeyFromPressed(t *testing.T) {
	h, err := hotkeyFromPressed([]uint32{VKRCtrl})
	if err != nil || h.Mods != 0 || h.VK != VKRCtrl {
		t.Fatalf("bare RCtrl = %+v, err=%v", h, err)
	}
	h, err = hotkeyFromPressed([]uint32{VKLAlt, VKLCtrl, 'V'})
	if err != nil || h.Mods != ModControl|ModAlt || h.VK != 'V' {
		t.Fatalf("Ctrl+Alt+V = %+v, err=%v", h, err)
	}
	if _, err := hotkeyFromPressed([]uint32{VKEscape}); !errors.Is(err, ErrCaptureCanceled) {
		t.Fatalf("Esc should cancel, got %v", err)
	}
	if _, err := hotkeyFromPressed([]uint32{VKLCtrl, VKRCtrl}); err == nil {
		t.Fatal("two bare modifiers should be rejected")
	}
	if _, err := hotkeyFromPressed([]uint32{'V'}); err == nil {
		t.Fatal("bare typing key should be rejected")
	}
}

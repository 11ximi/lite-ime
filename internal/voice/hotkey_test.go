package voice

import (
	"errors"
	"testing"
	"time"
)

func TestRightCtrlGesture(t *testing.T) {
	type sample struct {
		ms          int
		down, other bool
	}
	press := sample{0, true, false}
	hold := sample{120, true, false}
	release := sample{2000, false, false}
	chord := sample{90, true, true}
	for _, test := range []struct {
		name  string
		input []sample
		want  string
	}{
		{"tap", []sample{press, {50, false, false}}, "tap"},
		{"not waiting for release", []sample{press, hold}, "start"},
		{"hold only starts once", []sample{press, hold, {1800, true, false}, release}, "start"},
		{"shortcut", []sample{press, chord, hold, release}, ""},
		{"late shortcut discards capture", []sample{press, hold, {500, true, true}, release}, "start,discard"},
		{"modifier already held", []sample{{0, true, true}, hold, release}, ""},
		{"alternate key on release", []sample{press, {75, false, true}}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var g modifierGesture
			var got string
			for _, s := range test.input {
				g.update(time.UnixMilli(int64(s.ms)), s.down, false, s.other,
					func() { got += "tap" },
					func() func() { got += "start"; return func() { got += ",discard" } })
			}
			if got != test.want {
				t.Fatalf("events %q, want %q", got, test.want)
			}
		})
	}
}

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

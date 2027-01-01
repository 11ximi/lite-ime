package voice

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Hotkey modifier and virtual-key constants (match Win32 MOD_* / VK_* values).
const (
	ModAlt      uint32 = 0x0001
	ModControl  uint32 = 0x0002
	ModShift    uint32 = 0x0004
	ModWin      uint32 = 0x0008
	ModNoRepeat uint32 = 0x4000

	VKLShift uint32 = 0xA0
	VKRShift uint32 = 0xA1
	VKLCtrl  uint32 = 0xA2
	VKRCtrl  uint32 = 0xA3
	VKLAlt   uint32 = 0xA4
	VKRAlt   uint32 = 0xA5
	VKLWin   uint32 = 0x5B
	VKRWin   uint32 = 0x5C

	VKEscape uint32 = 0x1B
	VKTab    uint32 = 0x09
	VKSpace  uint32 = 0x20
	VKReturn uint32 = 0x0D
	VKBack   uint32 = 0x08
	VKDelete uint32 = 0x2E
	VKInsert uint32 = 0x2D
	VKHome   uint32 = 0x24
	VKEnd    uint32 = 0x23
	VKPrior  uint32 = 0x21
	VKNext   uint32 = 0x22
	VKLeft   uint32 = 0x25
	VKUp     uint32 = 0x26
	VKRight  uint32 = 0x27
	VKDown   uint32 = 0x28
)

// HotkeySpec is the persisted default: tap Right Ctrl once to start, again to stop.
const DefaultHotkeySpec = "RCtrl"

// Hotkey is a global hotkey: an optional modifier mask plus one virtual key.
// A bare modifier key (Right Ctrl by default) is allowed and detected by polling.
type Hotkey struct {
	Mods uint32
	VK   uint32
}

// Give normal Ctrl shortcuts a short head start. A tap fires on release;
// holding Right Ctrl alone starts dictation without waiting for key-up.
const rightCtrlHoldDelay = 120 * time.Millisecond

type modifierGesture struct {
	downAt          time.Time
	used, triedHold bool
	cancelHold      func()
}

func (g *modifierGesture) update(now time.Time, down, tapped, other bool, tap func(), hold func() func()) {
	if g.downAt.IsZero() {
		if !down {
			if tapped && !other {
				tap()
			}
			return
		}
		g.downAt = now
	}
	if other && !g.used {
		g.used = true
		if g.cancelHold != nil {
			g.cancelHold()
			g.cancelHold = nil
		}
	}
	if !down {
		if !g.used && g.cancelHold == nil {
			tap()
		}
		*g = modifierGesture{}
		return
	}
	if !g.used && !g.triedHold && hold != nil && now.Sub(g.downAt) >= rightCtrlHoldDelay {
		g.triedHold = true
		g.cancelHold = hold()
	}
}

// DefaultHotkey returns the default Right Ctrl hotkey.
func DefaultHotkey() Hotkey { return Hotkey{VK: VKRCtrl} }

var vkNames = map[uint32]string{
	VKLShift: "LShift", VKRShift: "RShift", VKLCtrl: "LCtrl", VKRCtrl: "RCtrl",
	VKLAlt: "LAlt", VKRAlt: "RAlt", VKLWin: "LWin", VKRWin: "RWin",
	VKEscape: "Esc", VKTab: "Tab", VKSpace: "Space", VKReturn: "Enter",
	VKBack: "Backspace", VKDelete: "Delete", VKInsert: "Insert",
	VKHome: "Home", VKEnd: "End", VKPrior: "PageUp", VKNext: "PageDown",
	VKLeft: "Left", VKUp: "Up", VKRight: "Right", VKDown: "Down",
	0xBA: ";", 0xBB: "=", 0xBC: ",", 0xBD: "-", 0xBE: ".", 0xBF: "/",
	0xC0: "`", 0xDB: "[", 0xDC: "\\", 0xDD: "]", 0xDE: "'",
}

var nameToVK = map[string]uint32{}

func init() {
	for vk, name := range vkNames {
		nameToVK[strings.ToLower(name)] = vk
	}
	for c := uint32('A'); c <= 'Z'; c++ {
		nameToVK[string(rune(c))] = c
		nameToVK[strings.ToLower(string(rune(c)))] = c
	}
	for c := uint32('0'); c <= '9'; c++ {
		nameToVK[string(rune(c))] = c
	}
	for i := 1; i <= 24; i++ {
		nameToVK[fmt.Sprintf("f%d", i)] = 0x6F + uint32(i)
	}
	nameToVK["ctrl"] = VKLCtrl
	nameToVK["control"] = VKLCtrl
	nameToVK["alt"] = VKLAlt
	nameToVK["shift"] = VKLShift
	nameToVK["win"] = VKLWin
}

// VKName returns the canonical display token for a virtual key (e.g. "RCtrl", "V", "F9").
func VKName(vk uint32) string {
	if name, ok := vkNames[vk]; ok {
		return name
	}
	if vk >= 'A' && vk <= 'Z' {
		return string(rune(vk))
	}
	if vk >= '0' && vk <= '9' {
		return string(rune(vk))
	}
	if vk >= 0x70 && vk <= 0x87 {
		return fmt.Sprintf("F%d", vk-0x6F)
	}
	return fmt.Sprintf("VK_%02X", vk)
}

// IsModifierVK reports whether vk is a modifier key (Ctrl/Alt/Shift/Win).
func IsModifierVK(vk uint32) bool {
	switch vk {
	case VKLShift, VKRShift, VKLCtrl, VKRCtrl, VKLAlt, VKRAlt, VKLWin, VKRWin, 0x10, 0x11, 0x12:
		return true
	}
	return false
}

func isFunctionVK(vk uint32) bool { return vk >= 0x70 && vk <= 0x87 }

// Format renders the hotkey as its canonical spec string ("RCtrl", "Ctrl+Alt+V").
func (h Hotkey) Format() string {
	parts := make([]string, 0, 5)
	if h.Mods&ModControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if h.Mods&ModAlt != 0 {
		parts = append(parts, "Alt")
	}
	if h.Mods&ModShift != 0 {
		parts = append(parts, "Shift")
	}
	if h.Mods&ModWin != 0 {
		parts = append(parts, "Win")
	}
	if h.VK != 0 {
		parts = append(parts, VKName(h.VK))
	}
	return strings.Join(parts, "+")
}

// Validate rejects bare printable keys that would steal ordinary typing.
func (h Hotkey) Validate() error {
	if h.VK == 0 {
		return errors.New("voice: empty hotkey")
	}
	if h.Mods != 0 {
		return nil
	}
	if IsModifierVK(h.VK) || isFunctionVK(h.VK) {
		return nil
	}
	return errors.New("voice: single keys must be a modifier (e.g. Right Ctrl) or a function key")
}

// ParseHotkey parses a spec string such as "RCtrl" or "Ctrl+Alt+V".
func ParseHotkey(spec string) (Hotkey, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return DefaultHotkey(), nil
	}
	tokens := strings.Split(spec, "+")
	h := Hotkey{}
	for i, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			return Hotkey{}, fmt.Errorf("voice: invalid hotkey %q", spec)
		}
		lower := strings.ToLower(tok)
		last := i == len(tokens)-1
		if !last {
			switch lower {
			case "ctrl", "control":
				h.Mods |= ModControl
			case "alt":
				h.Mods |= ModAlt
			case "shift":
				h.Mods |= ModShift
			case "win":
				h.Mods |= ModWin
			default:
				return Hotkey{}, fmt.Errorf("voice: invalid hotkey modifier %q", tok)
			}
			continue
		}
		vk, ok := nameToVK[lower]
		if !ok {
			return Hotkey{}, fmt.Errorf("voice: unknown hotkey key %q", tok)
		}
		// A left/right-specific modifier already implies its modifier bit.
		switch vk {
		case VKLCtrl, VKRCtrl:
			h.Mods |= ModControl
		case VKLAlt, VKRAlt:
			h.Mods |= ModAlt
		case VKLShift, VKRShift:
			h.Mods |= ModShift
		case VKLWin, VKRWin:
			h.Mods |= ModWin
		}
		h.VK = vk
	}
	// A lone modifier ("RCtrl", "LCtrl") is a bare-key hotkey, not mods-only.
	if h.VK == 0 {
		return Hotkey{}, fmt.Errorf("voice: hotkey %q has no key", spec)
	}
	if IsModifierVK(h.VK) {
		// A bare modifier key is a hotkey by itself; combining modifiers as the
		// main key ("Ctrl+Alt") is not a real combination.
		if h.Mods != modifierBitOf(h.VK) {
			return Hotkey{}, fmt.Errorf("voice: hotkey %q must use one non-modifier key", spec)
		}
		h.Mods = 0
	}
	if err := h.Validate(); err != nil {
		return Hotkey{}, err
	}
	return h, nil
}

func modifierBitOf(vk uint32) uint32 {
	switch vk {
	case VKLCtrl, VKRCtrl:
		return ModControl
	case VKLAlt, VKRAlt:
		return ModAlt
	case VKLShift, VKRShift:
		return ModShift
	case VKLWin, VKRWin:
		return ModWin
	}
	return 0
}

func hotkeyFromPressed(order []uint32) (Hotkey, error) {
	if len(order) == 1 && order[0] == VKEscape {
		return Hotkey{}, ErrCaptureCanceled
	}
	var (
		mods   uint32
		mainVK uint32
	)
	for _, vk := range order {
		switch vk {
		case VKLCtrl, VKRCtrl:
			mods |= ModControl
		case VKLAlt, VKRAlt:
			mods |= ModAlt
		case VKLShift, VKRShift:
			mods |= ModShift
		case VKLWin, VKRWin:
			mods |= ModWin
		default:
			mainVK = vk
		}
	}
	if mainVK == 0 {
		if len(order) == 1 {
			return Hotkey{VK: order[0]}, nil
		}
		return Hotkey{}, errors.New("voice: press a single modifier key or a modifier combination")
	}
	h := Hotkey{Mods: mods, VK: mainVK}
	if err := h.Validate(); err != nil {
		return Hotkey{}, err
	}
	return h, nil
}

//go:build !windows

package voice

import (
	"context"
	"errors"
)

// ErrCaptureCanceled is returned by CaptureHotkey when the user presses Esc.
var ErrCaptureCanceled = errors.New("voice: hotkey capture canceled")

// RegisterHotkey requires Windows.
func RegisterHotkey(h Hotkey, onPress func(), onHold func() func()) (func(), error) {
	return nil, errors.New("voice: global hotkey requires Windows")
}

// RegisterCancelHotkey requires Windows.
func RegisterCancelHotkey(onPress func()) (func(), error) {
	return nil, errors.New("voice: cancel hotkey requires Windows")
}

// CaptureHotkey requires Windows.
func CaptureHotkey(ctx context.Context) (Hotkey, error) {
	return Hotkey{}, errors.New("voice: global hotkey requires Windows")
}

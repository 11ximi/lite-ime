//go:build windows

package voice

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW    = user32.NewProc("CreateWindowExW")
	procRegisterHotKey     = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey   = user32.NewProc("UnregisterHotKey")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procDefWindowProcW     = user32.NewProc("DefWindowProcW")
	procPostThreadMessageW = user32.NewProc("PostThreadMessageW")
	procGetAsyncKeyState   = user32.NewProc("GetAsyncKeyState")
	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
)

const (
	wmHotkey = 0x0312
	wmQuit   = 0x0012
	hotkeyID = 1
	// hwndMessage is HWND_MESSAGE (-3): a message-only window.
	hwndMessage = ^uintptr(2)

	pollInterval = 15 * time.Millisecond
)

// ErrCaptureCanceled is returned by CaptureHotkey when the user presses Esc.
var ErrCaptureCanceled = errors.New("voice: hotkey capture canceled")

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

// Only one global hotkey is registered at a time (voice input toggle).
var (
	hotkeyMu       sync.Mutex
	hotkeyHandler  func()
	hotkeyThreadID uint32
	hotkeyProc     = windows.NewCallback(hotkeyWndProc)
)

func hotkeyWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	if message == wmHotkey && wParam == hotkeyID {
		hotkeyMu.Lock()
		cb := hotkeyHandler
		hotkeyMu.Unlock()
		if cb != nil {
			go cb()
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

// RegisterHotkey registers h globally and starts its watcher. onPress is invoked
// from a fresh goroutine each time the key is activated (pressed and released
// without any other key or mouse button involved). Call the returned stop
// function to unregister the hotkey and end the watcher.
//
// Bare modifier hotkeys (Right Ctrl by default) cannot be registered through
// RegisterHotKey, so they are detected by polling GetAsyncKeyState; combinations
// with a non-modifier key use RegisterHotKey and are exclusive system-wide.
func RegisterHotkey(h Hotkey, onPress func()) (func(), error) {
	if err := h.Validate(); err != nil {
		return nil, err
	}
	if h.Mods == 0 && IsModifierVK(h.VK) {
		return registerModifierPoll(h.VK, onPress), nil
	}
	return registerWinHotkey(h, onPress)
}

func registerModifierPoll(vk uint32, onPress func()) func() {
	stopCh := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		held := false
		used := false
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				st := asyncKeyState(vk)
				down := st&0x8000 != 0
				pressedSince := st&0x0001 != 0
				switch {
				case !held && down:
					held = true
					used = otherKeyDown(vk)
				case !held && !down && pressedSince:
					// Completed between two polls.
					if !otherKeyDown(vk) && onPress != nil {
						go onPress()
					}
				case held && down:
					if !used && otherKeyDown(vk) {
						used = true
					}
				case held && !down:
					if !used && onPress != nil {
						go onPress()
					}
					held = false
					used = false
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stopCh)
			<-done
		})
	}
}

// CaptureHotkey waits for the next key combination the user presses and returns
// it. Esc alone cancels with ErrCaptureCanceled.
func CaptureHotkey(ctx context.Context) (Hotkey, error) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	prev := scanPressed()
	var order []uint32
	for {
		select {
		case <-ctx.Done():
			return Hotkey{}, ctx.Err()
		case <-ticker.C:
			cur := scanPressed()
			for vk := range cur {
				if !prev[vk] {
					order = append(order, vk)
				}
			}
			prev = cur
			if len(cur) == 0 && len(order) > 0 {
				return hotkeyFromPressed(order)
			}
		}
	}
}

func asyncKeyState(vk uint32) uint16 {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return uint16(r)
}

// scanPressed returns the set of virtual keys (keyboard and mouse buttons)
// currently held down.
func scanPressed() map[uint32]bool {
	out := make(map[uint32]bool, 8)
	for vk := uint32(1); vk < 255; vk++ {
		// Generic shift/ctrl/alt report either side; side-specific VKs cover them.
		if vk == 0x10 || vk == 0x11 || vk == 0x12 {
			continue
		}
		if asyncKeyState(vk)&0x8000 != 0 {
			out[vk] = true
		}
	}
	return out
}

// otherKeyDown reports whether any key or mouse button other than exclude is
// held down (generic shift/ctrl/alt are skipped to avoid double counting).
func otherKeyDown(exclude uint32) bool {
	for vk := uint32(1); vk < 255; vk++ {
		if vk == exclude || vk == 0x10 || vk == 0x11 || vk == 0x12 {
			continue
		}
		if asyncKeyState(vk)&0x8000 != 0 {
			return true
		}
	}
	return false
}

// registerWinHotkey uses RegisterHotKey on a message-only window and pumps its
// message loop on a dedicated OS thread.
func registerWinHotkey(h Hotkey, onPress func()) (func(), error) {
	if err := user32.Load(); err != nil {
		return nil, fmt.Errorf("voice: user32 unavailable: %w", err)
	}
	ready := make(chan error, 1)
	done := make(chan struct{})
	var once sync.Once

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)

		hInst, _, _ := procGetModuleHandleW.Call(0)
		className, err := windows.UTF16PtrFromString("LiteIMEVoiceHotkey")
		if err != nil {
			ready <- err
			return
		}
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   hotkeyProc,
			hInstance:     hInst,
			lpszClassName: className,
		}
		if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			ready <- fmt.Errorf("voice: RegisterClassEx failed: %v", e)
			return
		}
		hwnd, _, e := procCreateWindowExW.Call(
			0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)),
			0, 0, 0, 0, 0, hwndMessage, 0, hInst, 0,
		)
		if hwnd == 0 {
			ready <- fmt.Errorf("voice: CreateWindowEx failed: %v", e)
			return
		}
		if r, _, e := procRegisterHotKey.Call(hwnd, hotkeyID, uintptr(h.Mods|ModNoRepeat), uintptr(h.VK)); r == 0 {
			_, _, _ = procDestroyWindow.Call(hwnd)
			ready <- fmt.Errorf("voice: RegisterHotKey(%s) failed (already in use?): %v", h.Format(), e)
			return
		}
		tid, _, _ := procGetCurrentThreadID.Call()
		hotkeyMu.Lock()
		hotkeyHandler = onPress
		hotkeyThreadID = uint32(tid)
		hotkeyMu.Unlock()
		ready <- nil

		for {
			var m winMsg
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		_, _, _ = procUnregisterHotKey.Call(hwnd, hotkeyID)
		_, _, _ = procDestroyWindow.Call(hwnd)
	}()

	if err := <-ready; err != nil {
		<-done
		return nil, err
	}
	stop := func() {
		once.Do(func() {
			hotkeyMu.Lock()
			tid := hotkeyThreadID
			hotkeyThreadID = 0
			hotkeyMu.Unlock()
			if tid != 0 {
				_, _, _ = procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
			}
			<-done
		})
	}
	return stop, nil
}

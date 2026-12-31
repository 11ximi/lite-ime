//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	msgUser32      = windows.NewLazySystemDLL("user32.dll")
	procMessageBox = msgUser32.NewProc("MessageBoxW")
)

const (
	mbOK        = 0x00000000
	mbIconError = 0x00000010
)

func showFatalDialog(title, body string) {
	t, err1 := windows.UTF16PtrFromString(title)
	b, err2 := windows.UTF16PtrFromString(body)
	if err1 != nil || err2 != nil {
		return
	}
	_, _, _ = procMessageBox.Call(0, uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(t)), mbOK|mbIconError)
}

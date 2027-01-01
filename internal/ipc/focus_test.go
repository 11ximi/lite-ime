package ipc

import "testing"

func TestFirstShiftAfterRestartOrSwitch(t *testing.T) {
	const chrome, tern = 1, 2
	for _, previous := range []uint64{0, tern} {
		m := NewManager(nil, nil)
		m.isForeground = func(hwnd uint64) bool { return hwnd == chrome }
		if previous != 0 {
			m.Handle(Request{Op: "focus", Hwnd: previous, Active: true, App: "tern.exe"})
			m.SetMode("en")
		}
		req := Request{Op: "toggle_mode", Hwnd: chrome, App: "chrome.exe"}
		if r := m.Handle(req); r.OK {
			t.Fatal("ordinary background toggle claimed focus")
		}
		req.Active, req.RequestID = true, "tap"
		want := "en"
		if previous != 0 {
			want = "zh"
		}
		if r := m.Handle(req); !r.OK || r.Mode != want {
			t.Fatalf("first Shift with previous host %d: %+v", previous, r)
		}
		req.Retry = true
		if r := m.Handle(req); !r.OK || r.Mode != want {
			t.Fatalf("replayed tap: %+v", r)
		}
		if hwnd, app := m.ActiveHost(); hwnd != chrome || app != "chrome.exe" {
			t.Fatalf("host=%d app=%q", hwnd, app)
		}
		if !m.CommitExternal("测试") || m.Handle(Request{Op: "poll_commit", Hwnd: chrome}).Commit != "测试" {
			t.Fatal("focus was not restored for dictation")
		}
	}
}

func TestForegroundShiftProtectsFocusAndMode(t *testing.T) {
	m := NewManager(nil, nil)
	active := uint64(1)
	m.isForeground = func(hwnd uint64) bool { return hwnd == active }
	focus := Request{Op: "focus", Hwnd: 1, App: "chrome.exe", Active: true}
	m.Handle(focus)
	m.SetMode("en")
	m.Handle(Request{Op: "focus", Hwnd: 2, App: "tern.exe", Active: true})
	m.SetMode("zh")
	if m.CommitExternal("wrong host") {
		t.Fatal("allowed stale dictation target")
	}
	if r := m.Handle(Request{Op: "toggle_mode", Active: true, Hwnd: 2, App: "tern.exe"}); r.OK {
		t.Fatal("background Shift changed the input mode")
	}
	tap := Request{Op: "toggle_mode", Active: true, Hwnd: 1, App: "chrome.exe"}
	if r := m.Handle(tap); !r.OK || r.Mode != "zh" {
		t.Fatalf("should toggle from Chrome's saved English mode: %+v", r)
	}
	focus.Password = true
	m.Handle(focus)
	if r := m.Handle(tap); r.OK || m.CommitExternal("password") {
		t.Fatalf("password accepted input: %+v", r)
	}
	m.Handle(Request{Op: "focus", Hwnd: 1, Active: false})
	if hwnd, app := m.ActiveHost(); hwnd != 0 || app != "" || m.CommitExternal("after blur") {
		t.Fatalf("still active after blur: %d %q", hwnd, app)
	}
}

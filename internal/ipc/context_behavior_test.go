package ipc_test

import (
	"testing"

	"github.com/11ximi/lite-ime/internal/ipc"
)

func spaceKey() ipc.Request {
	return ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true, Hwnd: 0x4300}
}

func TestLimitedContextAcrossSpaceCommit(t *testing.T) {
	mgr := newTestManager(t, nil)
	typePinyin(mgr, "pingmu", 0x4300)
	if r := mgr.Handle(spaceKey()); r.Commit != "屏幕" {
		t.Fatalf("want 屏幕, got %+v", r)
	}
	r := typePinyin(mgr, "xianshi", 0x4300)
	if len(r.Candidates) == 0 || r.Candidates[0] != "显示" {
		t.Fatalf("context 屏幕 should prefer 显示, got %+v", r)
	}
}

func TestContextClearsAtBoundaries(t *testing.T) {
	const hwnd = 0x4300
	cases := []struct {
		name string
		run  func(m *ipc.Manager)
	}{
		{"punctuation", func(m *ipc.Manager) {
			m.Handle(ipc.Request{Op: "key", VK: ipc.VKOemPeriod, Char: ".", Down: true, Hwnd: hwnd})
		}},
		{"enter", func(m *ipc.Manager) {
			m.Handle(ipc.Request{Op: "key", VK: ipc.VKReturn, Down: true, Hwnd: hwnd})
		}},
		{"escape", func(m *ipc.Manager) {
			m.Handle(ipc.Request{Op: "key", VK: ipc.VKEscape, Down: true, Hwnd: hwnd})
		}},
		{"blur", func(m *ipc.Manager) {
			m.Handle(ipc.Request{Op: "focus", Active: false, Hwnd: hwnd})
		}},
		{"set_mode", func(m *ipc.Manager) {
			m.Handle(ipc.Request{Op: "set_mode", Mode: "zh"})
		}},
		{"reset", func(m *ipc.Manager) {
			m.Handle(ipc.Request{Op: "reset", Hwnd: hwnd})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr := newTestManager(t, nil)
			typePinyin(mgr, "pingmu", hwnd)
			if r := mgr.Handle(spaceKey()); r.Commit != "屏幕" {
				t.Fatalf("setup commit: %+v", r)
			}
			tc.run(mgr)
			r := typePinyin(mgr, "xianshi", hwnd)
			if len(r.Candidates) == 0 || r.Candidates[0] == "显示" {
				t.Fatalf("context leaked after %s: %+v", tc.name, r)
			}
		})
	}
}

func TestMouseSelectionClearsContext(t *testing.T) {
	const hwnd = 0x4300
	mgr := newTestManager(t, nil)
	typePinyin(mgr, "pingmu", hwnd)
	commit, _ := mgr.SelectCandidate(0)
	if commit != "屏幕" {
		t.Fatalf("mouse commit = %q, want 屏幕", commit)
	}
	r := typePinyin(mgr, "xianshi", hwnd)
	if len(r.Candidates) == 0 || r.Candidates[0] == "显示" {
		t.Fatalf("mouse selection should clear context, got %+v", r)
	}
}

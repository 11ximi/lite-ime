package ipc_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/ipc"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func TestClickCommitIsolation(t *testing.T) {
	mgr := newTestManager(t, nil)
	click := func() {
		mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 1})
		typePinyin(mgr, "nihao", 1)
		if value, routed := mgr.SelectCandidate(0); !routed || value != "你好" {
			t.Fatalf("click = %q, routed=%v", value, routed)
		}
	}
	click()
	for _, hwnd := range []uint64{0, 2} {
		if r := mgr.Handle(ipc.Request{Op: "poll_commit", Hwnd: hwnd}); r.Commit != "" || r.OK {
			t.Fatalf("non-owner poll: %+v", r)
		}
	}
	if r := mgr.Handle(ipc.Request{Op: "poll_commit", Hwnd: 1}); r.Commit != "你好" {
		t.Fatalf("owner poll: %+v", r)
	}
	for _, focus := range []ipc.Request{
		{Op: "focus", Active: true, Hwnd: 2},
		{Op: "focus", Active: true, Password: true, Hwnd: 1},
		{Op: "focus", Active: true, Password: true, Hwnd: 2},
		{Op: "focus", Active: false, Hwnd: 1},
		{Op: "reset", Hwnd: 1},
	} {
		click()
		mgr.Handle(focus)
		r := typePinyin(mgr, "a", focus.Hwnd)
		if r.Commit != "" || (focus.Password && (r.Eat || r.Preedit != "")) {
			t.Fatalf("focus %+v leaked %+v", focus, r)
		}
		mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 1})
		if r := mgr.Handle(ipc.Request{Op: "poll_commit", Hwnd: 1}); r.Commit != "" {
			t.Fatalf("stale poll: %+v", r)
		}
		mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKEscape, Down: true, Hwnd: 1})
	}
	click()
	if r := typePinyin(mgr, "a", 2); r.Commit != "" || r.Preedit != "a" {
		t.Fatalf("implicit switch: %+v", r)
	}
}

func TestPipeRetryOnlyReplaysLastResponse(t *testing.T) {
	mgr := newTestManager(t, nil)
	key := ipc.Request{Op: "key", RequestID: "a1", Hwnd: 1, VK: 'N', Char: "n", Down: true}
	mgr.Handle(key)
	key.Retry = true
	if got := mgr.Handle(key); got.Preedit != "n" || !got.Eat {
		t.Fatal(got)
	}
	key.RequestID, key.Retry, key.Char, key.VK = "a2", false, "i", 'I'
	if got := mgr.Handle(key); got.Preedit != "ni" {
		t.Fatal(got)
	}
	sel := ipc.Request{Op: "select", RequestID: "a3", Hwnd: 1}
	if got := mgr.Handle(sel); got.Commit != "你" {
		t.Fatal(got)
	}
	sel.Retry = true
	if got := mgr.Handle(sel); got.Commit != "你" {
		t.Fatal(got)
	}
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 2})
	if got := mgr.Handle(sel); got.OK || got.Commit != "" {
		t.Fatal(got)
	}
	toggle := ipc.Request{Op: "toggle_mode", Hwnd: 2, RequestID: "b1"}
	mgr.Handle(toggle)
	toggle.Retry = true
	if got := mgr.Handle(toggle); got.Mode != "en" {
		t.Fatal(got)
	}
	if got := ipc.NewManager(nil, nil).Handle(toggle); got.OK {
		t.Fatal("unknown retry after restart")
	}
}

func TestFlushSavesBeforeDebounce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dict.json")
	ud, err := userdict.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(loadTestModel(t), engine.DefaultOptions())
	e.SetUserDict(ud)
	mgr := ipc.NewManager(e, ud)
	typePinyin(mgr, "shijian", 1)
	mgr.Handle(ipc.Request{Op: "select", Slot: 1, Hwnd: 1})
	mgr.Flush()
	reloaded, err := userdict.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.LookupByPinyin("shi'jian")
	if len(got) != 1 || got[0].Text != "事件" || got[0].Count != 1 {
		t.Fatal(got)
	}
}

func TestUserDictDelayedSaveRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dict.json")
	ud, err := userdict.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// A directory at the destination forces the first atomic rename to fail, even as root.
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	e := engine.New(loadTestModel(t), engine.DefaultOptions())
	e.SetUserDict(ud)
	mgr := ipc.NewManager(e, ud)
	defer mgr.Flush()
	typePinyin(mgr, "shijian", 1)
	mgr.Handle(ipc.Request{Op: "select", Slot: 1, Hwnd: 1})
	time.Sleep(1800 * time.Millisecond)
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			reloaded, err := userdict.Open(path)
			if err != nil || reloaded.Size() == 0 {
				t.Fatalf("reopen failed: %v", err)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("save did not retry without a new key")
}

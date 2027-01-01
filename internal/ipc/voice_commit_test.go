package ipc_test

import (
	"testing"
	"time"

	"github.com/11ximi/lite-ime/internal/ipc"
)

// CommitExternal routes externally produced text (e.g. voice transcripts) through
// the same pendingCommit / poll_commit path used by candidate-window clicks.
func TestCommitExternalRoutesToActiveHost(t *testing.T) {
	mgr := ipc.NewManager(nil, nil)

	if mgr.CommitExternal("你好") {
		t.Fatal("must not queue without a focused host")
	}
	if mgr.CommitExternal("") {
		t.Fatal("empty text must be ignored")
	}

	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x2468})
	notified := make(chan uint64, 4)
	mgr.OnNotifyHost = func(hwnd uint64) { notified <- hwnd }

	if !mgr.CommitExternal("你好") {
		t.Fatal("expected commit to be routed")
	}
	select {
	case h := <-notified:
		if h != 0x2468 {
			t.Fatalf("notified hwnd = %x, want 2468", h)
		}
	case <-time.After(time.Second):
		t.Fatal("host window was not woken")
	}
	polled := mgr.Handle(ipc.Request{Op: "poll_commit", Hwnd: 0x2468})
	if polled.Commit != "你好" {
		t.Fatalf("commit = %q, want 你好", polled.Commit)
	}
	if again := mgr.Handle(ipc.Request{Op: "poll_commit", Hwnd: 0x2468}); again.Commit != "" {
		t.Fatalf("commit delivered twice: %q", again.Commit)
	}
}

func TestCommitExternalSuppressedInPasswordField(t *testing.T) {
	mgr := ipc.NewManager(nil, nil)
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x99, Password: true})
	if mgr.CommitExternal("secret") {
		t.Fatal("password field must not receive external commits")
	}
	if r := mgr.Handle(ipc.Request{Op: "poll_commit", Hwnd: 0x99}); r.Commit != "" {
		t.Fatalf("unexpected commit in password field: %q", r.Commit)
	}
}

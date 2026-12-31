package ipc_test

import (
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/ipc"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func TestCommitIntentAndRepetition(t *testing.T) {
	e := engine.New(loadTestModel(t), engine.DefaultOptions())
	u, _ := userdict.Open("")
	e.SetUserDict(u)
	mgr := ipc.NewManager(e, u)
	defer mgr.Flush()
	key := func(vk uint32, ch string) ipc.Response {
		return mgr.Handle(ipc.Request{Op: "key", Hwnd: 1, Down: true, VK: vk, Char: ch})
	}
	for _, k := range []uint32{ipc.VKSpace, ipc.VKEscape, '!'} {
		typePinyin(mgr, "shijian", 1)
		if k == '!' {
			key(k, "!")
		} else {
			key(k, "")
		}
	}
	if u.Size() != 0 {
		t.Fatal("default, cancellation or punctuation created explicit preference")
	}
	typePinyin(mgr, "shijian", 1)
	if r := key('2', "2"); r.Commit != "事件" {
		t.Fatal(r)
	}
	typePinyin(mgr, "shijian", 1)
	key(ipc.VKDown, "")
	if r := key(ipc.VKSpace, ""); r.Commit != "事件" {
		t.Fatal(r)
	}
	for range 10 {
		typePinyin(mgr, "shijian", 1)
		if r := key(ipc.VKSpace, ""); r.Commit != "事件" {
			t.Fatal(r)
		}
	}
	matches := u.LookupByPinyin("shi'jian")
	if len(matches) != 1 || matches[0].Count != 2 {
		t.Fatalf("passive feedback amplified preference: %v", matches)
	}
	typePinyin(mgr, "shijian", 1)
	mgr.SelectCandidate(0)
	if got := u.LookupByPinyin("shi'jian"); len(got) != 1 || got[0].Count != 3 {
		t.Fatal(got)
	}
}

func TestRepeatedKeysAndBackspace(t *testing.T) {
	mgr := newTestManager(t, nil)
	for i := 0; i < 10; i++ {
		if r := typePinyin(mgr, "a", 1); !r.Eat || !r.ShowPopup {
			t.Fatalf("press %d: %+v", i, r)
		}
	}
	for i := 9; i >= 0; i-- {
		r := mgr.Handle(ipc.Request{Op: "key", Hwnd: 1, Down: true, VK: ipc.VKBack})
		if !r.Eat || r.ShowPopup != (i > 0) {
			t.Fatalf("backspace %d: %+v", i, r)
		}
	}
}

package ipc_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/ipc"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func loadTestModel(t *testing.T) *model.Model {
	t.Helper()
	if path := os.Getenv("LITE_IME_TEST_MODEL"); path != "" {
		m, err := model.LoadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, name := range []string{"lite-ime-v10.lm", "lite-ime-v9.lm", "lite-ime-v8.lm", "lite-ime-v6.lm", "lite-ime-v5.lm", "lite-ime-v4.lm", "lite-ime-v3.lm"} {
		p := filepath.Join("..", "..", "data", name)
		if _, err := os.Stat(p); err == nil {
			m, err := model.LoadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
	t.Skip("no trained model found")
	return nil
}

func TestIPCManagerKeyFlowAndShiftToggle(t *testing.T) {
	m := loadTestModel(t)
	ud, _ := userdict.Open("")
	eng := engine.New(m, engine.DefaultOptions())
	eng.SetUserDict(ud)
	mgr := ipc.NewManager(eng, ud)

	var lastSnap ipc.UISnapshot
	mgr.OnSnapshot = func(s ipc.UISnapshot) { lastSnap = s }

	// 1. Type "nihao" -> preedit visible, candidates contain 你好
	for _, c := range "nihao" {
		// Verify test_key says Eat=true without mutating state
		tr := mgr.Handle(ipc.Request{Op: "test_key", VK: uint32(c - 32), Char: string(c), Down: true})
		if !tr.Eat {
			t.Fatalf("test_key %q should eat", string(c))
		}
		r := mgr.Handle(ipc.Request{Op: "key", VK: uint32(c - 32), Char: string(c), Down: true, Rect: &ipc.Rect{X: 300, Y: 400, W: 2, H: 20}})
		if !r.Eat || !r.ShowPopup {
			t.Fatalf("key %q: unexpected resp %+v", string(c), r)
		}
	}
	if len(lastSnap.Candidates) == 0 || lastSnap.Candidates[0] != "你好" {
		t.Fatalf("expected 你好 as #1 candidate, got %+v", lastSnap.Candidates)
	}

	// 2. Press Space -> commits "你好" and hides popup
	r := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true})
	if !r.Eat || r.Commit != "你好" || r.ShowPopup {
		t.Fatalf("space commit: got %+v", r)
	}

	// 3. Ctrl+C must NEVER be eaten
	rCtrlC := mgr.Handle(ipc.Request{Op: "test_key", VK: 'C', Mods: ipc.ModCtrl, Down: true})
	if rCtrlC.Eat {
		t.Fatalf("Ctrl+C must not be eaten")
	}

	// 4. Shift keys themselves pass through untouched; the TSF shim owns the tap timing and
	// sends the toggle_mode op (zh -> en, emits "En" badge).
	if r := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKLShift, Down: true}); r.Eat || r.Mode != "zh" {
		t.Fatalf("Shift key down must pass through without toggling, got %+v", r)
	}
	if r := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKLShift, Down: false}); r.Eat || r.Mode != "zh" {
		t.Fatalf("Shift key up must pass through without toggling, got %+v", r)
	}
	rShift := mgr.Handle(ipc.Request{Op: "toggle_mode"})
	if rShift.Mode != "en" || rShift.ModeBadge != "En" {
		t.Fatalf("expected mode=en badge=En after toggle_mode, got %+v", rShift)
	}

	// 5. In en mode, 'a' passes through (Eat=false)
	rEn := mgr.Handle(ipc.Request{Op: "key", VK: 'A', Char: "a", Down: true})
	if rEn.Eat {
		t.Fatalf("English mode must not eat 'a'")
	}

	// 6. Password field suppresses Chinese even after switching back to zh
	mgr.SetMode("zh")
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Password: true})
	rPwd := mgr.Handle(ipc.Request{Op: "key", VK: 'A', Char: "a", Down: true})
	if rPwd.Eat {
		t.Fatalf("password field must never eat keys")
	}
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Password: false})

	// 7. Mouse-click commit wakes host HWND and queues poll_commit
	notified := make(chan uint64, 1)
	mgr.OnNotifyHost = func(hwnd uint64) { notified <- hwnd }
	mgr.Handle(ipc.Request{Op: "key", VK: 'C', Char: "c", Down: true, Hwnd: 0x1234})
	mgr.Handle(ipc.Request{Op: "key", VK: 'E', Char: "e", Down: true, Hwnd: 0x1234})
	mgr.Handle(ipc.Request{Op: "key", VK: 'S', Char: "s", Down: true, Hwnd: 0x1234})
	mgr.SelectCandidate(0) // clicks "测试"
	select {
	case h := <-notified:
		if h != 0x1234 {
			t.Fatalf("expected notify hwnd 0x1234, got %x", h)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for host commit notification")
	}
	polled := mgr.Handle(ipc.Request{Op: "poll_commit", Hwnd: 0x1234})
	if polled.Commit != "测试" {
		t.Fatalf("expected poll_commit='测试', got %+v", polled)
	}
}

func TestTSFPassthroughUppercaseAndShortcuts(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	mgr := ipc.NewManager(eng, nil)

	// Helper mimicking exact Windows TSF protocol: test_key first; key ONLY if test_key returns Eat=true.
	sendTSF := func(vk uint32, ch string, mods uint32) ipc.Response {
		tr := mgr.Handle(ipc.Request{Op: "test_key", VK: vk, Char: ch, Mods: mods, Down: true})
		if !tr.Eat {
			return tr
		}
		return mgr.Handle(ipc.Request{Op: "key", VK: vk, Char: ch, Mods: mods, Down: true})
	}

	// 1. Uppercase letter is a one-shot English passthrough (Shift+N); the next lowercase resumes Chinese.
	if r := sendTSF('G', "G", ipc.ModShift); r.Eat {
		t.Fatalf("expected 'G' passthrough, got Eat=true")
	}
	rI := sendTSF('I', "i", 0)
	if !rI.Eat || rI.Preedit != "i" {
		t.Fatalf("lowercase 'i' after uppercase 'G' must start Chinese composition, got %+v", rI)
	}
	sendTSF(ipc.VKEscape, "", 0)

	// 2. English words are typed in lowercase and chosen from candidates ("github" -> "GitHub").
	var lastSnap ipc.UISnapshot
	mgr.OnSnapshot = func(s ipc.UISnapshot) { lastSnap = s }
	for _, c := range "github" {
		if r := sendTSF(uint32(c-32), string(c), 0); !r.Eat {
			t.Fatalf("lowercase %q must compose, got %+v", string(c), r)
		}
	}
	if len(lastSnap.Candidates) == 0 || lastSnap.Candidates[0] != "GitHub" {
		t.Fatalf("expected GitHub as #1 candidate for 'github', got %+v", lastSnap.Candidates)
	}
	sendTSF(ipc.VKEscape, "", 0)

	// 3. Smart decimal point after digit passthrough: "3" (test_key only) followed by "." stays ASCII "."
	if r := sendTSF('3', "3", 0); r.Eat {
		t.Fatalf("expected digit '3' passthrough")
	}
	if r := sendTSF(ipc.VKOemPeriod, ".", 0); r.Eat {
		t.Fatalf("expected '.' after '3' to remain ASCII passthrough, got %+v", r)
	}

	// 4. Ctrl+Space toggles zh -> en -> zh
	r1 := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Char: " ", Mods: ipc.ModCtrl, Down: true})
	if !r1.Eat || r1.Mode != "en" {
		t.Fatalf("Ctrl+Space should toggle to en, got %+v", r1)
	}
	r2 := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Char: " ", Mods: ipc.ModCtrl, Down: true})
	if !r2.Eat || r2.Mode != "zh" {
		t.Fatalf("second Ctrl+Space should toggle back to zh, got %+v", r2)
	}

	// 5. Ctrl+. toggles Chinese/English punctuation
	rP1 := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKOemPeriod, Char: ".", Mods: ipc.ModCtrl, Down: true})
	if !rP1.Eat || rP1.ModeBadge != ".," {
		t.Fatalf("Ctrl+. should switch to English punct, got %+v", rP1)
	}
	// Comma should now pass through as ASCII ','
	if r := sendTSF(ipc.VKOemComma, ",", 0); r.Eat {
		t.Fatalf("expected ',' passthrough when englishPunct=true, got %+v", r)
	}
	// Toggle back to Chinese punct
	rP2 := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKOemPeriod, Char: ".", Mods: ipc.ModCtrl, Down: true})
	if !rP2.Eat || rP2.ModeBadge != "。，" {
		t.Fatalf("second Ctrl+. should switch back to Chinese punct, got %+v", rP2)
	}
	if r := sendTSF(ipc.VKOemComma, ",", 0); !r.Eat || r.Commit != "，" {
		t.Fatalf("expected '，' when englishPunct=false, got %+v", r)
	}
}

func TestAllCapsThenLowercaseResumesChinese(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	mgr := ipc.NewManager(eng, nil)

	var lastSnap ipc.UISnapshot
	mgr.OnSnapshot = func(s ipc.UISnapshot) { lastSnap = s }

	send := func(vk uint32, ch string, mods uint32) ipc.Response {
		tr := mgr.Handle(ipc.Request{Op: "test_key", VK: vk, Char: ch, Mods: mods, Down: true})
		if !tr.Eat {
			return tr
		}
		return mgr.Handle(ipc.Request{Op: "key", VK: vk, Char: ch, Mods: mods, Down: true})
	}

	// Hold Shift and type an all-caps word "NIHAO": each key passes through as English.
	for _, c := range "NIHAO" {
		if r := send(uint32(c), string(c), ipc.ModShift); r.Eat {
			t.Fatalf("all-caps %q must pass through, got Eat=true", string(c))
		}
	}

	// Release Shift and type pinyin: lowercase must resume Chinese composition, not stay English.
	for i, c := range "nihao" {
		r := send(uint32(c-32), string(c), 0)
		if !r.Eat {
			t.Fatalf("lowercase %q after all-caps word must resume Chinese composition, got %+v", string(c), r)
		}
		if i == len("nihao")-1 {
			if len(lastSnap.Candidates) == 0 || lastSnap.Candidates[0] != "你好" {
				t.Fatalf("expected 你好 as #1 candidate, got %+v", lastSnap.Candidates)
			}
		}
	}
}

func TestCrossAppFocusRaceIsolation(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	mgr := ipc.NewManager(eng, nil)

	var lastSnap ipc.UISnapshot
	mgr.OnSnapshot = func(s ipc.UISnapshot) { lastSnap = s }

	// App A (Notepad) focuses and switches to English
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x1000, App: "Notepad.exe"})
	mgr.Handle(ipc.Request{Op: "toggle_mode"}) // Notepad -> en

	// User Alt+Tabs to App B (Chrome) which defaults to zh (or switches to zh) and types "ces"
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x2000, App: "chrome.exe"})
	mgr.Handle(ipc.Request{Op: "set_mode", Mode: "zh"})
	for _, c := range "ces" {
		mgr.Handle(ipc.Request{Op: "key", VK: uint32(c - 32), Char: string(c), Down: true, Hwnd: 0x2000, App: "chrome.exe"})
	}
	if !lastSnap.Visible || lastSnap.Preedit != "ce s" {
		t.Fatalf("expected chrome preedit 'ce s', got %+v", lastSnap)
	}

	// Delayed blur from App A arrives late -> MUST NOT wipe App B's active composition or popup!
	mgr.Handle(ipc.Request{Op: "focus", Active: false, Hwnd: 0x1000, App: "Notepad.exe"})
	if !lastSnap.Visible || lastSnap.Preedit != "ce s" {
		t.Fatalf("delayed blur from App A clobbered App B: %+v", lastSnap)
	}

	// Delayed reset from App A (e.g. background Deactivate) MUST NOT wipe App B's composition either!
	mgr.Handle(ipc.Request{Op: "reset", Hwnd: 0x1000})
	if !lastSnap.Visible || lastSnap.Preedit != "ce s" {
		t.Fatalf("stale reset from App A clobbered App B: %+v", lastSnap)
	}

	// User switches directly to App A (even if OnSetFocus was skipped, first key claims focus & restores 'en'!)
	rA := mgr.Handle(ipc.Request{Op: "test_key", VK: 'A', Char: "a", Down: true, Hwnd: 0x1000, App: "Notepad.exe"})
	if rA.Eat || rA.Mode != "en" {
		t.Fatalf("expected implicit focus switch to Notepad to restore 'en' mode, got %+v", rA)
	}
}

func TestUnixSocketRoundtrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test runs on non-Windows")
	}
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	mgr := ipc.NewManager(eng, nil)

	sockPath := filepath.Join(t.TempDir(), "ime.sock")
	srv := ipc.NewServer(sockPath, mgr)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()

	// Wait for socket to appear
	var conn net.Conn
	var err error
	for i := 0; i < 40; i++ {
		conn, err = net.Dial("unix", sockPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial unix socket: %v", err)
	}
	defer conn.Close()

	enc := json.NewEncoder(conn)
	sc := bufio.NewScanner(conn)

	_ = enc.Encode(ipc.Request{Op: "ping"})
	if !sc.Scan() {
		t.Fatalf("no ping response")
	}
	var resp ipc.Response
	if err := json.Unmarshal(sc.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("bad ping resp: %+v err=%v", resp, err)
	}
}

func TestInProcUIHighZBIDFlow(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	mgr := ipc.NewManager(eng, nil)
	mgr.SetPopupAppearance(17, "dark")
	mgr.SetVertical(true)

	var lastSnap ipc.UISnapshot
	mgr.OnSnapshot = func(s ipc.UISnapshot) { lastSnap = s }

	// High-ZBID host (e.g. SearchHost.exe) claims focus with InProcUI=true
	mgr.Handle(ipc.Request{Op: "focus", Active: true, InProcUI: true, Hwnd: 0x3000, App: "SearchHost.exe"})

	var r ipc.Response
	for _, c := range "nihao" {
		r = mgr.Handle(ipc.Request{Op: "key", VK: uint32(c - 32), Char: string(c), Down: true, InProcUI: true, Hwnd: 0x3000, App: "SearchHost.exe"})
	}
	if !r.ShowPopup || len(r.Candidates) == 0 || r.Candidates[0] != "你好" {
		t.Fatalf("expected candidates in response for in-proc UI, got %+v", r)
	}
	if !r.Vertical || r.FontPx != 17 || r.Theme != "dark" {
		t.Fatalf("expected appearance metadata in response, got %+v", r)
	}
	if lastSnap.Visible {
		t.Fatalf("expected desktop popup snapshot to be suppressed while InProcUI=true, got %+v", lastSnap)
	}

	// Page next/prev via in-proc UI click
	if r.TotalPages > 1 {
		rNext := mgr.Handle(ipc.Request{Op: "page", Delta: 1})
		if rNext.Page != 1 {
			t.Fatalf("expected page=1 after delta=+1, got %+v", rNext)
		}
		rPrev := mgr.Handle(ipc.Request{Op: "page", Delta: -1})
		if rPrev.Page != 0 {
			t.Fatalf("expected page=0 after delta=-1, got %+v", rPrev)
		}
	}

	// Select slot 0 via in-proc UI click
	rSel := mgr.Handle(ipc.Request{Op: "select", Slot: 0})
	if rSel.Commit != "你好" || rSel.ShowPopup {
		t.Fatalf("expected commit='你好' and hidden popup after select, got %+v", rSel)
	}
}

func TestSpaceCommitStartsIndependentComposition(t *testing.T) {
	const hwnd = 0x4000
	mgr := newTestManager(t, nil)
	space := ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true, Hwnd: hwnd}
	// Replay consecutive Space commits without inspecting or choosing a candidate.
	for _, tc := range []struct{ prefix, text, input, want string }{
		{"wo", "我", "fangan", "方案"},
		{"wojide", "我记得", "w", "我"},
		{"wojuede", "我觉得", "ni", "你"},
		{"wojuede", "我觉得", "ba", "吧"},
		{"wojuede", "我觉得", "shi", "是"},
		{"weishenme", "为什么", "shi", "是"},
		{"xitongshurufa", "系统输入法", "zh", "这"},
		{"jintiantianqi", "今天天气", "youyi", "友谊"},
		{"jintiantianqi", "今天天气", "youxian", "优先"},
	} {
		t.Run(tc.text+"/"+tc.input, func(t *testing.T) {
			typePinyin(mgr, tc.prefix, hwnd)
			if r := mgr.Handle(space); r.Commit != tc.text || r.ShowPopup {
				t.Fatalf("Space after %s: want %s, got %+v", tc.prefix, tc.text, r)
			}
			typePinyin(mgr, tc.input, hwnd)
			if r := mgr.Handle(space); r.Commit != tc.want || r.ShowPopup {
				t.Fatalf("Space after %s + %s: want %s, got %+v", tc.text, tc.input, tc.want, r)
			}
		})
	}
}

func TestCandidateOrderIndependentOfCommittedWords(t *testing.T) {
	const hwnd = 0x4000
	mgr := newTestManager(t, nil)
	cold := typePinyin(mgr, "fangan", hwnd).AllCandidates
	if len(cold) == 0 || cold[0] != "方案" {
		t.Fatalf("expected 方案 first, got %v", cold)
	}
	mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKEscape, Down: true, Hwnd: hwnd})
	for _, action := range []string{"selection", "punctuation", "focus", "backspace"} {
		typePinyin(mgr, "wo", hwnd)
		if r := mgr.Handle(ipc.Request{Op: "select", Slot: 0, Hwnd: hwnd}); r.Commit != "我" {
			t.Fatalf("expected commit 我, got %+v", r)
		}
		switch action {
		case "punctuation":
			mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKOemPeriod, Char: ".", Down: true, Hwnd: hwnd})
		case "focus":
			mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x5000, App: "other.exe"})
		case "backspace":
			typePinyin(mgr, "ma", hwnd)
			if r := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true, Hwnd: hwnd}); r.Commit != "吗" {
				t.Fatalf("expected commit 吗, got %+v", r)
			}
			mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKBack, Down: true, Hwnd: hwnd})
		}
		if got := typePinyin(mgr, "fangan", hwnd).AllCandidates; !slices.Equal(got, cold) {
			t.Fatalf("after %s: got %v, want %v", action, got, cold)
		}
		mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKEscape, Down: true, Hwnd: hwnd})
	}
}

func TestSelectedPrefixExpiresOnSpaceOrEscape(t *testing.T) {
	const hwnd = 0x4000
	mgr := newTestManager(t, nil)
	for _, vk := range []uint32{ipc.VKSpace, ipc.VKEscape} {
		r := typePinyin(mgr, "wofangan", hwnd)
		for r.Page+1 < r.TotalPages && !slices.Contains(r.Candidates, "我") {
			r = mgr.Handle(ipc.Request{Op: "page", Delta: 1, Hwnd: hwnd})
		}
		slot := slices.Index(r.Candidates, "我")
		if slot < 0 {
			t.Fatal("missing partial prefix 我")
		}
		r = mgr.Handle(ipc.Request{Op: "select", Slot: slot, Hwnd: hwnd})
		if r.Commit != "" || len(r.Candidates) == 0 || r.Candidates[0] != "反感" {
			t.Fatalf("within the same composition, want 反感 after 我, got %+v", r)
		}
		r = mgr.Handle(ipc.Request{Op: "key", VK: vk, Down: true, Hwnd: hwnd})
		if r.ShowPopup || (vk == ipc.VKSpace && r.Commit != "我反感") || (vk == ipc.VKEscape && r.Commit != "") {
			t.Fatalf("unexpected response for key %d: %+v", vk, r)
		}
		typePinyin(mgr, "fangan", hwnd)
		if r := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true, Hwnd: hwnd}); r.Commit != "方案" {
			t.Fatalf("prefix leaked after key %d: %+v", vk, r)
		}
	}
}

func TestInCompositionPartialSelectionAndBackspaceUndo(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	mgr := ipc.NewManager(eng, nil)

	typeStr := func(s string) ipc.Response {
		var r ipc.Response
		for _, c := range s {
			r = mgr.Handle(ipc.Request{Op: "key", VK: uint32(c - 32), Char: string(c), Down: true, Hwnd: 0x6000})
		}
		return r
	}

	// Type "jintiankaihui" and find partial prefix candidate ("今天") across pages
	r := typeStr("jintiankaihui")
	prefixSlot := -1
	for p := 0; p < r.TotalPages && prefixSlot < 0; p++ {
		for i, c := range r.Candidates {
			if c == "今天" {
				prefixSlot = i
				break
			}
		}
		if prefixSlot < 0 {
			r = mgr.Handle(ipc.Request{Op: "page", Delta: 1, Hwnd: 0x6000})
		}
	}
	if prefixSlot < 0 {
		t.Fatalf("expected partial prefix '今天' in candidates for 'jintiankaihui'")
	}

	// 1. Selecting partial prefix MUST keep composition open (Commit == ""), showing "今天 kai hui" in preedit!
	rPart := mgr.Handle(ipc.Request{Op: "select", Slot: prefixSlot, Hwnd: 0x6000})
	if rPart.Commit != "" || !rPart.ShowPopup || rPart.Preedit != "今天 kai hui" {
		t.Fatalf("partial select: want Commit='', ShowPopup=true, Preedit='今天 kai hui', got %+v", rPart)
	}

	// 2. Backspace 6 times deletes "kaihui", leaving "今天" still inside composition
	var rEmptyRem ipc.Response
	for i := 0; i < 6; i++ {
		rEmptyRem = mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKBack, Down: true, Hwnd: 0x6000})
	}
	if !rEmptyRem.ShowPopup || rEmptyRem.Preedit != "今天" {
		t.Fatalf("after deleting remaining pinyin, want Preedit='今天', got %+v", rEmptyRem)
	}

	// 3. One more Backspace undoes partial selection "今天" back to editable "jin tian"!
	rUndo := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKBack, Down: true, Hwnd: 0x6000})
	if !rUndo.ShowPopup || rUndo.Preedit != "jin tian" {
		t.Fatalf("after Backspace undo of partial selection, want Preedit='jin tian', got %+v", rUndo)
	}

	// 4. Re-type "kaihui", select "今天" again, then press Space to atomically commit "今天开会"!
	r2 := typeStr("kaihui")
	slot2 := -1
	for p := 0; p < r2.TotalPages && slot2 < 0; p++ {
		for i, c := range r2.Candidates {
			if c == "今天" {
				slot2 = i
				break
			}
		}
		if slot2 < 0 {
			r2 = mgr.Handle(ipc.Request{Op: "page", Delta: 1, Hwnd: 0x6000})
		}
	}
	if slot2 < 0 {
		t.Fatalf("expected '今天' again after undo")
	}
	mgr.Handle(ipc.Request{Op: "select", Slot: slot2, Hwnd: 0x6000})
	rFinal := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true, Hwnd: 0x6000})
	if rFinal.Commit != "今天开会" || rFinal.ShowPopup {
		t.Fatalf("expected atomic final commit '今天开会' and ShowPopup=false, got %+v", rFinal)
	}
}

func newTestManager(t *testing.T, tweak func(*engine.Options)) *ipc.Manager {
	t.Helper()
	m := loadTestModel(t)
	opts := engine.DefaultOptions()
	if tweak != nil {
		tweak(&opts)
	}
	eng := engine.New(m, opts)
	return ipc.NewManager(eng, nil)
}

func typePinyin(mgr *ipc.Manager, s string, hwnd uint64) ipc.Response {
	var r ipc.Response
	for _, c := range s {
		r = mgr.Handle(ipc.Request{Op: "key", VK: uint32(c - 32), Char: string(c), Down: true, Hwnd: hwnd})
	}
	return r
}

// P0-1: every key while composing must be fully handled by the daemon; unhandled keys must not
// leave TSF/daemon in a half-cancelled composition.
func TestComposingUnhandledKeysKeepStateConsistent(t *testing.T) {
	mgr := newTestManager(t, nil)

	// '/' while composing commits highlighted candidate + '/' in correct order (no insertion before commit).
	r := typePinyin(mgr, "nihao", 0x100)
	if r.Preedit == "" || !r.ShowPopup {
		t.Fatalf("expected active composition, got %+v", r)
	}
	rSlash := mgr.Handle(ipc.Request{Op: "key", VK: '/', Char: "/", Down: true, Hwnd: 0x100})
	if !rSlash.Eat || rSlash.ShowPopup || rSlash.Commit == "" {
		t.Fatalf("'/' while composing must commit candidate + '/', got %+v", rSlash)
	}
	if rSlash.Commit[len(rSlash.Commit)-1] != '/' || rSlash.Commit == "/" {
		t.Fatalf("'/' commit order wrong: %q", rSlash.Commit)
	}
	// Daemon must be idle now: Space should pass through, not try to commit a phantom composition.
	rSpace := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Char: " ", Down: true, Hwnd: 0x100})
	if rSpace.Eat || rSpace.ShowPopup {
		t.Fatalf("space after composition ended must pass through, got %+v", rSpace)
	}

	// Tab / Delete / Home / End / Ctrl+Z while composing must keep preedit intact and consume the key.
	r = typePinyin(mgr, "nihao", 0x100)
	preedit := r.Preedit
	keys := []ipc.Request{
		{Op: "key", VK: ipc.VKTab, Down: true, Hwnd: 0x100},
		{Op: "key", VK: ipc.VKDelete, Down: true, Hwnd: 0x100},
		{Op: "key", VK: ipc.VKHome, Down: true, Hwnd: 0x100},
		{Op: "key", VK: ipc.VKEnd, Down: true, Hwnd: 0x100},
		{Op: "key", VK: 'Z', Mods: ipc.ModCtrl, Down: true, Hwnd: 0x100},
	}
	for _, k := range keys {
		rk := mgr.Handle(k)
		if !rk.Eat {
			t.Fatalf("VK=0x%X while composing must be consumed, got %+v", k.VK, rk)
		}
		if !rk.ShowPopup || rk.Preedit != preedit {
			t.Fatalf("VK=0x%X corrupted composition: want preedit %q, got %+v", k.VK, preedit, rk)
		}
	}
	rCommit := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true, Hwnd: 0x100})
	if !rCommit.Eat || rCommit.Commit == "" || rCommit.ShowPopup {
		t.Fatalf("composition should still commit after navigation keys, got %+v", rCommit)
	}
}

// P0-2: page keys only page when the target page exists; otherwise punctuation must commit.
func TestPagingKeysFallBackToPunctuation(t *testing.T) {
	mgr := newTestManager(t, nil)
	r := typePinyin(mgr, "nihao", 0x200)
	if r.TotalPages < 2 {
		t.Fatalf("expected multiple pages for nihao, got %+v", r)
	}

	// First page ',' has no previous page -> commit candidate + '，'
	rComma := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKOemComma, Char: ",", Down: true, Hwnd: 0x200})
	if !rComma.Eat || rComma.Commit == "" || rComma.Commit[len(rComma.Commit)-3:] != "，" {
		t.Fatalf("',' on first page must commit candidate + '，', got %+v", rComma)
	}

	// First page '.' has a next page -> page to 1.
	r = typePinyin(mgr, "nihao", 0x200)
	rDot := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKOemPeriod, Char: ".", Down: true, Hwnd: 0x200})
	if !rDot.Eat || rDot.Page != 1 || rDot.Preedit == "" {
		t.Fatalf("'.' on first page should page next, got %+v", rDot)
	}

	// Navigate to last page: '.' must commit candidate + '。'.
	rLast := mgr.Handle(ipc.Request{Op: "page", Delta: 100})
	if rLast.Page != rLast.TotalPages-1 {
		t.Fatalf("expected last page, got %+v", rLast)
	}
	rLastDot := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKOemPeriod, Char: ".", Down: true, Hwnd: 0x200})
	if !rLastDot.Eat || rLastDot.Commit == "" || rLastDot.Commit[len(rLastDot.Commit)-3:] != "。" {
		t.Fatalf("'.' on last page must commit candidate + '。', got %+v", rLastDot)
	}

	// Single-page composition: ', . [ ]' all produce punctuation instead of being swallowed.
	single := newTestManager(t, func(o *engine.Options) { o.MaxCandidates = 5 })
	cases := []struct {
		ch   string
		vk   uint32
		want string
	}{
		{",", ipc.VKOemComma, "，"},
		{".", ipc.VKOemPeriod, "。"},
		{"[", '[', "【"},
		{"]", ']', "】"},
	}
	for _, tc := range cases {
		rr := typePinyin(single, "nihao", 0x201)
		if rr.TotalPages != 1 {
			t.Fatalf("expected single page, got %+v", rr)
		}
		resp := single.Handle(ipc.Request{Op: "key", VK: tc.vk, Char: tc.ch, Down: true, Hwnd: 0x201})
		if !resp.Eat || resp.Commit == "" {
			t.Fatalf("%q on single page must commit punctuation, got %+v", tc.ch, resp)
		}
		if len(resp.Commit) < len(tc.want) || resp.Commit[len(resp.Commit)-len(tc.want):] != tc.want {
			t.Fatalf("%q commit want suffix %q, got %q", tc.ch, tc.want, resp.Commit)
		}
	}
}

// P0-3: out-of-range digit slots on a short last page must not vanish silently.
func TestDigitOutOfRangeOnLastPageCommits(t *testing.T) {
	mgr := newTestManager(t, func(o *engine.Options) { o.MaxCandidates = 10 })
	mgr.SetPageSize(9)
	r := typePinyin(mgr, "nihao", 0x300)
	if r.TotalPages < 2 {
		t.Fatalf("expected 2 pages with MaxCandidates=10 pageSize=9, got %+v", r)
	}
	r = mgr.Handle(ipc.Request{Op: "page", Delta: 100})
	if len(r.Candidates) >= 9 {
		t.Fatalf("expected short last page, got %d candidates", len(r.Candidates))
	}
	digit := byte('0' + len(r.Candidates) + 1)
	rr := mgr.Handle(ipc.Request{Op: "key", VK: uint32(digit), Char: string(digit), Down: true, Hwnd: 0x300})
	if !rr.Eat || rr.Commit == "" {
		t.Fatalf("out-of-range digit %q must commit, got %+v", string(digit), rr)
	}
	if rr.Commit[len(rr.Commit)-1] != digit {
		t.Fatalf("out-of-range digit commit should end with %q, got %q", string(digit), rr.Commit)
	}
}

// P0-4: external SetMode notifies the active host and stays in sync with per-app mode memory.
func TestSetModeNotifiesHostAndSyncsAppModes(t *testing.T) {
	mgr := newTestManager(t, nil)
	notified := make(chan uint64, 8)
	mgr.OnNotifyHost = func(hwnd uint64) { notified <- hwnd }

	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x7000, App: "Notepad.exe"})
	if r := mgr.Handle(ipc.Request{Op: "toggle_mode"}); r.Mode != "en" {
		t.Fatalf("expected en after toggle, got %+v", r)
	}
	mgr.SetMode("zh")
	select {
	case h := <-notified:
		if h != 0x7000 {
			t.Fatalf("expected notify hwnd 0x7000, got 0x%X", h)
		}
	case <-time.After(time.Second):
		t.Fatalf("SetMode did not notify active host")
	}
	st := mgr.Handle(ipc.Request{Op: "state"})
	if st.Mode != "zh" {
		t.Fatalf("state mode want zh, got %+v", st)
	}
	if st.PageSize != 5 {
		t.Fatalf("state page_size want 5, got %d", st.PageSize)
	}
	// Switching away and back must restore the externally changed mode (zh), not the stale en.
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x7001, App: "chrome.exe"})
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x7000, App: "Notepad.exe"})
	st2 := mgr.Handle(ipc.Request{Op: "state"})
	if st2.Mode != "zh" {
		t.Fatalf("app-aware mode not updated by SetMode, got %+v", st2)
	}
}

// P1-7: partial selection notifies host + refreshes preedit; pending click commits merge before next key.
func TestPartialSelectionNotifyAndPendingCommitOrder(t *testing.T) {
	mgr := newTestManager(t, nil)
	notified := make(chan uint64, 8)
	mgr.OnNotifyHost = func(hwnd uint64) { notified <- hwnd }
	mgr.Handle(ipc.Request{Op: "focus", Active: true, Hwnd: 0x8000, App: "notepad.exe"})

	r := typePinyin(mgr, "jintiankaihui", 0x8000)
	slot := -1
	for p := 0; p < r.TotalPages && slot < 0; p++ {
		for i, c := range r.Candidates {
			if c == "今天" {
				slot = i
				break
			}
		}
		if slot < 0 {
			r = mgr.Handle(ipc.Request{Op: "page", Delta: 1, Hwnd: 0x8000})
		}
	}
	if slot < 0 {
		t.Fatalf("expected partial candidate 今天")
	}
	commit, routed := mgr.SelectCandidate(slot)
	if commit != "" || routed {
		t.Fatalf("partial click should not commit/rout, got commit=%q routed=%v", commit, routed)
	}
	select {
	case h := <-notified:
		if h != 0x8000 {
			t.Fatalf("expected notify 0x8000, got 0x%X", h)
		}
	case <-time.After(time.Second):
		t.Fatalf("partial selection did not notify host")
	}
	st := mgr.Handle(ipc.Request{Op: "state"})
	if st.Preedit != "今天 kai hui" || !st.ShowPopup || len(st.AllCandidates) == 0 {
		t.Fatalf("state after partial selection wrong: %+v", st)
	}

	// Finish / reset, then click a full candidate and immediately keep typing without polling.
	mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKEscape, Down: true, Hwnd: 0x8000})
	typePinyin(mgr, "nihao", 0x8000)
	commit2, _ := mgr.SelectCandidate(0)
	if commit2 != "你好" {
		t.Fatalf("expected click commit 你好, got %q", commit2)
	}
	rKey := mgr.Handle(ipc.Request{Op: "key", VK: 'A', Char: "a", Down: true, Hwnd: 0x8000})
	if rKey.Commit != "你好" || rKey.Preedit != "a" {
		t.Fatalf("pending click commit must merge before next key: got %+v", rKey)
	}
}

// Secondary: idle Enter resets lastRune so smart punctuation reverts to Chinese full-width.
func TestIdleEnterResetsLastRune(t *testing.T) {
	mgr := newTestManager(t, nil)
	rA := mgr.Handle(ipc.Request{Op: "key", VK: 'A', Char: "A", Down: true})
	if rA.Eat {
		t.Fatalf("uppercase A should pass through")
	}
	mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKReturn, Down: true})
	rDot := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKOemPeriod, Char: ".", Down: true})
	if !rDot.Eat || rDot.Commit != "。" {
		t.Fatalf("expected '。' after idle Enter, got %+v", rDot)
	}
}

// Long word-by-word typing: after committing "我" then "记得", typing the next word's first
// initial "w" must not let a sparse corpus trigram ("我记得王...") promote 王 ahead of 我.
func TestSingleInitialContextDoesNotHijackCommonChar(t *testing.T) {
	mgr := newTestManager(t, nil)

	typePinyin(mgr, "wo", 0x900)
	if r := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true, Hwnd: 0x900}); r.Commit != "我" {
		t.Fatalf("expected commit 我, got %+v", r)
	}

	r := typePinyin(mgr, "jide", 0x900)
	found := false
	for p := 0; p < r.TotalPages && !found; p++ {
		for i, c := range r.Candidates {
			if c == "记得" {
				sel := mgr.Handle(ipc.Request{Op: "select", Slot: i, Hwnd: 0x900})
				if sel.Commit != "记得" {
					t.Fatalf("expected commit 记得, got %+v", sel)
				}
				found = true
				break
			}
		}
		if !found {
			r = mgr.Handle(ipc.Request{Op: "page", Delta: 1, Hwnd: 0x900})
		}
	}
	if !found {
		t.Fatalf("candidate 记得 not found")
	}

	rw := typePinyin(mgr, "w", 0x900)
	if len(rw.Candidates) == 0 {
		t.Fatalf("no candidates for w")
	}
	if rw.Candidates[0] != "我" {
		t.Fatalf("after 我记得, single initial 'w' should rank 我 first, got %v", rw.Candidates)
	}
	if r := mgr.Handle(ipc.Request{Op: "key", VK: ipc.VKSpace, Down: true, Hwnd: 0x900}); r.Commit != "我" {
		t.Fatalf("expected Space to commit 我, got %+v", r)
	}
}

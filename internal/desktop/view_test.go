package desktop

import (
	"testing"

	"github.com/11ximi/lite-ui/trayui"
	"github.com/egoist/mygo/ui"

	"github.com/11ximi/lite-ime/internal/i18n"
	"github.com/11ximi/lite-ime/internal/ipc"
	"github.com/11ximi/lite-ime/internal/settings"
	"github.com/11ximi/lite-ime/internal/shuangpin"
)

func TestCandidateViewHeadless(t *testing.T) {
	ui.TakeTurn(t)
	st := NewState()
	clickedSlot := -1
	st.OnSelectCandidate = func(slot int) { clickedSlot = slot }

	tt := ui.NewTester(func() { CandidateView(st) }, 560, 72)
	st.ApplySnapshot(ipc.UISnapshot{
		Visible:    true,
		Preedit:    "jin tian tian qi",
		Candidates: []string{"今天天气", "金田天气", "今天天晴"},
		FromUser:   []bool{true, false, false},
		Page:       0,
		TotalPages: 3,
		Highlight:  0,
		Mode:       "zh",
	})
	tt.Frame()

	if !tt.HasText("今天天气") || !tt.HasText("金田天气") {
		t.Fatalf("candidate texts missing, got: %v", tt.Texts())
	}
	if tt.HasText("今天天气·") {
		t.Fatalf("unexpected dot suffix on user candidate")
	}

	tt.Click("金田天气")
	if clickedSlot != 1 {
		t.Fatalf("expected clicked slot 1, got %d", clickedSlot)
	}

	tt.SetDark(true)
	st.LayoutIdx.Set(1)
	tt.Frame()
	if !tt.HasText("今天天气") {
		t.Fatalf("vertical candidate view missing text")
	}

	st.ApplySnapshot(ipc.UISnapshot{ModeBadge: "En"})
	tt.Frame()
	if !tt.HasText("En") {
		t.Fatalf("mode badge 'En' not rendered, got: %v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked signal reads = %v, want empty", u)
	}
	if w := tt.OwnedWrites(); len(w) != 0 {
		t.Errorf("forbidden owned writes = %v, want empty", w)
	}
	if se := tt.StaticEffects(); len(se) != 0 {
		t.Errorf("static effects = %v, want empty", se)
	}
}

func TestVoiceToastTracksMicReadiness(t *testing.T) {
	ui.TakeTurn(t)
	prev := i18n.Language()
	i18n.SetLanguage(i18n.Chinese)
	defer i18n.SetLanguage(prev)
	st := NewState()
	tt := ui.NewTester(func() { VoiceToastView(st) }, 420, 64)
	for _, step := range []struct{ kind, text string }{
		{"listening", i18n.T("Listening…")},
		{"busy", i18n.T("Recognizing…")},
		{"done", i18n.T("Done")},
		{"error", i18n.T("No text field focused")},
		{"", ""},
	} {
		st.VoiceToastKind.Set(step.kind)
		st.VoiceToastText.Set(step.text)
		tt.Frame()
		if step.text == "" && len(tt.Texts()) != 0 || step.text != "" && !tt.HasText(step.text) {
			t.Fatalf("toast state %q: %v", step.kind, tt.Texts())
		}
	}
}

func TestSettingsViewHeadless(t *testing.T) {
	ui.TakeTurn(t)
	i18n.SetLanguage(i18n.Chinese)
	st := NewState()
	st.Language.Set(i18n.Chinese)
	st.DisplayLang.Set(i18n.Chinese)
	st.ModelSummary.Set("v10 (63.4 MB)")
	st.UserWords.Set(12)

	var gotScheme shuangpin.SchemeName
	var gotLayout bool
	var gotPageSize int
	var gotLang string
	var gotCandidateTheme string
	cleared := false
	st.OnSchemeChange = func(sc shuangpin.SchemeName) { gotScheme = sc }
	st.OnLayoutChange = func(v bool) { gotLayout = v }
	st.OnPageSizeChange = func(n int) { gotPageSize = n }
	st.OnLanguageChange = func(code string) { gotLang = code }
	st.OnCandidateThemeChange = func(theme string) { gotCandidateTheme = theme }
	st.OnClearUserDict = func() { cleared = true }

	tt := ui.NewTester(func() { SettingsView(st) }, 740, 1000)
	tt.Frame()

	// Default page: Pinyin & Keys (input experience first).
	if !tt.HasText("Lite IME 设置") || !tt.HasText("搜索设置") || !tt.HasText("拼音与按键") || !tt.HasText("拼音与输入") || !tt.HasText("按键与习惯") {
		t.Fatalf("pinyin page missing expected sections, got: %v", tt.Texts())
	}
	if tt.HasText("快速试打与诊断") {
		t.Fatalf("removed debug/invalid controls still rendered")
	}
	tt.Click("小鹤双拼")
	if gotScheme != shuangpin.SchemeXiaohe {
		t.Fatalf("expected scheme xiaohe, got %q", gotScheme)
	}

	// Candidates page: live preview, themes, layout, page size.
	tt.Click("候选窗")
	if !tt.HasText("候选窗预览") || !tt.HasText("候选窗主题") || !tt.HasText("候选窗") {
		t.Fatalf("candidates page missing expected sections, got: %v", tt.Texts())
	}
	if st.CandidateTheme.Peek() != settings.CandidateThemeDefault {
		t.Fatalf("default candidate theme = %q", st.CandidateTheme.Peek())
	}
	tt.Click("经典")
	if gotCandidateTheme != settings.CandidateThemeClassic {
		t.Fatalf("candidate theme callback = %q, want classic", gotCandidateTheme)
	}
	tt.Click("素墨")
	if gotCandidateTheme != settings.CandidateThemeMono {
		t.Fatalf("candidate theme callback = %q, want minimal", gotCandidateTheme)
	}
	// Restore this page to defaults and undo it.
	if err := tt.Click("恢复本页默认（1）"); err != nil {
		t.Fatalf("click page reset: %v; texts=%v", err, tt.Texts())
	}
	if st.CandidateTheme.Peek() != settings.CandidateThemeDefault {
		t.Fatalf("reset did not restore candidate theme: %q", st.CandidateTheme.Peek())
	}
	if !tt.HasText("已恢复本页默认设置") || !tt.HasText("撤销") {
		t.Fatalf("undo bar missing after reset, got: %v", tt.Texts())
	}
	tt.Click("撤销")
	if st.CandidateTheme.Peek() != settings.CandidateThemeMono {
		t.Fatalf("undo did not restore candidate theme: %q", st.CandidateTheme.Peek())
	}
	tt.Click("清语")
	tt.Click("竖排")
	if !gotLayout {
		t.Fatalf("expected vertical layout after clicking 竖排")
	}
	tt.Click("7")
	if gotPageSize != 7 {
		t.Fatalf("expected page size 7, got %d", gotPageSize)
	}
	if !tt.HasText("尼浩") {
		t.Fatalf("live preview did not expand to 7 items")
	}

	// Dictionary page: local dictionary only; updates moved to About.
	tt.Click("个人词库")
	if !tt.HasText("本地词库") || !tt.HasText("12 条") || tt.HasText("软件更新") {
		t.Fatalf("dictionary page unexpected content, got: %v", tt.Texts())
	}
	if tt.HasText("弹出候选窗测试") {
		t.Fatalf("developer debug panel must not appear in Settings")
	}
	tt.Click("清空词库")
	if !tt.HasText("确认清空用户词库？") {
		t.Fatalf("confirm clear modal did not open")
	}
	tt.Click("确认清空")
	if !cleared {
		t.Fatalf("OnClearUserDict callback did not fire after confirmation")
	}

	// About & Updates page.
	tt.Click("关于与更新")
	if !tt.HasText("软件更新") || !tt.HasText("隐私与关于") || !tt.HasText("本地语言模型") {
		if !tt.HasText("软件更新") || !tt.HasText("隐私与关于") {
			t.Fatalf("about page missing expected content, got: %v", tt.Texts())
		}
	}

	// Search across pages: query finds a setting on another page and jumps there.
	tt.Click("拼音与按键")
	st.SettingsQuery.Set("离线语音模型")
	tt.Frame()
	if !tt.HasText("搜索结果") || !tt.HasText("离线语音模型") {
		t.Fatalf("search results missing, got: %v", tt.Texts())
	}
	tt.Click("离线语音模型")
	tt.Frame()
	if st.ActiveTab.Peek() != settingsPageVoice || st.SettingsQuery.Peek() != "" {
		t.Fatalf("search result did not jump to voice: tab=%q query=%q", st.ActiveTab.Peek(), st.SettingsQuery.Peek())
	}
	if !tt.HasText("语音输入") || !tt.HasText("已定位到：离线语音模型") {
		t.Fatalf("voice page or focus notice missing, got: %v", tt.Texts())
	}

	// General page language switch.
	tt.Click("常规")
	tt.Click("English")
	if gotLang != i18n.English {
		t.Fatalf("expected language callback %q, got %q", i18n.English, gotLang)
	}
	if !tt.HasText("Lite IME Settings") {
		t.Fatalf("settings title missing after language switch, got: %v", tt.Texts())
	}
	tt.Click("Candidates")
	if !tt.HasText("Candidate Preview") || !tt.HasText("Candidate Theme") {
		t.Fatalf("expected English UI after switching language, got: %v", tt.Texts())
	}

	// Missing-model alert banner (in English)
	chooseClicked := false
	st.OnChooseModel = func() { chooseClicked = true }
	st.ModelLoaded.Set(false)
	st.ModelError.Set("model missing")
	tt.Frame()
	if !tt.HasText("Language model (.lm) not loaded") {
		t.Fatalf("missing-model alert did not render, got: %v", tt.Texts())
	}
	tt.Click("Choose model file (.lm)")
	if !chooseClicked {
		t.Fatalf("expected choose-model button click handler to fire")
	}

	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked signal reads = %v, want empty", u)
	}
	if w := tt.OwnedWrites(); len(w) != 0 {
		t.Errorf("forbidden owned writes = %v, want empty", w)
	}
	if se := tt.StaticEffects(); len(se) != 0 {
		t.Errorf("static effects = %v, want empty", se)
	}
}

func TestTrayPanelHeadless(t *testing.T) {
	ui.TakeTurn(t)
	i18n.SetLanguage(i18n.Chinese)
	st := NewState()
	openedSettings := false
	quit := false
	st.OnOpenSettings = func() { openedSettings = true }
	st.OnQuit = func() { quit = true }

	tt := ui.NewTester(trayui.View(st.TrayPanel, trayui.Options{
		Tokens: st.Tokens,
		Font:   st.UIFontStack(),
	}), 280, 260)
	tt.Frame()

	if !tt.HasText("显示窗口") || !tt.HasText("退出") {
		t.Fatalf("tray panel missing expected items, got: %v", tt.Texts())
	}
	if tt.HasText("偏好设置") {
		t.Fatalf("tray panel should keep a single Show window entry, got: %v", tt.Texts())
	}
	if tt.HasText("切换到英文模式") || tt.HasText("切换到英文标点") {
		t.Fatalf("tray panel should not show mode/punctuation rows, got: %v", tt.Texts())
	}
	tt.Click("显示窗口")
	if !openedSettings {
		t.Fatalf("tray show-window did not fire")
	}
	tt.Click("退出")
	if !quit {
		t.Fatalf("tray quit did not fire")
	}
}

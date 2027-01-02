package desktop

import (
	"strings"

	"github.com/11ximi/lite-ime/internal/i18n"
)

// Settings page ids stored in State.ActiveTab.
const (
	settingsPagePinyin     = "pinyin"
	settingsPageCandidates = "candidates"
	settingsPageVoice      = "voice"
	settingsPageDict       = "dict"
	settingsPageGeneral    = "general"
	settingsPageAppearance = "appearance"
	settingsPageAbout      = "about"
)

type settingsTab struct {
	id, icon, label string
}

func settingsNavigation() []settingsTab {
	return []settingsTab{
		{settingsPagePinyin, "sliders", i18n.T("Pinyin & Keys")},
		{settingsPageCandidates, "sidebar", i18n.T("Candidates")},
		{settingsPageVoice, "mic", i18n.T("Voice Input")},
		{settingsPageDict, "disk", i18n.T("Personal Dictionary")},
		{settingsPageGeneral, "settings", i18n.T("General")},
		{settingsPageAppearance, "palette", i18n.T("Appearance")},
		{settingsPageAbout, "info", i18n.T("About & Updates")},
	}
}

func settingsPageTitle(page string) string {
	switch page {
	case settingsPagePinyin:
		return i18n.T("Pinyin & Keys")
	case settingsPageCandidates:
		return i18n.T("Candidates")
	case settingsPageVoice:
		return i18n.T("Voice Input")
	case settingsPageDict:
		return i18n.T("Personal Dictionary")
	case settingsPageGeneral:
		return i18n.T("General")
	case settingsPageAppearance:
		return i18n.T("Appearance")
	case settingsPageAbout:
		return i18n.T("About & Updates")
	default:
		return i18n.T("General")
	}
}

type settingsSearchEntry struct {
	Key     string
	Page    string
	Section string
	Title   string
	Desc    string
	Aliases string // extra search terms in both languages, space separated
}

// settingsSearchIndex lists every setting so global search can find and jump
// to it across pages. Aliases cover common synonyms users may type.
func settingsSearchIndex() []settingsSearchEntry {
	return []settingsSearchEntry{
		// Pinyin & Keys
		{"scheme", settingsPagePinyin, i18n.T("Pinyin & Input"), i18n.T("Pinyin scheme"), i18n.T("Supports Full Pinyin and popular Shuangpin layouts."), "pinyin shuangpin xiaohe zrm double pinyin 双拼 全拼 小鹤 自然码 微软 输入方案"},
		{"fuzzy", settingsPagePinyin, i18n.T("Pinyin & Input"), i18n.T("Fuzzy Pinyin"), i18n.T("Match z/zh, c/ch, s/sh, an/ang, en/eng, and in/ing automatically."), "fuzzy pinyin fanqie 模糊音 平翘舌 前后鼻音"},
		{"paging", settingsPagePinyin, i18n.T("Keys & Behavior"), i18n.T("Comma / Period paging"), i18n.T("Use , / . to flip candidate pages while composing (alongside - / =)."), "page paging comma period 翻页 逗号 句号 标点"},
		{"punct", settingsPagePinyin, i18n.T("Keys & Behavior"), i18n.T("English punctuation in Chinese mode"), i18n.T("Type half-width ASCII punctuation; toggle anytime with Ctrl + ."), "punctuation chinese english half-width 标点 中英文 半角"},
		{"app-mode", settingsPagePinyin, i18n.T("Keys & Behavior"), i18n.T("Remember mode per app"), i18n.T("Keep English in terminals or editors while restoring Chinese in chat apps."), "english chinese per app terminal 中文 英文 分应用 终端"},
		// Candidates
		{"candidate-theme", settingsPageCandidates, i18n.T("Candidate Theme"), i18n.T("Candidate Theme"), i18n.T("Choose a candidate window theme. It only changes the candidate card; the app theme stays under Appearance mode."), "theme skin style wechat green fresh classic mono 皮肤 主题 样式 微信 清语 经典 素墨 圆角"},
		{"layout", settingsPageCandidates, i18n.T("Candidate Window"), i18n.T("Layout"), i18n.T("Horizontal is compact; vertical fits more candidates cleanly."), "horizontal vertical candidate 横排 竖排 候选窗方向"},
		{"page-size", settingsPageCandidates, i18n.T("Candidate Window"), i18n.T("Candidates per page"), i18n.T("5 works best horizontally; 7 or 9 fits vertical layout."), "candidates count page size 每页 候选数 个数"},
		{"font-size", settingsPageCandidates, i18n.T("Candidate Window"), i18n.T("Font size"), i18n.T("Adjust candidate reading size."), "font size text zoom 候选字号 字体 大小"},
		// Voice
		{"voice-enabled", settingsPageVoice, i18n.T("Voice Input"), i18n.T("Voice input"), i18n.T("Toggle recording from the tray or with the hotkey below; recognized text is typed straight into the active app."), "voice dictation microphone speech asr 语音 听写 麦克风 录音"},
		{"voice-hotkey", settingsPageVoice, i18n.T("Voice Input"), i18n.T("Voice hotkey"), i18n.T("Press once to start, press again to stop."), "shortcut hotkey rctrl 快捷键 热键 语音"},
		{"voice-model", settingsPageVoice, i18n.T("Voice Input"), i18n.T("Offline speech model"), i18n.T("Download the offline speech model (~113 MB) once; recognition runs fully offline."), "voice model download offline speech 语音模型 下载 离线 识别"},
		// Dictionary
		{"language-model", settingsPageDict, i18n.T("Local Dictionary"), i18n.T("Offline language model"), i18n.T("Offline statistical model with millisecond response and zero cloud dependency."), "pinyin model lm base 语言模型 词库"},
		{"user-dict", settingsPageDict, i18n.T("Local Dictionary"), i18n.T("Learned user dictionary"), i18n.T("Automatically remembers frequent words and phrases; export as TSV to back up."), "user dictionary backup export import tsv 用户词库 导出 导入 备份"},
		{"dict-clear", settingsPageDict, i18n.T("Local Dictionary"), i18n.T("Clear user dictionary"), i18n.T("Remove all learned words and reset frequency without touching the base model."), "clear delete reset dictionary 清空 删除 重置 词库"},
		// General
		{"language", settingsPageGeneral, i18n.T("Language"), i18n.T("Language"), i18n.T("Interface language. Follow the system or force Simplified Chinese / English."), "language english chinese ui 语言 中文 英文 界面"},
		{"startup", settingsPageGeneral, i18n.T("Startup"), i18n.T("Startup"), i18n.T("Launch Lite IME when signing in to Windows, optionally staying in the tray."), "startup launch login tray windows 开机 启动 自启 托盘"},
		// Appearance
		{"app-theme", settingsPageAppearance, i18n.T("Appearance"), i18n.T("Appearance mode"), i18n.T("Window theme for Lite IME settings. Follow the system, light or dark."), "appearance theme dark light mode accent color font family 外观 主题 强调色 字体 深色 浅色 夜间"},
		// About & Updates
		{"updates", settingsPageAbout, i18n.T("Software Updates"), i18n.T("Software Updates"), i18n.T("Automatic checks, installation, version checks and manual update actions."), "update upgrade version check 更新 升级 版本 检查更新"},
		{"version-logs", settingsPageAbout, i18n.T("Privacy & About"), i18n.T("Version & logs"), i18n.T("Lite IME version, log file and local data folder."), "version logs diagnostics data folder 版本 日志 诊断 数据目录"},
		{"privacy", settingsPageAbout, i18n.T("Privacy & About"), i18n.T("100% offline & zero telemetry"), i18n.T("All typing, user words, and preferences stay local. No cloud dictionary, no tracking, no ads."), "privacy offline telemetry 隐私 离线 遥测"},
	}
}

func normalizeSearch(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, "　", " ")))
}

func searchSettings(query string) []settingsSearchEntry {
	terms := strings.Fields(normalizeSearch(query))
	if len(terms) == 0 {
		return nil
	}
	var out []settingsSearchEntry
	for _, e := range settingsSearchIndex() {
		haystack := normalizeSearch(strings.Join([]string{e.Title, e.Desc, e.Section, settingsPageTitle(e.Page), e.Aliases}, " "))
		ok := true
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, e)
		}
	}
	return out
}

package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/shuangpin"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func defaultUserDictPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "lite-ime", "userdict.json")
}

func schemeDisplay(name shuangpin.SchemeName) string {
	switch name {
	case shuangpin.SchemeXiaohe:
		return "小鹤双拼"
	case shuangpin.SchemeZRM:
		return "自然码双拼"
	case shuangpin.SchemeMS:
		return "微软双拼"
	default:
		return "全拼"
	}
}

func main() {
	modelPath := flag.String("model", "data/lite-ime-v10.lm", "path to .lm binary model")
	schemeStr := flag.String("scheme", "full", "pinyin scheme: full, xiaohe, zrm, ms")
	fuzzyFlag := flag.Bool("fuzzy", false, "enable common fuzzy pinyin (z/zh, c/ch, s/sh, an/ang, en/eng, in/ing)")
	udPath := flag.String("userdict", defaultUserDictPath(), "path to local userdict JSON (empty to disable)")
	query := flag.String("q", "", "single query mode (optional)")
	lineMode := flag.Bool("line", false, "force line-by-line mode instead of real-time interactive mode")
	flag.Parse()

	t0 := time.Now()
	m, err := model.LoadFile(*modelPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load model error: %v\n", err)
		os.Exit(1)
	}
	loadMs := float64(time.Since(t0).Microseconds()) / 1000.0

	opts := engine.DefaultOptions()
	opts.Scheme = shuangpin.SchemeName(*schemeStr)
	if *fuzzyFlag {
		opts.Fuzzy = pinyin.CommonFuzzyConfig()
	}
	eng := engine.New(m, opts)
	if err := eng.SetScheme(opts.Scheme); err != nil {
		fmt.Fprintf(os.Stderr, "invalid scheme: %v\n", err)
		os.Exit(1)
	}

	var ud *userdict.Store
	if *udPath != "" {
		ud, err = userdict.Open(*udPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warn: userdict load error: %v\n", err)
		} else {
			eng.SetUserDict(ud)
		}
	}

	if *query != "" {
		runSingleQuery(eng, *query)
		return
	}

	if *lineMode || !isTerminal(os.Stdin) {
		runLineMode(eng, *modelPath, m.SizeBytes(), loadMs)
		return
	}

	runLiveTUI(eng, ud, *modelPath, m.SizeBytes(), loadMs)
}

func runSingleQuery(eng *engine.Engine, q string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	if hasNonASCII(q) {
		fmt.Println("提示：检测到非英文字母（中文）。请先将系统输入法切换为【英文】，再输入拼音字母（例如 jintiantianqizhenhao）。")
		return
	}
	ts := time.Now()
	cands := eng.Decode(q)
	dt := float64(time.Since(ts).Microseconds()) / 1000.0
	split := eng.SplitDisplay(q)
	fmt.Printf("[%s] (%.2f ms)\n", strings.Join(split, "'"), dt)
	for i, c := range cands {
		tag := ""
		if c.FromUser {
			tag = " ★"
		} else if !c.IsFull {
			tag = " (前缀)"
		}
		fmt.Printf("  %d. %s%s\n", i+1, c.Text, tag)
	}
}

func runLineMode(eng *engine.Engine, modelPath string, sizeBytes int, loadMs float64) {
	fmt.Printf("Lite-IME CLI loaded %s (%.2f MB) in %.2f ms [%s].\n",
		modelPath, float64(sizeBytes)/1024/1024, loadMs, schemeDisplay(eng.Options().Scheme))
	fmt.Println("请先将当前系统输入法切到【英文】，然后输入拼音字母回车（Ctrl+D 退出）：")
	sc := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("pinyin> ")
		if !sc.Scan() {
			break
		}
		runSingleQuery(eng, sc.Text())
	}
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

func lastRune(s string) rune {
	if s == "" {
		return 0
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}

func runLiveTUI(eng *engine.Engine, ud *userdict.Store, modelPath string, sizeBytes int, loadMs float64) {
	origCmd := exec.Command("stty", "-g")
	origCmd.Stdin = os.Stdin
	origState, err := origCmd.Output()
	if err != nil {
		runLineMode(eng, modelPath, sizeBytes, loadMs)
		return
	}
	orig := strings.TrimSpace(string(origState))
	restore := func() {
		if ud != nil {
			_ = ud.Save()
		}
		cmd := exec.Command("stty", orig)
		cmd.Stdin = os.Stdin
		_ = cmd.Run()
		fmt.Print("\033[?25h\n")
	}
	defer restore()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		restore()
		os.Exit(0)
	}()

	setRaw := exec.Command("stty", "-icanon", "-echo", "min", "1", "time", "0")
	setRaw.Stdin = os.Stdin
	if err := setRaw.Run(); err != nil {
		runLineMode(eng, modelPath, sizeBytes, loadMs)
		return
	}

	schemes := []shuangpin.SchemeName{
		shuangpin.SchemeFull,
		shuangpin.SchemeXiaohe,
		shuangpin.SchemeZRM,
		shuangpin.SchemeMS,
	}
	schemeIdx := 0
	for i, sc := range schemes {
		if sc == eng.Options().Scheme {
			schemeIdx = i
			break
		}
	}

	var committed strings.Builder
	var preedit string
	var cands []engine.Candidate
	var page int
	const pageSize = 9
	var lastMs float64
	var statusMsg string
	var warnMsg string
	var punct engine.PunctState
	sess := eng.NewSession()

	// Track segmented prefix commits within one composition to auto-learn compound phrases (自造词)
	var partialTexts []string
	var partialPinyins []string
	var partialWords []string
	var partialIDs [][]uint32

	flushCompound := func() {
		if len(partialTexts) >= 2 && ud != nil {
			fullText := strings.Join(partialTexts, "")
			fullPy := strings.Join(partialPinyins, "'")
			if len([]rune(fullText)) <= 8 {
				ud.RecordCommit(fullPy, fullText, partialWords)
				_ = ud.Save()
				statusMsg = fmt.Sprintf("自造词已记住: %s (%s)", fullText, fullPy)
			}
		}
		partialTexts = partialTexts[:0]
		partialPinyins = partialPinyins[:0]
		partialWords = partialWords[:0]
		partialIDs = partialIDs[:0]
	}

	render := func() {
		fmt.Print("\033[2J\033[H")
		fuzzyState := "关"
		if eng.Options().Fuzzy.Enabled() {
			fuzzyState = "开"
		}
		udCount := 0
		if ud != nil {
			udCount = ud.Size()
		}
		fmt.Printf("Lite-IME 实时打字 | 模型: %s (%.1f MB) | 方案: \033[1;36m%s\033[0m | 模糊音: \033[1;36m%s\033[0m | 用户词: %d\n",
			filepath.Base(modelPath), float64(sizeBytes)/1024/1024, schemeDisplay(eng.Options().Scheme), fuzzyState, udCount)
		fmt.Println("快捷键: Space/1-9 选词 | =/- 翻页 | Enter 上英文 | Ctrl+K 删错词 | Tab 切方案 | Ctrl+F 模糊音 | Esc 清空 | Ctrl+C 退出")
		fmt.Println(strings.Repeat("─", 104))

		fmt.Printf("\n已上屏文本: %s", committed.String())
		if preedit != "" {
			split := eng.SplitDisplay(preedit)
			fmt.Printf("\033[4;36m%s\033[0m", strings.Join(split, "'"))
		}
		fmt.Print("▌\n\n")

		if warnMsg != "" {
			fmt.Printf("\033[33m提示: %s\033[0m\n", warnMsg)
		} else if statusMsg != "" {
			fmt.Printf("\033[90m[%s]\033[0m\n", statusMsg)
		}

		if preedit != "" {
			totalPages := (len(cands) + pageSize - 1) / pageSize
			if totalPages < 1 {
				totalPages = 1
			}
			if page >= totalPages {
				page = totalPages - 1
			}
			start := page * pageSize
			end := start + pageSize
			if end > len(cands) {
				end = len(cands)
			}
			fmt.Printf("候选词 (%.2f ms | 第 %d/%d 页, 共 %d 项):\n  ", lastMs, page+1, totalPages, len(cands))
			for i := start; i < end; i++ {
				slot := i - start + 1
				star := ""
				if cands[i].FromUser {
					star = "★"
				}
				if i == start {
					fmt.Printf("\033[1;32m%d.%s%s\033[0m  ", slot, cands[i].Text, star)
				} else {
					fmt.Printf("%d.%s%s  ", slot, cands[i].Text, star)
				}
			}
			fmt.Println()
		} else {
			fmt.Println("\033[90m(切英文后直接打字试试: xtsrf 选2次次首出 / ces / caoz / 3.14 / \"引号\" / Tab切小鹤双拼)\033[0m")
		}
	}

	recompute := func() {
		page = 0
		if preedit == "" {
			cands = nil
			lastMs = 0
			return
		}
		ts := time.Now()
		cands = sess.UpdateWithPrefix(preedit, partialIDs)
		lastMs = float64(time.Since(ts).Microseconds()) / 1000.0
	}

	commitCandidate := func(idx int, source engine.CommitSource) {
		if idx != 0 {
			source = engine.ExplicitChoice
		}
		if idx < 0 || idx >= len(cands) {
			return
		}
		c := cands[idx]
		committed.WriteString(c.Text)

		clean := eng.CleanInput(preedit)
		if c.ConsumedLen >= len(clean) {
			if len(partialTexts) > 0 {
				partialTexts = append(partialTexts, c.Text)
				if c.PinyinKey != "" {
					partialPinyins = append(partialPinyins, c.PinyinKey)
				}
				partialWords = append(partialWords, c.Words...)
				flushCompound()
			} else if sess.Finish(c, source) {
				if err := ud.Save(); err != nil {
					warnMsg = err.Error()
				} else if source == engine.ExplicitChoice && c.PinyinKey != "" && len([]rune(c.Text)) >= 2 {
					statusMsg = fmt.Sprintf("已记忆: %s", c.Text)
				}
			}
			preedit = ""
		} else {
			partialTexts = append(partialTexts, c.Text)
			if c.PinyinKey != "" {
				partialPinyins = append(partialPinyins, c.PinyinKey)
			}
			partialWords = append(partialWords, c.Words...)
			partialIDs = append(partialIDs, c.WordIDs)
			preedit = strings.TrimLeft(clean[c.ConsumedLen:], "'")
		}
		recompute()
	}

	render()
	buf := make([]byte, 16)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			break
		}
		warnMsg = ""
		if buf[0] >= 0x80 {
			warnMsg = "检测到系统输入法正在输出中文！请先按 Shift / Ctrl+Space 把系统输入法切到【英文】，再敲拼音。"
			render()
			continue
		}
		b := buf[0]
		switch {
		case b == 3 || b == 4: // Ctrl+C / Ctrl+D
			return
		case b == '\t': // Tab: cycle full -> xiaohe -> zrm -> ms
			schemeIdx = (schemeIdx + 1) % len(schemes)
			_ = eng.SetScheme(schemes[schemeIdx])
			preedit = ""
			flushCompound()
			recompute()
			statusMsg = "已切换方案: " + schemeDisplay(schemes[schemeIdx])
		case b == 6: // Ctrl+F: toggle fuzzy pinyin
			if eng.Options().Fuzzy.Enabled() {
				eng.SetFuzzy(pinyin.FuzzyConfig{})
				statusMsg = "模糊音已关闭"
			} else {
				eng.SetFuzzy(pinyin.CommonFuzzyConfig())
				statusMsg = "模糊音已开启 (z/zh, c/ch, s/sh, an/ang, en/eng, in/ing)"
			}
			recompute()
		case b == 11: // Ctrl+K: forget/demote #1 candidate
			if len(cands) > 0 {
				target := cands[0]
				sess.DeleteCandidate(target)
				if ud != nil {
					_ = ud.Save()
				}
				statusMsg = fmt.Sprintf("已删除/降权错词: %s", target.Text)
				recompute()
			}
		case b == 27: // Esc
			if n == 1 {
				if preedit != "" {
					preedit = ""
					flushCompound()
					recompute()
				} else {
					committed.Reset()
					punct.Reset()
					statusMsg = "已清空"
				}
			}
		case b == 127 || b == 8: // Backspace
			if len(preedit) > 0 {
				preedit = preedit[:len(preedit)-1]
				recompute()
			} else if committed.Len() > 0 {
				rs := []rune(committed.String())
				committed.Reset()
				committed.WriteString(string(rs[:len(rs)-1]))
				flushCompound()
			}
		case b == '\r' || b == '\n': // Enter
			flushCompound()
			if preedit != "" {
				committed.WriteString(preedit)
				preedit = ""
				recompute()
			} else {
				committed.WriteByte('\n')
			}
		case b == ' ': // Space
			idx := page * pageSize
			if idx < len(cands) {
				commitCandidate(idx, engine.DefaultSpace)
			} else if preedit != "" {
				committed.WriteString(preedit)
				preedit = ""
				recompute()
			} else {
				committed.WriteByte(' ')
			}
		case (b == '=' || b == ']') && preedit != "":
			totalPages := (len(cands) + pageSize - 1) / pageSize
			if page+1 < totalPages {
				page++
			}
		case (b == '-' || b == '[') && preedit != "":
			if page > 0 {
				page--
			}
		case b >= '1' && b <= '9':
			idx := page*pageSize + int(b-'1')
			if preedit != "" && idx < len(cands) {
				commitCandidate(idx, engine.ExplicitChoice)
			} else if preedit == "" {
				committed.WriteByte(b)
			}
		case (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '\'' ||
			(b == ';' && eng.Options().Scheme == shuangpin.SchemeMS && preedit != ""):
			preedit += strings.ToLower(string(b))
			recompute()
		default:
			if preedit != "" && len(cands) > 0 {
				commitCandidate(0, engine.AutoCommit)
			}
			flushCompound()
			if b >= 32 && b < 127 {
				prev := lastRune(committed.String())
				committed.WriteString(punct.ConvertPunct(b, prev, true))
			}
		}
		render()
	}
}

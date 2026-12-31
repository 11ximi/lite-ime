package engine_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/shuangpin"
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
	candidates := []string{
		filepath.Join("..", "..", "data", "lite-ime-v10.lm"),
		filepath.Join("..", "..", "data", "lite-ime-v9.lm"),
		filepath.Join("..", "..", "data", "lite-ime-v8.lm"),
		filepath.Join("..", "..", "data", "lite-ime-v6.lm"),
		filepath.Join("..", "..", "data", "lite-ime-v5.lm"),
		filepath.Join("..", "..", "data", "lite-ime-v4.lm"),
		filepath.Join("..", "..", "data", "lite-ime-v3.lm"),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			m, err := model.LoadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
	t.Skip("trained model not found, skipping integration test")
	return nil
}

func TestUserDictLearningAndDemotion(t *testing.T) {
	m := loadTestModel(t)
	ud, err := userdict.Open("")
	if err != nil {
		t.Fatal(err)
	}
	eng := engine.New(m, engine.DefaultOptions())
	eng.SetUserDict(ud)

	// 1. Before learning, "xtsrf" has "系统输入法" in candidates (and multi-char prefixes before single chars!)
	cands := eng.Decode("xtsrf")
	if len(cands) < 6 {
		t.Fatalf("expected >= 6 candidates for xtsrf, got %d", len(cands))
	}
	var target engine.Candidate
	found := false
	for _, c := range cands {
		if c.Text == "系统输入法" {
			target = c
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected 系统输入法 in xtsrf candidates, got %+v", cands)
	}
	// Verify prefix slot #6 is multi-char (e.g. 系统/夏天) rather than single char
	if len([]rune(cands[5].Text)) < 2 {
		t.Errorf("expected slot #6 prefix to be multi-char word, got %q", cands[5].Text)
	}

	// 2. Commit "系统输入法" once -> next decode of "xtsrf" MUST rank "系统输入法" #1!
	eng.Commit(target)
	cands2 := eng.Decode("xtsrf")
	if len(cands2) == 0 || cands2[0].Text != "系统输入法" {
		t.Fatalf("after Commit, expected xtsrf #1 = 系统输入法, got %+v", cands2[:3])
	}

	// 3. Delete/Demote "系统输入法" -> must drop out of #1 immediately!
	eng.DeleteCandidate(cands2[0])
	cands3 := eng.Decode("xtsrf")
	if len(cands3) > 0 && cands3[0].Text == "系统输入法" {
		t.Fatalf("after DeleteCandidate, expected 系统输入法 to be demoted from #1, got %+v", cands3[:3])
	}
}

func TestShuangpinIntegration(t *testing.T) {
	m := loadTestModel(t)
	opts := engine.DefaultOptions()
	opts.Scheme = shuangpin.SchemeXiaohe
	eng := engine.New(m, opts)

	// Xiaohe: "今天天气真好" = jb tm tm qi vf hc
	cands := eng.Decode("jbtmtmqivfhc")
	if len(cands) == 0 || cands[0].Text != "今天天气真好" {
		t.Fatalf("xiaohe jbtmtmqivfhc => %+v, want 今天天气真好", cands[:min(3, len(cands))])
	}

	// Xiaohe: "测试环境" = ce ui hr jk
	cands2 := eng.Decode("ceuihrjk")
	if len(cands2) == 0 || cands2[0].Text != "测试环境" {
		t.Fatalf("xiaohe ceuihrjk => %+v, want 测试环境", cands2[:min(3, len(cands2))])
	}

	// ZRM (自然码): "今天天气真好" = jn tm tm qi vf hk, "测试环境" = ce ui hr jy
	zrmOpts := engine.DefaultOptions()
	zrmOpts.Scheme = shuangpin.SchemeZRM
	engZRM := engine.New(m, zrmOpts)
	if c := engZRM.Decode("jntmtmqivfhk"); len(c) == 0 || c[0].Text != "今天天气真好" {
		t.Fatalf("zrm jntmtmqivfhk => %+v, want 今天天气真好", c[:min(3, len(c))])
	}
	if c := engZRM.Decode("ceuihrjy"); len(c) == 0 || c[0].Text != "测试环境" {
		t.Fatalf("zrm ceuihrjy => %+v, want 测试环境", c[:min(3, len(c))])
	}

	// MS (微软双拼): "今天天气真好" = jn tm tm qi vf hk, "测试环境" = ce ui hr j;
	msOpts := engine.DefaultOptions()
	msOpts.Scheme = shuangpin.SchemeMS
	engMS := engine.New(m, msOpts)
	if c := engMS.Decode("jntmtmqivfhk"); len(c) == 0 || c[0].Text != "今天天气真好" {
		t.Fatalf("ms jntmtmqivfhk => %+v, want 今天天气真好", c[:min(3, len(c))])
	}
	if c := engMS.Decode("ceuihrj;"); len(c) == 0 || c[0].Text != "测试环境" {
		t.Fatalf("ms ceuihrj; => %+v, want 测试环境", c[:min(3, len(c))])
	}
}

func TestUnifiedMixedAndInitialPinyin(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())

	cases := []struct {
		in   string
		want string
	}{
		{"wjide", "我记得"},
		{"nzhidao", "你知道"},
		{"bzhidao", "不知道"},
		{"yshenme", "有什么"},
		{"mguanxi", "没关系"},
		{"wxiang", "我想"},
		{"tshuo", "他说"},
		{"shujk", "数据库"},
		{"fuwq", "服务器"},
		{"shurf", "输入法"},
		{"zguo", "中国"},
		{"nhao", "你好"},
		{"mguo", "美国"},
		// Full-pinyin anti-regression guards
		{"xi'an", "西安"},
		{"fangan", "方案"},
		{"jintian", "今天"},
		{"shangban", "上班"},
		{"ceshi", "测试"},
		{"shenme", "什么"},
	}
	for _, tc := range cases {
		cands := eng.Decode(tc.in)
		if len(cands) == 0 || cands[0].Text != tc.want {
			var top []string
			for i := 0; i < len(cands) && i < 5; i++ {
				top = append(top, cands[i].Text)
			}
			t.Errorf("Decode(%q)[0] = %v, want %q", tc.in, top, tc.want)
		}
	}
}

func TestUserDictSingleCharAndPrefixHygiene(t *testing.T) {
	m := loadTestModel(t)
	ud, err := userdict.Open("")
	if err != nil {
		t.Fatal(err)
	}
	eng := engine.New(m, engine.DefaultOptions())
	eng.SetUserDict(ud)

	// 1. Committing a single homophone ("得" for "de") once MUST NOT hijack #1 ("的")
	candsDe := eng.Decode("de")
	var deAlt engine.Candidate
	for _, c := range candsDe {
		if c.Text == "得" {
			deAlt = c
			break
		}
	}
	if deAlt.Text == "" {
		t.Fatalf("expected 得 in 'de' candidates")
	}
	eng.Commit(deAlt)
	candsDe2 := eng.Decode("de")
	if len(candsDe2) == 0 || candsDe2[0].Text != "的" {
		t.Fatalf("single-char commit hijacked 'de' #1: got %q, want 的", candsDe2[0].Text)
	}

	// 2. Committing mixed-pinyin "wjide" -> "我记得" learns canonical key "wo'ji'de"
	candsW := eng.Decode("wjide")
	if len(candsW) == 0 || candsW[0].Text != "我记得" {
		t.Fatalf("expected wjide #1 = 我记得, got %+v", candsW[:min(3, len(candsW))])
	}
	if candsW[0].PinyinKey != "wo'ji'de" {
		t.Fatalf("expected canonical PinyinKey wo'ji'de, got %q", candsW[0].PinyinKey)
	}
	eng.Commit(candsW[0])
	if matches := ud.LookupByPinyin("wo'ji'de"); len(matches) == 0 || matches[0].Text != "我记得" {
		t.Fatalf("expected canonical byPy lookup for wo'ji'de, got %+v", matches)
	}

	// 3. Learned "ceshi" (测试) must NOT hijack exact single-syllable "ce" via LookupByPrefix
	ud.RecordCommit("ce'shi", "测试", []string{"测试"})
	candsCe := eng.Decode("ce")
	if len(candsCe) == 0 || candsCe[0].Text == "测试" {
		t.Fatalf("LookupByPrefix hijacked exact 'ce' #1 with 测试: %+v", candsCe[:min(3, len(candsCe))])
	}
}

func TestSelectedPrefixOnlyAffectsCurrentComposition(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())

	// Lookup wordID for "我" ("wo")
	var idWo uint32
	for _, p := range m.LookupPinyin("wo", 6, nil) {
		if m.Word(p.WordID) == "我" {
			idWo = p.WordID
			break
		}
	}
	if idWo < 2 {
		t.Fatalf("failed to find wordID for 我")
	}

	sess := eng.NewSession()
	cCold := sess.Update("fangan")
	cCtx := sess.UpdateWithPrefix("fangan", [][]uint32{{idWo}})
	if len(cCold) == 0 || cCold[0].Text != "方案" {
		t.Fatalf("cold fangan[0] = %v, want 方案", cCold[:min(3, len(cCold))])
	}
	if len(cCtx) == 0 || cCtx[0].Text != "反感" {
		t.Fatalf("with partial selection 我, want 反感, got %v", cCtx[:min(5, len(cCtx))])
	}
	if len(cCtx[0].WordIDs) != 1 || cCtx[0].WordIDs[0] < 2 {
		t.Fatalf("expected valid WordIDs on candidate, got %+v", cCtx[0].WordIDs)
	}
	if got := sess.Update("fangan"); len(got) == 0 || got[0].Text != "方案" {
		t.Fatalf("after undoing prefix, want 方案, got %v", got[:min(3, len(got))])
	}
}

func TestSingleTypoTransposition(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())

	cases := []struct {
		in   string
		want string
	}{
		{"niaho", "你好"},
		{"wosih", "我是"},
		{"tianiq", "天气"},
		{"cesih", "测试"},
		{"shijain", "时间"},
		{"wenit", "问题"},
		{"shenem", "什么"},
		{"xieixe", "谢谢"},
	}
	for _, tc := range cases {
		cands := eng.Decode(tc.in)
		if len(cands) == 0 || cands[0].Text != tc.want {
			var top []string
			for i := 0; i < len(cands) && i < 5; i++ {
				top = append(top, cands[i].Text)
			}
			t.Errorf("typo Decode(%q)[0] = %v, want %q", tc.in, top, tc.want)
		}
	}
}

func TestFuzzyPinyinIntegration(t *testing.T) {
	m := loadTestModel(t)
	opts := engine.DefaultOptions()
	opts.Fuzzy = pinyin.CommonFuzzyConfig()
	eng := engine.New(m, opts)

	// Fuzzy z/zh + in/ing: "zongguo" -> "中国", "mintian" -> "明天"
	c1 := eng.Decode("zongguo")
	if len(c1) == 0 || c1[0].Text != "中国" {
		t.Fatalf("fuzzy zongguo => %+v, want 中国", c1[:min(3, len(c1))])
	}
	c2 := eng.Decode("mintiankaihui")
	if len(c2) == 0 || c2[0].Text != "明天开会" {
		t.Fatalf("fuzzy mintiankaihui => %+v, want 明天开会", c2[:min(3, len(c2))])
	}
}

func TestSmartPunctuation(t *testing.T) {
	var ps engine.PunctState
	if got := ps.ConvertPunct('.', '3', true); got != "." {
		t.Fatalf("expected half-width '.' after digit, got %q", got)
	}
	if got := ps.ConvertPunct('.', '好', true); got != "。" {
		t.Fatalf("expected '。' after Chinese char, got %q", got)
	}
	if got := ps.ConvertPunct('"', '说', true); got != "“" {
		t.Fatalf("expected opening quote “, got %q", got)
	}
	if got := ps.ConvertPunct('"', '好', true); got != "”" {
		t.Fatalf("expected closing quote ”, got %q", got)
	}
	if got := ps.ConvertPunct('\\', '你', true); got != "、" {
		t.Fatalf("expected 、, got %q", got)
	}
}

func TestMissingGAndNMAbbrevSplitDisplay(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())

	splitCases := []struct {
		in   string
		want string
	}{
		{"gonn", "gon n"},
		{"gongn", "gong n"},
		{"gonneng", "gon neng"},
		{"gongneng", "gong neng"},
		{"zhonguo", "zhon guo"},
		{"zhonw", "zhon w"},
		{"donx", "don x"},
		{"dinw", "din w"},
		{"tenx", "ten x"},
		{"lenq", "len q"},
		{"dina", "di na"},
		{"tineng", "ti neng"},
		{"diann", "dian n"},
		{"shenm", "shen m"},
	}
	for _, tc := range splitCases {
		got := eng.SplitDisplay(tc.in)
		joined := ""
		for i, s := range got {
			if i > 0 {
				joined += " "
			}
			joined += s
		}
		if joined != tc.want {
			t.Errorf("SplitDisplay(%q) = %q, want %q", tc.in, joined, tc.want)
		}
	}

	// Verify "gonn" matches Weasel/Rime behavior: preedit "gon n", top candidates include 功能/公牛/宫女/供暖
	cands := eng.Decode("gonn")
	if len(cands) < 4 {
		t.Fatalf("expected >=4 candidates for gonn, got %d", len(cands))
	}
	if cands[0].Text != "功能" {
		t.Fatalf("Decode(gonn)[0] = %q, want 功能 (top5=%v)", cands[0].Text, cands[:min(5, len(cands))])
	}
}

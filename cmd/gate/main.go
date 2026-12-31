package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

type goldenFile struct {
	Description string       `json:"description"`
	Cases       []goldenCase `json:"cases"`
}

type goldenCase struct {
	ID            string   `json:"id"`
	Input         string   `json:"input"`
	ExpectTop1    string   `json:"expect_top1,omitempty"`
	ExpectTop1In  []string `json:"expect_top1_in,omitempty"`
	ExpectTop5    string   `json:"expect_top5,omitempty"`
	ForbidTop1    []string `json:"forbid_top1,omitempty"`
	MinCandidates int      `json:"min_candidates,omitempty"`
	Category      string   `json:"category"`
}

type domainMetrics struct {
	Name    string  `json:"name"`
	Count   int     `json:"count"`
	Top1    float64 `json:"top1_pct"`
	Top5    float64 `json:"top5_pct"`
	CharAcc float64 `json:"char_acc_pct,omitempty"`
	P50Ms   float64 `json:"p50_ms"`
	P99Ms   float64 `json:"p99_ms"`
}

type gateReport struct {
	Timestamp   string          `json:"timestamp"`
	ModelFile   string          `json:"model_file"`
	ModelSizeMB float64         `json:"model_size_mb"`
	LoadMs      float64         `json:"load_ms"`
	Vocab       uint32          `json:"vocab"`
	Bigrams     uint32          `json:"bigrams"`
	Trigrams    uint32          `json:"trigrams"`
	GoldenPass  int             `json:"golden_pass"`
	GoldenTotal int             `json:"golden_total"`
	ShortEval   []domainMetrics `json:"l2_short"`
	DevEval     []domainMetrics `json:"dev_domains,omitempty"`
	HoldoutEval []domainMetrics `json:"l3_holdout_domains"`
}

func normalizeEval(s string) string {
	s = strings.ReplaceAll(s, "其它", "其他")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '她', '它':
			b.WriteRune('他')
		case '地', '得':
			b.WriteRune('的')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func levenshtein(a, b []rune) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			m := prev[j] + 1
			if v := curr[j-1] + 1; v < m {
				m = v
			}
			if v := prev[j-1] + cost; v < m {
				m = v
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}

func evalSentenceList(eng *engine.Engine, name string, sents []string, phrasePy map[string][]string, charPy map[rune][]string) domainMetrics {
	var total, hit1, hit5, totalChars, totalEdit int
	lats := make([]time.Duration, 0, len(sents))
	for _, gold := range sents {
		syls, ok := pinyin.WordToPinyin(gold, phrasePy, charPy)
		if !ok {
			continue
		}
		py := strings.Join(syls, "")
		ts := time.Now()
		cands := eng.Decode(py)
		lats = append(lats, time.Since(ts))

		total++
		pred := ""
		if len(cands) > 0 {
			pred = cands[0].Text
		}
		ng := normalizeEval(gold)
		np := normalizeEval(pred)
		if np == ng {
			hit1++
		}
		for i := 0; i < len(cands) && i < 5; i++ {
			if normalizeEval(cands[i].Text) == ng {
				hit5++
				break
			}
		}
		gr := []rune(ng)
		pr := []rune(np)
		totalChars += len(gr)
		totalEdit += levenshtein(gr, pr)
	}
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	var p50, p99 float64
	if len(lats) > 0 {
		p50 = float64(lats[len(lats)*50/100].Microseconds()) / 1000.0
		p99 = float64(lats[len(lats)*99/100].Microseconds()) / 1000.0
	}
	return domainMetrics{
		Name:    name,
		Count:   total,
		Top1:    round2(100.0 * float64(hit1) / float64(max(1, total))),
		Top5:    round2(100.0 * float64(hit5) / float64(max(1, total))),
		CharAcc: round2(100.0 * float64(totalChars-totalEdit) / float64(max(1, totalChars))),
		P50Ms:   round2(p50),
		P99Ms:   round2(p99),
	}
}

func loadLines(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s := strings.TrimSpace(sc.Text())
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func loadLCCCSentences(path string, limit int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil
	}
	defer gz.Close()
	var out []string
	sc := bufio.NewScanner(gz)
	for sc.Scan() && len(out) < limit {
		var utts []string
		if err := json.Unmarshal(sc.Bytes(), &utts); err != nil {
			continue
		}
		for _, u := range utts {
			if len(out) >= limit {
				break
			}
			cl := extractFirstCleanClause(u)
			rl := len([]rune(cl))
			if rl >= 4 && rl <= 14 {
				out = append(out, cl)
			}
		}
	}
	return out
}

func extractFirstCleanClause(s string) string {
	var buf []rune
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r >= 0x4E00 && r <= 0x9FFF {
			buf = append(buf, r)
		} else if r == ' ' && len(buf) > 0 && i+1 < len(runes) && runes[i+1] >= 0x4E00 && runes[i+1] <= 0x9FFF {
			continue
		} else if len(buf) >= 4 {
			break
		} else {
			buf = buf[:0]
		}
	}
	return string(buf)
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100.0
}

func main() {
	modelPath := flag.String("model", "data/lite-ime-v10.lm", "path to .lm model")
	rawDir := flag.String("raw", "data/raw", "raw dict directory")
	benchDir := flag.String("bench", "data/benchmarks", "dev/eval benchmarks directory")
	goldenPath := flag.String("golden", "testdata/golden.json", "L1 golden suite path")
	shortPath := flag.String("short", "testdata/short_words.tsv", "L2 short words suite path")
	baselinePath := flag.String("baseline", "", "compare against baseline JSON and fail on regression")
	updateBaseline := flag.String("update-baseline", "", "write current report as baseline JSON")
	devOnly := flag.Bool("dev-only", false, "evaluate development domains and regressions without opening hold-out sources")
	includeDev := flag.Bool("dev", false, "also report independent Dev split metrics")
	maxP99Ratio := flag.Float64("max-p99-ratio", 0, "optional per-domain P99 ceiling relative to baseline (stable runners only)")
	maxDrop := flag.Float64("max-drop", 0.5, "maximum allowed accuracy drop (percentage points) vs baseline")
	maxSizeMB := flag.Float64("max-size-mb", 65.0, "L4 maximum allowed model size in MB")
	flag.Parse()

	if *devOnly && (*updateBaseline != "" || *baselinePath != "") {
		fmt.Fprintln(os.Stderr, "-dev-only cannot compare or update a release baseline")
		os.Exit(2)
	}
	t0 := time.Now()
	m, err := model.LoadFile(*modelPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load model: %v\n", err)
		os.Exit(1)
	}
	loadMs := round2(float64(time.Since(t0).Microseconds()) / 1000.0)
	sizeMB := round2(float64(m.SizeBytes()) / 1024.0 / 1024.0)
	eng := engine.New(m, engine.DefaultOptions())

	rep := gateReport{
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		ModelFile:   filepath.Base(*modelPath),
		ModelSizeMB: sizeMB,
		LoadMs:      loadMs,
		Vocab:       m.VocabCount,
		Bigrams:     m.BigramCount,
		Trigrams:    m.TrigramCount,
	}

	fmt.Printf("=== Lite-IME 4-Layer Verification Gate ===\n")
	fmt.Printf("Model: %s (fmt v%d, %.2f MB, load %.2f ms) | Vocab=%d Bigrams=%d Trigrams=%d\n",
		rep.ModelFile, m.FormatVersion, rep.ModelSizeMB, rep.LoadMs, rep.Vocab, rep.Bigrams, rep.Trigrams)
	if m.Meta.ModelVersion != "" {
		fmt.Printf("Meta : ver=%s | corpus=%s | smoothing=%s | pruning=%s\n",
			m.Meta.ModelVersion, m.Meta.CorpusSpec, m.Meta.Smoothing, m.Meta.Pruning)
	}
	fmt.Println()

	failed := false

	// ---------- L1: Golden Regression Suite ----------
	gb, err := os.ReadFile(*goldenPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read golden: %v\n", err)
		os.Exit(1)
	}
	var gf goldenFile
	if err := json.Unmarshal(gb, &gf); err != nil {
		fmt.Fprintf(os.Stderr, "parse golden: %v\n", err)
		os.Exit(1)
	}
	rep.GoldenTotal = len(gf.Cases)
	var goldenFails []string
	for _, gc := range gf.Cases {
		cands := eng.Decode(gc.Input)
		ok := true
		top1 := ""
		if len(cands) > 0 {
			top1 = cands[0].Text
		}
		if gc.ExpectTop1 != "" && top1 != gc.ExpectTop1 {
			ok = false
		}
		if len(gc.ExpectTop1In) > 0 {
			matched := false
			for _, w := range gc.ExpectTop1In {
				if top1 == w {
					matched = true
					break
				}
			}
			if !matched {
				ok = false
			}
		}
		if gc.ExpectTop5 != "" {
			matched := false
			for i := 0; i < len(cands) && i < 5; i++ {
				if cands[i].Text == gc.ExpectTop5 {
					matched = true
					break
				}
			}
			if !matched {
				ok = false
			}
		}
		for _, fb := range gc.ForbidTop1 {
			if top1 == fb {
				ok = false
				break
			}
		}
		if gc.MinCandidates > 0 && len(cands) < gc.MinCandidates {
			ok = false
		}
		if ok {
			rep.GoldenPass++
		} else {
			var top3 []string
			for i := 0; i < len(cands) && i < 3; i++ {
				top3 = append(top3, cands[i].Text)
			}
			goldenFails = append(goldenFails, fmt.Sprintf("  FAIL [%s] %q => top3=%v (n=%d)", gc.ID, gc.Input, top3, len(cands)))
		}
	}
	fmt.Printf("[L1 Golden] %d/%d PASS\n", rep.GoldenPass, rep.GoldenTotal)
	if len(goldenFails) > 0 {
		failed = true
		for _, f := range goldenFails {
			fmt.Println(f)
		}
	}

	// ---------- L2: Short-Word, Mixed & Abbrev Suite ----------
	sf, err := os.Open(*shortPath)
	if err == nil {
		defer sf.Close()
		type shortItem struct{ cat, in, exp string }
		byCat := map[string][]shortItem{}
		var catOrder []string
		sc := bufio.NewScanner(sf)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.Split(line, "\t")
			if len(parts) < 3 {
				continue
			}
			cat := parts[0]
			if _, ok := byCat[cat]; !ok {
				catOrder = append(catOrder, cat)
			}
			byCat[cat] = append(byCat[cat], shortItem{cat: cat, in: parts[1], exp: parts[2]})
		}
		fmt.Println("\n[L2 Short / Mixed / Abbrev]")
		for _, cat := range catOrder {
			items := byCat[cat]
			var h1, h5 int
			var lats []time.Duration
			for _, it := range items {
				ts := time.Now()
				cands := eng.Decode(it.in)
				lats = append(lats, time.Since(ts))
				if len(cands) > 0 && cands[0].Text == it.exp {
					h1++
				}
				for i := 0; i < len(cands) && i < 5; i++ {
					if cands[i].Text == it.exp {
						h5++
						break
					}
				}
			}
			sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
			dm := domainMetrics{
				Name:  cat,
				Count: len(items),
				Top1:  round2(100.0 * float64(h1) / float64(max(1, len(items)))),
				Top5:  round2(100.0 * float64(h5) / float64(max(1, len(items)))),
				P50Ms: round2(float64(lats[len(lats)*50/100].Microseconds()) / 1000.0),
				P99Ms: round2(float64(lats[len(lats)*99/100].Microseconds()) / 1000.0),
			}
			rep.ShortEval = append(rep.ShortEval, dm)
			fmt.Printf("  %-12s (%3d): Top-1=%6.2f%% | Top-5=%6.2f%% | p50=%.2fms p99=%.2fms\n",
				dm.Name, dm.Count, dm.Top1, dm.Top5, dm.P50Ms, dm.P99Ms)
		}
	}

	// ---------- L3: Multi-Domain Long-Sentence Standard Benchmarks ----------
	charPy, err1 := pinyin.LoadCharPinyin(filepath.Join(*rawDir, "pinyin.txt"))
	phrasePy, err2 := pinyin.LoadPhrasePinyin(filepath.Join(*rawDir, "large_pinyin.txt"))
	if err1 != nil || err2 != nil {
		fmt.Fprintf(os.Stderr, "missing evaluation dictionaries: %v %v\n", err1, err2)
		os.Exit(1)
	}
	if *includeDev || *devOnly {
		fmt.Println("\n[Dev Split (for hyperparameter tuning only)]")
		devSpecs := []struct {
			name  string
			sents []string
		}{
			{"dev_articles_1119", loadLines(filepath.Join(*benchDir, "dev", "public_articles_2026-11-19.eval.txt"))},
			{"dev_articles_1123", loadLines(filepath.Join(*benchDir, "dev", "public_articles_2026-11-23.eval.txt"))},
			{"dev_lccc_valid", loadLCCCSentences(filepath.Join(*benchDir, "dev", "lccc_valid.jsonl.gz"), 1000)},
		}
		for _, ds := range devSpecs {
			if len(ds.sents) == 0 {
				fmt.Fprintf(os.Stderr, "empty dev domain %s\n", ds.name)
				failed = true
				continue
			}
			dm := evalSentenceList(eng, ds.name, ds.sents, phrasePy, charPy)
			rep.DevEval = append(rep.DevEval, dm)
			fmt.Printf("  %-22s (%4d): Top-1=%6.2f%% | Top-5=%6.2f%% | CharAcc=%6.2f%% | p50=%.2fms\n",
				dm.Name, dm.Count, dm.Top1, dm.Top5, dm.CharAcc, dm.P50Ms)
		}
	}

	if !*devOnly {
		fmt.Println("\n[L3 Hold-Out Multi-Domain Eval (NEVER tune on these)]")
		evalSpecs := []struct {
			name  string
			sents []string
		}{
			{"articles_2026_12_21", loadLines(filepath.Join(*benchDir, "eval", "public_articles_2026-12-21.eval.txt"))},
			{"articles_2026_12_28", loadLines(filepath.Join(*benchDir, "eval", "public_articles_2026-12-28.eval.txt"))},
			{"zhihu_2026_11_18", loadLines(filepath.Join(*benchDir, "eval", "zhihu_hotlist_2026-11-18.eval.txt"))},
			{"lccc_chat_test", loadLCCCSentences(filepath.Join(*rawDir, "lccc_test.jsonl.gz"), 1000)},
		}
		for _, es := range evalSpecs {
			if len(es.sents) == 0 {
				fmt.Fprintf(os.Stderr, "empty holdout domain %s\n", es.name)
				failed = true
				continue
			}
			dm := evalSentenceList(eng, es.name, es.sents, phrasePy, charPy)
			rep.HoldoutEval = append(rep.HoldoutEval, dm)
			fmt.Printf("  %-22s (%4d): Top-1=%6.2f%% | Top-5=%6.2f%% | CharAcc=%6.2f%% | p50=%.2fms p99=%.2fms\n",
				dm.Name, dm.Count, dm.Top1, dm.Top5, dm.CharAcc, dm.P50Ms, dm.P99Ms)
		}
	}

	// ---------- L4: Resource Budget Checks ----------
	fmt.Println("\n[L4 Resource Budget]")
	sizeOK := rep.ModelSizeMB <= *maxSizeMB
	fmt.Printf("  Model size: %.2f MB (limit %.1f MB) => %v\n", rep.ModelSizeMB, *maxSizeMB, passStr(sizeOK))
	fmt.Printf("  Load time : %.2f ms\n", rep.LoadMs)
	if !sizeOK {
		failed = true
	}

	// ---------- Baseline Comparison ----------
	if *baselinePath != "" {
		bb, err := os.ReadFile(*baselinePath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "\nread baseline error: %v\n", err)
			os.Exit(1)
		}
		var base gateReport
		if err := json.Unmarshal(bb, &base); err != nil {
			fmt.Fprintf(os.Stderr, "\nparse baseline error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("\n[Baseline Diff vs %s (max allowed drop: %.2f%%)]\n", *baselinePath, *maxDrop)
		checkDomains := func(cur, old []domainMetrics) {
			oldMap := map[string]domainMetrics{}
			for _, d := range old {
				oldMap[d.Name] = d
			}
			for _, d := range cur {
				od, ok := oldMap[d.Name]
				if !ok {
					continue
				}
				delete(oldMap, d.Name)
				if d.Count != od.Count {
					fmt.Printf("  %s sample count changed (%d -> %d) => FAIL\n", d.Name, od.Count, d.Count)
					failed = true
				}
				d1 := d.Top1 - od.Top1
				d5 := d.Top5 - od.Top5
				dc := d.CharAcc - od.CharAcc
				status := "OK"
				slow := *maxP99Ratio > 0 && od.P99Ms > 0 && d.P99Ms/od.P99Ms > *maxP99Ratio
				if d1 < -*maxDrop || (od.Top5 > 0 && d5 < -*maxDrop) || (od.CharAcc > 0 && dc < -*maxDrop) || slow {
					status = "REGRESSION"
					failed = true
				}
				fmt.Printf("  %-22s Top-1: %+.2f%% | Top-5: %+.2f%%", d.Name, d1, d5)
				if od.CharAcc > 0 {
					fmt.Printf(" | CharAcc: %+.2f%%", dc)
				}
				if *maxP99Ratio > 0 && od.P99Ms > 0 {
					fmt.Printf(" | p99: %.2fx", d.P99Ms/od.P99Ms)
				}
				fmt.Printf(" => %s\n", status)
			}
			for name := range oldMap {
				fmt.Printf("  missing baseline domain %s => FAIL\n", name)
				failed = true
			}
		}
		checkDomains(rep.ShortEval, base.ShortEval)
		checkDomains(rep.HoldoutEval, base.HoldoutEval)
	}

	if *updateBaseline != "" {
		if err := os.MkdirAll(filepath.Dir(*updateBaseline), 0o755); err != nil {
			panic(err)
		}
		data, _ := json.MarshalIndent(rep, "", "  ")
		if err := os.WriteFile(*updateBaseline, data, 0o644); err != nil {
			panic(err)
		}
		fmt.Printf("\nBaseline snapshot saved to %s\n", *updateBaseline)
	}

	if failed {
		fmt.Println("\nGATE RESULT: FAIL")
		os.Exit(1)
	}
	fmt.Println("\nGATE RESULT: PASS")
}

func passStr(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

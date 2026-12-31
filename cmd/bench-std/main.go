package main

import (
	"bufio"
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

// Exact synonym normalization from rime-schema-compare/data/eval_synonyms.json:
// phrases: [["其它", "其他"]]
// character_groups: [["他", "她", "它"], ["的", "地", "得"]]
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
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}

func main() {
	modelPath := flag.String("model", "data/lite-ime-v2.lm", "path to .lm model")
	evalFile := flag.String("eval", "data/bench/public_articles_2026-12-28.eval.txt", "eval sentences file")
	rawDir := flag.String("raw", "data/raw", "raw dir with pinyin.txt and large_pinyin.txt")
	showMisses := flag.Int("misses", 15, "number of sample misses to print")
	eosWeight := flag.Float64("eos", -1, "override EOSWeight if >= 0")
	beamWidth := flag.Int("beam", 0, "override BeamWidth if > 0")
	flag.Parse()

	charPy, err := pinyin.LoadCharPinyin(filepath.Join(*rawDir, "pinyin.txt"))
	if err != nil {
		panic(err)
	}
	phrasePy, err := pinyin.LoadPhrasePinyin(filepath.Join(*rawDir, "large_pinyin.txt"))
	if err != nil {
		panic(err)
	}

	t0 := time.Now()
	m, err := model.LoadFile(*modelPath)
	if err != nil {
		panic(err)
	}
	loadMs := float64(time.Since(t0).Microseconds()) / 1000.0
	opts := engine.DefaultOptions()
	if *eosWeight >= 0 {
		opts.EOSWeight = *eosWeight
	}
	if *beamWidth > 0 {
		opts.BeamWidth = *beamWidth
	}
	eng := engine.New(m, opts)

	f, err := os.Open(*evalFile)
	if err != nil {
		panic(err)
	}
	defer f.Close()

	var totalSent, hit1, hit5, totalGoldChars, totalEdit int
	var sumTotal time.Duration
	var lats []time.Duration
	var misses []string

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		gold := strings.TrimSpace(sc.Text())
		if gold == "" {
			continue
		}
		syls, ok := pinyin.WordToPinyin(gold, phrasePy, charPy)
		if !ok {
			continue
		}
		py := strings.Join(syls, "")

		ts := time.Now()
		cands := eng.Decode(py)
		dt := time.Since(ts)
		sumTotal += dt
		lats = append(lats, dt)

		totalSent++
		pred := ""
		if len(cands) > 0 {
			pred = cands[0].Text
		}
		ng := normalizeEval(gold)
		np := normalizeEval(pred)
		if np == ng {
			hit1++
		} else if len(misses) < *showMisses {
			misses = append(misses, fmt.Sprintf("  %-34s => %-22s (gold: %s)", py, pred, gold))
		}
		for i := 0; i < len(cands) && i < 5; i++ {
			if normalizeEval(cands[i].Text) == ng {
				hit5++
				break
			}
		}
		gr := []rune(ng)
		pr := []rune(np)
		totalGoldChars += len(gr)
		totalEdit += levenshtein(gr, pr)
	}

	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	sentAcc := 100.0 * float64(hit1) / float64(totalSent)
	sentTop5 := 100.0 * float64(hit5) / float64(totalSent)
	charAcc := 100.0 * float64(totalGoldChars-totalEdit) / float64(totalGoldChars)

	fmt.Printf("=== Standard Benchmark (rime-schema-compare protocol) ===\n")
	fmt.Printf("Model    : %s (%.2f MB, load %.2f ms)\n", filepath.Base(*modelPath), float64(m.SizeBytes())/1024/1024, loadMs)
	fmt.Printf("Corpus   : %s (%d sentences, %d chars)\n", filepath.Base(*evalFile), totalSent, totalGoldChars)
	fmt.Printf("整句 Top-1: %d/%d (%.2f%%)\n", hit1, totalSent, sentAcc)
	fmt.Printf("整句 Top-5: %d/%d (%.2f%%)\n", hit5, totalSent, sentTop5)
	fmt.Printf("文字正确率: %.2f%% (Levenshtein edit=%d / %d)\n", charAcc, totalEdit, totalGoldChars)
	if len(lats) > 0 {
		fmt.Printf("逐句解码 : total=%.1f ms | p50=%.2f ms | p95=%.2f ms | p99=%.2f ms\n",
			float64(sumTotal.Microseconds())/1000.0,
			float64(lats[len(lats)*50/100].Microseconds())/1000.0,
			float64(lats[len(lats)*95/100].Microseconds())/1000.0,
			float64(lats[len(lats)*99/100].Microseconds())/1000.0)
	}
	if len(misses) > 0 {
		fmt.Println("Sample misses:")
		for _, s := range misses {
			fmt.Println(s)
		}
	}
	fmt.Println()
}

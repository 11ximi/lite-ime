// Command rank-eval constructs reproducible word-level replays from dev sources only.
// Labels are dictionary-segmented text, not human keystroke or preference logs.
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"sort"
	"strings"
	"unicode"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/shuangpin"
)

type sample struct {
	kind, input, target string
	scheme              shuangpin.SchemeName
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func validation(word string) bool {
	h := fnv.New32a()
	h.Write([]byte(word))
	return h.Sum32()%5 == 0
}

func corpus(dict map[string][]string) (map[string]int, map[string]int) {
	words, clauses := map[string]int{}, map[string]int{}
	add := func(line string) {
		for _, part := range strings.FieldsFunc(line, func(r rune) bool { return !unicode.Is(unicode.Han, r) }) {
			r := []rune(part)
			if len(r) >= 4 && len(r) <= 12 {
				clauses[part]++
			}
			for len(r) > 0 {
				n := min(len(r), 6)
				for n > 1 && len(dict[string(r[:n])]) != n {
					n--
				}
				words[string(r[:n])]++
				r = r[n:]
			}
		}
	}
	for _, name := range []string{"public_articles_2026-11-19.eval.txt", "public_articles_2026-11-23.eval.txt", "lccc_valid.jsonl.gz"} {
		f, err := os.Open("data/benchmarks/dev/" + name)
		check(err)
		sc := bufio.NewScanner(f)
		chat := strings.HasSuffix(name, ".gz")
		if chat {
			gz, err := gzip.NewReader(f)
			check(err)
			defer gz.Close()
			sc = bufio.NewScanner(gz)
		}
		for sc.Scan() {
			if !chat {
				add(sc.Text())
				continue
			}
			var lines []string
			check(json.Unmarshal(sc.Bytes(), &lines))
			for _, s := range lines {
				add(strings.ReplaceAll(s, " ", ""))
			}
		}
		check(sc.Err())
		check(f.Close())
	}
	return words, clauses
}

func sortedKeys(freq map[string]int) []string {
	keys := make([]string, 0, len(freq))
	for k := range freq {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if freq[a] == freq[b] {
			return a < b
		}
		return freq[a] > freq[b]
	})
	return keys
}

func encode(s *shuangpin.Scheme) map[string]string {
	codes := map[string]string{}
	for a := 'a'; a <= 'z'; a++ {
		for _, b := range "abcdefghijklmnopqrstuvwxyz;" {
			pair := string([]rune{a, b})
			for _, syl := range s.DecodePair(pair) {
				if codes[syl] == "" {
					codes[syl] = pair
				}
			}
		}
	}
	return codes
}

func samples(m *model.Model, limit int, extended bool) []sample {
	dict, err := pinyin.LoadPhrasePinyin("data/raw/large_pinyin.txt")
	check(err)
	words, clauses := corpus(dict)
	chars, err := pinyin.LoadCharPinyin("data/raw/pinyin.txt")
	check(err)
	var cases []sample
	counts := map[string]int{}
	add := func(kind, in, w string, n int) {
		if counts[kind] < n {
			cases = append(cases, sample{kind, in, w, shuangpin.SchemeFull})
			counts[kind]++
		}
	}
	schemes := []shuangpin.SchemeName{shuangpin.SchemeXiaohe, shuangpin.SchemeZRM, shuangpin.SchemeMS}
	var codes []map[string]string
	for _, name := range schemes {
		s, err := shuangpin.Get(name)
		check(err)
		codes = append(codes, encode(s))
	}
	for _, w := range sortedKeys(words) {
		syls, ok := pinyin.WordToPinyin(w, dict, chars)
		if !ok || len(syls) == 0 {
			continue
		}
		full := strings.Join(syls, "")
		if len(syls) == 1 {
			add("single", full, w, 500)
			continue
		}
		if counts["full"] >= limit {
			continue
		}
		abbr := strings.ReplaceAll(pinyin.InitialKey(syls), "'", "")
		add("full", full, w, limit)
		add("abbr", abbr, w, limit)
		add("mixed", syls[0]+abbr[1:], w, limit)
		var digraph strings.Builder
		for _, s := range syls {
			if strings.HasPrefix(s, "sh") || strings.HasPrefix(s, "zh") || strings.HasPrefix(s, "ch") {
				digraph.WriteString(s[:2])
			} else {
				digraph.WriteByte(s[0])
			}
		}
		if digraph.String() != abbr {
			add("digraph", digraph.String(), w, 500)
		}
		if !extended {
			continue
		}
		if len(m.LookupPinyin("$"+abbr, 1, nil)) > 0 {
			add("en-conflict", abbr, w, 300)
		}
		for i := 1; i < len(full); i++ {
			if full[i] != full[i-1] {
				b := []byte(full)
				b[i], b[i-1] = b[i-1], b[i]
				add("typo", string(b), w, 500)
				break
			}
		}
		for i, name := range schemes {
			var input strings.Builder
			for _, s := range syls {
				input.WriteString(codes[i][s])
			}
			if input.Len() == 2*len(syls) && counts[string(name)] < 500 {
				cases = append(cases, sample{string(name), input.String(), w, name})
				counts[string(name)]++
			}
		}
	}
	for _, w := range sortedKeys(clauses) {
		if counts["clause"] >= 500 {
			break
		}
		if syls, ok := pinyin.WordToPinyin(w, dict, chars); ok {
			add("clause", strings.Join(syls, ""), w, 500)
			if extended {
				init := strings.ReplaceAll(pinyin.InitialKey(syls), "'", "")
				add("clause-abbr", init, w, 500)
				add("clause-mixed", syls[0]+init[1:], w, 500)
			}
		}
	}
	return cases
}

type metrics struct{ n, one, five, corrected, broken, missing, indexHits, recovered, lost int }

func rank(c []engine.Candidate, target string) int {
	for j, v := range c {
		if v.Text == target && v.IsFull {
			return j + 1
		}
	}
	return 0
}
func (r *metrics) add(old, current int) {
	r.n++
	if old == 0 && current != 0 {
		r.recovered++
	}
	if old != 0 && current == 0 {
		r.lost++
	}
	if current == 1 {
		r.one++
		if old != 1 {
			r.corrected++
		}
	} else if old == 1 {
		r.broken++
	}
	if current > 0 && current <= 5 {
		r.five++
	}
	if current == 0 {
		r.missing++
	}
}

func evaluate(m, reference *model.Model, cases []sample, fit bool, prior float64) {
	opts := engine.DefaultOptions()
	opts.Rerank.LexicalPrior = 0
	opts.Rerank.MissingPairPen = 0
	opts.InitialsFallback = false
	if reference == nil {
		reference = m
	} else {
		opts.InitialsFallback = true
	}
	base := engine.New(reference, opts)
	candidate := engine.DefaultOptions()
	candidate.Rerank.LexicalPrior = prior
	live := engine.New(m, candidate)
	var scheme shuangpin.SchemeName
	type point struct{ prior, pen float64 }
	var grid []point
	if fit {
		for _, prior := range []float64{0, .125, .25, .5, .75, 1} {
			for _, pen := range []float64{0, -.125, -.25, -.5, -1} {
				grid = append(grid, point{prior, pen})
			}
		}
	} else {
		grid = []point{{live.Options().Rerank.LexicalPrior, live.Options().Rerank.MissingPairPen}}
	}
	totals := make([]metrics, len(grid))
	domains := map[string]*metrics{}
	for _, tc := range cases {
		if fit && validation(tc.target) {
			continue
		}
		if scheme != tc.scheme {
			check(base.SetScheme(tc.scheme))
			check(live.SetScheme(tc.scheme))
			scheme = tc.scheme
		}
		before := base.Decode(tc.input)
		old := rank(before, tc.target)
		if !fit {
			key := tc.kind
			if validation(tc.target) {
				key = "check/" + key
			} else {
				key = "dev/" + key
			}
			if domains[key] == nil {
				domains[key] = new(metrics)
			}
			r := domains[key]
			r.add(old, rank(live.Decode(tc.input), tc.target))
			if tc.kind == "abbr" && old == 0 {
				for _, id := range m.LookupInitials(strings.Join(strings.Split(tc.input, ""), "'"), 0, nil) {
					if m.Word(id) == tc.target {
						r.indexHits++
						break
					}
				}
			}
			continue
		}
		// Replay the top window on the dev subset. Exclude English placement and
		// corrections from the approximation. The final check uses real Decode.
		if len(before) == 0 || len(before[0].WordIDs) == 0 || tc.kind == "typo" {
			continue
		}
		var features [engine.RerankLimit]engine.RankFeatures
		count := 0
		for i, c := range before[:min(len(before), len(features))] {
			if !c.IsFull || len(c.WordIDs) == 0 {
				break
			}
			features[i] = engine.ExtractFeatures(m, c)
			if pinyin.IsFullSyllable(tc.input) {
				features[i].LexicalPrior = 0
			}
			count++
		}
		for j, g := range grid {
			top := -1e30
			best := ""
			for i, f := range features[:count] {
				v := before[i].Score + f.LexicalPrior*g.prior + f.MissingPairs*g.pen
				if v > top {
					best, top = before[i].Text, v
				}
			}
			k := 0
			if best == tc.target {
				k = 1
			}
			totals[j].add(old, k)
		}
	}
	if fit {
		for i, p := range grid {
			r := totals[i]
			fmt.Printf("prior=%5.3f pair=%6.3f top1=%d/%d corrected=%d broken=%d\n", p.prior, p.pen, r.one, r.n, r.corrected, r.broken)
		}
		return
	}
	var keys []string
	for k := range domains {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Printf("%s vs %s initial index keys=%d\n", m.Meta.ModelVersion, reference.Meta.ModelVersion, m.InitKeyCount)
	for _, k := range keys {
		r := domains[k]
		fmt.Printf("%-19s n=%4d top1=%4d top5=%4d corrected=%3d broken=%3d missing=%3d index_only=%3d recovered=%3d lost=%3d\n", k, r.n, r.one, r.five, r.corrected, r.broken, r.missing, r.indexHits, r.recovered, r.lost)
	}
}

func main() {
	path := flag.String("model", "data/lite-ime-v10.lm", "language model")
	calibrate := flag.Bool("calibrate", false, "estimate rank strength using only the development subset")
	compare := flag.String("compare", "", "optional reference model with its default decoder")
	limit := flag.Int("words", 3000, "maximum distinct multi-character words")
	fit := flag.Bool("fit", false, "compare global rank features on dev only")
	extended := flag.Bool("extended", false, "include Chinese/English collisions, typos and three shuangpin schemes")
	prior := flag.Float64("prior", engine.DefaultOptions().Rerank.LexicalPrior, "trial lexical prior for replay")
	flag.Parse()
	m, err := model.LoadFile(*path)
	check(err)
	if *calibrate {
		calibrateRank(m, samples(m, *limit, *extended))
		return
	}
	var ref *model.Model
	if *compare != "" {
		if *fit {
			log.Fatal("-fit requires a single model")
		}
		ref, err = model.LoadFile(*compare)
		check(err)
	}
	evaluate(m, ref, samples(m, *limit, *extended), *fit, *prior)
}

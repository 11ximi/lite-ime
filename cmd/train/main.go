package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

const (
	numShards   = 16
	maxWordRune = 4
	// Strict temporal cutoff (2026-11-15 00:00:00 UTC) to guarantee zero leakage into 2026-11-18 & 2026-12-28 benchmarks.
	zhihuCutoffUnix = int64(1794700800)
)

type corpusSource struct {
	path   string
	kind   string // "clue", "lccc", "zhihu", "zhihu_qa"
	weight uint32
}

// segDict supports fast DAG Viterbi word segmentation.
type segDict struct {
	logProb map[string]float64
	prefix  map[string]bool
	minLP   float64
}

func newSegDict(wordFreq map[string]float64) *segDict {
	total := 0.0
	for _, f := range wordFreq {
		total += f
	}
	if total <= 0 {
		total = 1
	}
	logTotal := math.Log(total)
	sd := &segDict{
		logProb: make(map[string]float64, len(wordFreq)),
		prefix:  make(map[string]bool, len(wordFreq)*2),
		minLP:   math.Log(0.5) - logTotal - 2.0,
	}
	for w, f := range wordFreq {
		if f <= 0 {
			f = 0.5
		}
		sd.logProb[w] = math.Log(f) - logTotal
		runes := []rune(w)
		for i := 1; i <= len(runes); i++ {
			sd.prefix[string(runes[:i])] = true
		}
	}
	return sd
}

func (sd *segDict) segment(runes []rune, out []string) []string {
	n := len(runes)
	if n == 0 {
		return out[:0]
	}
	var dpBuf [256]float64
	var nextBuf [256]int
	var dp []float64
	var nextIdx []int
	if n+1 <= len(dpBuf) {
		dp = dpBuf[:n+1]
		nextIdx = nextBuf[:n+1]
	} else {
		dp = make([]float64, n+1)
		nextIdx = make([]int, n+1)
	}
	dp[n] = 0
	for i := n - 1; i >= 0; i-- {
		c := string(runes[i : i+1])
		lp, ok := sd.logProb[c]
		if !ok {
			lp = sd.minLP
		}
		best := lp + dp[i+1]
		bestJ := i + 1

		maxJ := i + maxWordRune
		if maxJ > n {
			maxJ = n
		}
		for j := i + 2; j <= maxJ; j++ {
			sub := string(runes[i:j])
			if !sd.prefix[sub] {
				break
			}
			if wlp, ok := sd.logProb[sub]; ok {
				cand := wlp + dp[j]
				if cand > best {
					best = cand
					bestJ = j
				}
			}
		}
		dp[i] = best
		nextIdx[i] = bestJ
	}
	out = out[:0]
	for i := 0; i < n; {
		j := nextIdx[i]
		if j <= i {
			j = i + 1
		}
		out = append(out, string(runes[i:j]))
		i = j
	}
	return out
}

func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF)
}

func isAllCJK(s string) bool {
	n := 0
	for _, r := range s {
		if !isCJK(r) {
			return false
		}
		n++
	}
	return n > 0
}

func isPureASCIIAlpha(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

func loadT2S(path string) (map[rune]rune, map[rune]bool) {
	t2s := make(map[rune]rune, 5000)
	tradOnly := make(map[rune]bool, 5000)
	f, err := os.Open(path)
	if err != nil {
		return t2s, tradOnly
	}
	defer f.Close()

	type pair struct {
		t    rune
		sAll []rune
	}
	var pairs []pair
	simpTargets := make(map[rune]bool, 5000)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		tr := []rune(strings.TrimSpace(parts[0]))
		if len(tr) != 1 {
			continue
		}
		fields := strings.Fields(parts[1])
		var sAll []rune
		for _, fl := range fields {
			sr := []rune(fl)
			if len(sr) == 1 {
				sAll = append(sAll, sr[0])
				simpTargets[sr[0]] = true
			}
		}
		if len(sAll) > 0 {
			pairs = append(pairs, pair{t: tr[0], sAll: sAll})
		}
	}
	for _, p := range pairs {
		selfInTargets := false
		for _, s := range p.sAll {
			if s == p.t {
				selfInTargets = true
				break
			}
		}
		if !selfInTargets && !simpTargets[p.t] {
			t2s[p.t] = p.sAll[0]
			tradOnly[p.t] = true
		}
	}
	// Additional non-mainland variant pronouns to keep Simplified candidates crisp
	for r, rep := range map[rune]rune{'妳': '你', '伱': '你', '牠': '它'} {
		t2s[r] = rep
		tradOnly[r] = true
	}
	return t2s, tradOnly
}

type readingWeight struct {
	key    string
	syls   []string
	weight float64
}

type wanxiangEntry struct {
	word        string
	totalWeight float64
	readings    []readingWeight
}

func loadRimeDict(path string, isSingleChar bool, tradOnly map[rune]bool, out map[string]*wanxiangEntry) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 256*1024), 4*1024*1024)
	inBody := false
	loaded := 0
	for sc.Scan() {
		line := sc.Text()
		if !inBody {
			if strings.TrimSpace(line) == "..." {
				inBody = true
			}
			continue
		}
		if line == "" || line[0] == '#' {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		word := strings.TrimSpace(parts[0])
		if !isAllCJK(word) {
			continue
		}
		runes := []rune(word)
		rl := len(runes)
		if isSingleChar && rl != 1 {
			continue
		}
		if !isSingleChar && (rl < 2 || rl > maxWordRune) {
			continue
		}
		hasTrad := false
		for _, r := range runes {
			if tradOnly[r] {
				hasTrad = true
				break
			}
		}
		if hasTrad {
			continue
		}

		pyFields := strings.Fields(strings.TrimSpace(parts[1]))
		if len(pyFields) != rl {
			continue
		}
		syls := make([]string, rl)
		valid := true
		for i, pf := range pyFields {
			ns := pinyin.NormalizeSyllable(pf)
			if !pinyin.IsValidSyllable(ns) {
				valid = false
				break
			}
			syls[i] = ns
		}
		if !valid {
			continue
		}

		w := 10.0
		if len(parts) >= 3 {
			if v, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil && v >= 0 {
				w = v
			}
		}
		if w <= 0 {
			w = 1
		}

		key := strings.Join(syls, "'")
		ent, ok := out[word]
		if !ok {
			ent = &wanxiangEntry{word: word}
			out[word] = ent
		}
		ent.totalWeight += w
		merged := false
		for i := range ent.readings {
			if ent.readings[i].key == key {
				ent.readings[i].weight += w
				merged = true
				break
			}
		}
		if !merged {
			ent.readings = append(ent.readings, readingWeight{key: key, syls: syls, weight: w})
		}
		loaded++
	}
	return loaded, sc.Err()
}

type enEntry struct {
	word   string
	lower  string
	weight float64
}

func loadEnglishDict(path string, maxWords int) ([]enEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	bestByLower := make(map[string]enEntry, 60000)
	sc := bufio.NewScanner(f)
	inBody := false
	for sc.Scan() {
		line := sc.Text()
		if !inBody {
			if strings.TrimSpace(line) == "..." {
				inBody = true
			}
			continue
		}
		if line == "" || line[0] == '#' {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		word := strings.TrimSpace(parts[0])
		if len(word) < 2 || len(word) > 24 || !isPureASCIIAlpha(word) {
			continue
		}
		w := 10.0
		if len(parts) >= 3 {
			if v, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil && v > 0 {
				w = v
			}
		}
		lo := strings.ToLower(word)
		if prev, ok := bestByLower[lo]; !ok || w > prev.weight {
			bestByLower[lo] = enEntry{word: word, lower: lo, weight: w}
		}
	}

	essentials := map[string]string{
		"ok": "ok", "bug": "bug", "api": "API", "sdk": "SDK", "cli": "CLI", "gui": "GUI",
		"cpu": "CPU", "gpu": "GPU", "ram": "RAM", "ssd": "SSD", "wifi": "WiFi", "app": "App",
		"ios": "iOS", "android": "Android", "pdf": "PDF", "ppt": "PPT", "url": "URL", "sql": "SQL",
		"ssh": "SSH", "git": "git", "github": "GitHub", "gitlab": "GitLab", "vscode": "VSCode",
		"docker": "Docker", "golang": "Golang", "python": "Python", "rust": "Rust", "java": "Java",
		"linux": "Linux", "windows": "Windows", "macos": "macOS", "ubuntu": "Ubuntu",
		"react": "React", "vue": "Vue", "nextjs": "Next.js", "typescript": "TypeScript",
		"javascript": "JavaScript", "json": "JSON", "yaml": "YAML", "http": "HTTP", "https": "HTTPS",
		"html": "HTML", "css": "CSS", "npm": "npm", "pip": "pip", "ai": "AI", "llm": "LLM",
		"chatgpt": "ChatGPT", "claude": "Claude", "gemini": "Gemini", "wechat": "WeChat",
		"iphone": "iPhone", "ipad": "iPad", "macbook": "MacBook", "excel": "Excel", "word": "Word",
		"hello": "hello", "thanks": "thanks", "sorry": "sorry", "please": "please", "update": "update",
		"install": "install", "config": "config", "server": "server", "client": "client",
	}
	for lo, display := range essentials {
		if cur, ok := bestByLower[lo]; ok {
			if cur.weight < 50000 {
				cur.weight = 50000
			}
			cur.word = display
			bestByLower[lo] = cur
		} else {
			bestByLower[lo] = enEntry{word: display, lower: lo, weight: 50000}
		}
	}

	list := make([]enEntry, 0, len(bestByLower))
	for _, e := range bestByLower {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].weight != list[j].weight {
			return list[i].weight > list[j].weight
		}
		return list[i].lower < list[j].lower
	})
	if len(list) > maxWords {
		list = list[:maxWords]
	}
	return list, sc.Err()
}

func extractClauses(text string, stripSpaceBetweenCJK bool, t2s map[rune]rune, emit func([]rune)) {
	var buf []rune
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if isCJK(r) {
			if sr, ok := t2s[r]; ok {
				r = sr
			}
			buf = append(buf, r)
		} else if stripSpaceBetweenCJK && (r == ' ' || r == '\t') && len(buf) > 0 && i+1 < len(runes) && isCJK(runes[i+1]) {
			continue
		} else {
			if len(buf) >= 2 {
				emit(buf)
			}
			buf = buf[:0]
		}
	}
	if len(buf) >= 2 {
		emit(buf)
	}
}

type workBatch struct {
	kind   string
	weight uint32
	lines  []string
}

func streamCorpus(sources []corpusSource, ch chan<- workBatch) {
	defer close(ch)
	const batchLines = 2000

	for _, src := range sources {
		if _, err := os.Stat(src.path); err != nil {
			panic(err)
		}
		fmt.Printf("  [read] %s (kind=%s, weight=%d)\n", filepath.Base(src.path), src.kind, src.weight)

		var reader io.Reader
		var closer func()

		if strings.HasSuffix(src.path, ".zst") {
			cmd := exec.Command("zstdcat", src.path)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				panic(fmt.Errorf("zstdcat pipe %s: %w", src.path, err))
			}
			if err := cmd.Start(); err != nil {
				panic(fmt.Errorf("zstdcat start %s: %w", src.path, err))
			}
			reader = stdout
			closer = func() {
				if err := cmd.Wait(); err != nil {
					panic(fmt.Errorf("%s: %w", src.path, err))
				}
			}
		} else {
			f, err := os.Open(src.path)
			if err != nil {
				panic(err)
			}
			if strings.HasSuffix(src.path, ".gz") {
				gzr, err := gzip.NewReader(f)
				if err != nil {
					f.Close()
					panic(err)
				}
				reader = gzr
				closer = func() { gzr.Close(); f.Close() }
			} else {
				reader = f
				closer = func() { f.Close() }
			}
		}

		sc := bufio.NewScanner(reader)
		sc.Buffer(make([]byte, 256*1024), 8*1024*1024)

		batch := workBatch{kind: src.kind, weight: src.weight, lines: make([]string, 0, batchLines)}
		for sc.Scan() {
			line := sc.Text()
			if len(line) < 6 {
				continue
			}
			batch.lines = append(batch.lines, line)
			if len(batch.lines) >= batchLines {
				ch <- batch
				batch = workBatch{kind: src.kind, weight: src.weight, lines: make([]string, 0, batchLines)}
			}
		}
		if len(batch.lines) > 0 {
			ch <- batch
		}
		if err := sc.Err(); err != nil {
			panic(fmt.Errorf("%s: %w", src.path, err))
		}
		closer()
	}
}

func parseBatchClauses(b workBatch, t2s map[rune]rune, emit func([]rune)) {
	switch b.kind {
	case "lccc":
		var utts []string
		for _, line := range b.lines {
			utts = utts[:0]
			if err := json.Unmarshal([]byte(line), &utts); err != nil {
				continue
			}
			for _, u := range utts {
				extractClauses(u, true, t2s, emit)
			}
		}
	case "zhihu":
		var rec struct {
			Instruction string `json:"instruction"`
			Input       string `json:"input"`
			Output      string `json:"output"`
		}
		for _, line := range b.lines {
			rec.Instruction, rec.Input, rec.Output = "", "", ""
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				continue
			}
			if rec.Instruction != "" {
				extractClauses(rec.Instruction, false, t2s, emit)
			}
			if rec.Input != "" {
				extractClauses(rec.Input, false, t2s, emit)
			}
			if rec.Output != "" {
				extractClauses(rec.Output, false, t2s, emit)
			}
		}
	case "zhihu_qa":
		var rec struct {
			Title       string `json:"question_title"`
			Content     string `json:"content"`
			CreatedTime int64  `json:"created_time"`
		}
		for _, line := range b.lines {
			rec.Title, rec.Content, rec.CreatedTime = "", "", 0
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				continue
			}
			// Enforce strict temporal cutoff to avoid any test leakage
			if rec.CreatedTime >= zhihuCutoffUnix {
				continue
			}
			if rec.Title != "" {
				extractClauses(rec.Title, false, t2s, emit)
			}
			if rec.Content != "" {
				extractClauses(rec.Content, false, t2s, emit)
			}
		}
	default:
		for _, line := range b.lines {
			extractClauses(line, false, t2s, emit)
		}
	}
}

type bigramShard struct {
	mu sync.Mutex
	m  map[uint64]uint32
}

type trigramShard struct {
	mu sync.Mutex
	m  map[uint64]uint32
}

func packBi(w1, w2 uint32) uint64 {
	return (uint64(w1) << 32) | uint64(w2)
}

func packTri(w1, w2, w3 uint32) uint64 {
	return (uint64(w1) << 36) | (uint64(w2) << 18) | uint64(w3)
}

type sketchShard struct {
	mu sync.Mutex
	s  *twoBitSketch
}

func main() {
	rawDir := flag.String("raw", "data/raw", "raw data directory")
	outPath := flag.String("out", "data/lite-ime-v5.lm", "output binary model path")
	modelVer := flag.String("model-ver", "v5", "model version tag recorded in .lm metadata")
	maxVocab := flag.Int("max-vocab", 200000, "maximum vocabulary size (<=262143)")
	segTop23 := flag.Int("seg-top23", 90000, "two/three-character dictionary entries used for initial segmentation")
	segTop4 := flag.Int("seg-top4", 8000, "four-character dictionary entries used for initial segmentation")
	lexBoost := flag.Float64("lex-boost", 0.15, "boost for lexicon-only words without corpus counts")
	addDiming := flag.Int("add-diming", 0, "append top N Wanxiang place names as extra lexicon entries without changing LM counts")
	maxEnWords := flag.Int("max-en", 15000, "maximum English words for mixed typing")
	maxBigrams := flag.Int("max-bigrams", 3200000, "maximum pruned bigrams to keep")
	maxTrigrams := flag.Int("max-trigrams", 3200000, "maximum pruned trigrams to keep")
	minBiCount := flag.Uint("min-bi-count", 3, "minimum unweighted raw occurrence count for bigrams")
	minTriCount := flag.Uint("min-tri-count", 4, "minimum unweighted raw occurrence count for trigrams")
	clueWeight := flag.Uint("clue-weight", 1, "domain weight for CLUE general/news slices")
	zhihuWeight := flag.Uint("zhihu-weight", 2, "domain weight for Zhihu Q&A slices")
	lcccWeight := flag.Uint("lccc-weight", 2, "domain weight for LCCC conversational dialogue")
	knMix := flag.Float64("kn-mix", 0.90, "unigram Kneser-Ney continuation ratio (0.90 = 90% KN + 10% MLE)")
	workers := flag.Int("workers", runtime.NumCPU(), "number of parallel workers")
	lexicon := flag.Bool("lexicon-prior", false, "store independent normalized lexicon frequencies for reranking")
	flag.Parse()
	if *modelVer == "v6" {
		if filepath.Base(*outPath) == "lite-ime-v5.lm" {
			panic("specify a separate -out path for v6")
		}
		if _, err := os.Lstat(*outPath); !os.IsNotExist(err) {
			panic("v6 output must be a new file")
		}
	}

	t0 := time.Now()
	fmt.Printf("=== Lite-IME Statistical 3-gram LM Trainer %s (Atomic Seg + Exact MKN + 2-Bit Sketch) ===\n", *modelVer)
	fmt.Printf("Workers: %d | MaxVocab: %d | MaxEN: %d | MaxBigrams: %d | MaxTrigrams: %d | KnMix: %.2f\n\n",
		*workers, *maxVocab, *maxEnWords, *maxBigrams, *maxTrigrams, *knMix)

	// 1. Load OpenCC T2S + Wanxiang core dictionaries (NO obscure diming override)
	fmt.Println("[1/7] Loading OpenCC T2S & compact Wanxiang core lexicons...")
	t2s, tradOnly := loadT2S(filepath.Join(*rawDir, "TSCharacters.txt"))

	wxDir := filepath.Join(*rawDir, "wanxiang")
	wxChars := make(map[string]*wanxiangEntry, 15000)
	wxWords := make(map[string]*wanxiangEntry, 1600000)

	nZi, err := loadRimeDict(filepath.Join(wxDir, "zi.dict.yaml"), true, tradOnly, wxChars)
	if err != nil {
		panic(err)
	}
	nJichu, err := loadRimeDict(filepath.Join(wxDir, "jichu.dict.yaml"), false, tradOnly, wxWords)
	if err != nil {
		panic(err)
	}
	nDuoyin, _ := loadRimeDict(filepath.Join(wxDir, "duoyin.dict.yaml"), false, tradOnly, wxWords)
	enWords, err := loadEnglishDict(filepath.Join(wxDir, "en.dict.yaml"), *maxEnWords)
	if err != nil {
		fmt.Printf("  [warn] en.dict.yaml: %v\n", err)
	}

	// Build ATOMIC segmentation dictionary (excluding compositional 3..4-char clauses from BOTH Pass-1 and Pass-2!)
	// Compositional phrases (e.g. 我记得, 你知道, 不知道, 有什么, 没关系) remain in wxWords so they still enter
	// the vocabulary & SyllableTrie as lexicon-only lookup entries without starving atomic bigram/trigram counts!
	nonAtomic := make(map[string]bool, 32000)
	type wxRank struct {
		word   string
		weight float64
		rlen   int
	}
	var list23, list4 []wxRank
	for w, ent := range wxWords {
		rl := len([]rune(w))
		if rl >= 3 && isCompositionalPhrase(w, wxWords) {
			nonAtomic[w] = true
			continue
		}
		if rl == 2 || rl == 3 {
			list23 = append(list23, wxRank{word: w, weight: ent.totalWeight, rlen: rl})
		} else if rl == 4 {
			list4 = append(list4, wxRank{word: w, weight: ent.totalWeight, rlen: rl})
		}
	}
	sort.Slice(list23, func(i, j int) bool {
		if list23[i].weight == list23[j].weight {
			return list23[i].word < list23[j].word
		}
		return list23[i].weight > list23[j].weight
	})
	sort.Slice(list4, func(i, j int) bool {
		if list4[i].weight == list4[j].weight {
			return list4[i].word < list4[j].word
		}
		return list4[i].weight > list4[j].weight
	})
	if len(list23) > *segTop23 {
		list23 = list23[:*segTop23]
	}
	if len(list4) > *segTop4 {
		list4 = list4[:*segTop4]
	}

	seedFreq := make(map[string]float64, len(wxChars)+len(list23)+len(list4))
	for w, ent := range wxChars {
		seedFreq[w] = ent.totalWeight
	}
	for _, r := range list23 {
		seedFreq[r.word] = r.weight
	}
	for _, r := range list4 {
		seedFreq[r.word] = r.weight
	}
	list23, list4 = nil, nil

	fmt.Printf("  Loaded Wanxiang: zi=%d, jichu=%d, duoyin=%d, atomicSeg=%d, nonAtomicExcluded=%d, en=%d (%.1fs)\n\n",
		nZi, nJichu, nDuoyin, len(seedFreq), len(nonAtomic), len(enWords), time.Since(t0).Seconds())

	// Build corpus source list with strict temporal cutoff & zero holdout files
	var sources []corpusSource
	for i := 1; i <= 12; i++ {
		sources = append(sources, corpusSource{
			path:   filepath.Join(*rawDir, fmt.Sprintf("clue_part%d.txt", i)),
			kind:   "clue",
			weight: uint32(*clueWeight),
		})
	}
	sources = append(sources,
		corpusSource{path: filepath.Join(*rawDir, "zhihu_qa_1.jsonl.zst"), kind: "zhihu_qa", weight: uint32(*zhihuWeight)},
		corpusSource{path: filepath.Join(*rawDir, "zhihu_qa_2.jsonl.zst"), kind: "zhihu_qa", weight: uint32(*zhihuWeight)},
		corpusSource{path: filepath.Join(*rawDir, "zhihu_10k.json"), kind: "zhihu", weight: uint32(*zhihuWeight)},
		corpusSource{path: filepath.Join(*rawDir, "lccc_train.jsonl.gz"), kind: "lccc", weight: uint32(*lcccWeight)},
	)

	// 2. Pass 1: Parallel atomic segmentation & word counting
	t1 := time.Now()
	fmt.Println("[2/7] Pass 1: T2S cleaning, atomic segmentation & word counting...")
	sd1 := newSegDict(seedFreq)
	ch1 := make(chan workBatch, *workers*4)
	go streamCorpus(sources, ch1)

	var pass1Clauses atomic.Uint64
	var pass1Tokens atomic.Uint64
	localCounts := make([]map[string]uint64, *workers)
	var wg sync.WaitGroup
	for i := 0; i < *workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cm := make(map[string]uint64, 120000)
			var segBuf []string
			var cCount, tCount uint64
			for batch := range ch1 {
				w := uint64(batch.weight)
				parseBatchClauses(batch, t2s, func(clause []rune) {
					cCount++
					segBuf = sd1.segment(clause, segBuf)
					tCount += uint64(len(segBuf))
					for _, tok := range segBuf {
						cm[tok] += w
					}
				})
			}
			localCounts[idx] = cm
			pass1Clauses.Add(cCount)
			pass1Tokens.Add(tCount)
		}(i)
	}
	wg.Wait()

	wordCounts := make(map[string]uint64, 200000)
	for _, cm := range localCounts {
		for k, v := range cm {
			wordCounts[k] += v
		}
	}
	localCounts = nil
	sd1 = nil
	seedFreq = nil
	runtime.GC()
	fmt.Printf("  Pass 1 done: clauses=%d, tokens=%d, uniqueWords=%d (%.1fs)\n\n",
		pass1Clauses.Load(), pass1Tokens.Load(), len(wordCounts), time.Since(t1).Seconds())

	// 3. Build finalized vocabulary (reserving English slots BEFORE capping Chinese so English is never dropped!)
	t2 := time.Now()
	fmt.Println("[3/7] Building finalized Simplified + English vocabulary...")
	type wordCand struct {
		word     string
		corpus   uint64
		wxWeight float64
		rlen     uint8
		isEn     bool
		enLower  string
		inSeg    bool
		readings []readingWeight
	}

	var singles []wordCand
	for w, ent := range wxChars {
		cc := wordCounts[w]
		if cc == 0 && ent.totalWeight < 30 {
			continue
		}
		singles = append(singles, wordCand{
			word:     w,
			corpus:   cc,
			wxWeight: ent.totalWeight,
			rlen:     1,
			inSeg:    true,
			readings: ent.readings,
		})
	}
	sort.Slice(singles, func(i, j int) bool {
		if singles[i].corpus != singles[j].corpus {
			return singles[i].corpus > singles[j].corpus
		}
		if singles[i].wxWeight == singles[j].wxWeight {
			return singles[i].word < singles[j].word
		}
		return singles[i].wxWeight > singles[j].wxWeight
	})
	if len(singles) > 9000 {
		singles = singles[:9000]
	}

	// Pass-2 segmentation keeps ONLY atomic words with corpus count >= 10 (never re-admits nonAtomic!).
	// High-weight nonAtomic phrases (我记得, 你知道, 不知道...) & rare Wanxiang words enter extraMultis (inSeg=false)
	// so SyllableTrie still recalls them directly while Pass-2 preserves pure atomic N-gram counts.
	var segMultis []wordCand
	var extraMultis []wordCand
	for w, ent := range wxWords {
		cc := wordCounts[w]
		rl := uint8(len([]rune(w)))
		if !nonAtomic[w] && cc >= 10 {
			segMultis = append(segMultis, wordCand{
				word:     w,
				corpus:   cc,
				wxWeight: ent.totalWeight,
				rlen:     rl,
				inSeg:    true,
				readings: ent.readings,
			})
		} else if ent.totalWeight >= 400 && rl <= 4 {
			extraMultis = append(extraMultis, wordCand{
				word:     w,
				corpus:   0, // lexicon-only
				wxWeight: ent.totalWeight,
				rlen:     rl,
				inSeg:    false,
				readings: ent.readings,
			})
		}
	}
	sort.Slice(segMultis, func(i, j int) bool {
		if segMultis[i].corpus != segMultis[j].corpus {
			return segMultis[i].corpus > segMultis[j].corpus
		}
		if segMultis[i].wxWeight == segMultis[j].wxWeight {
			return segMultis[i].word < segMultis[j].word
		}
		return segMultis[i].wxWeight > segMultis[j].wxWeight
	})
	sort.Slice(extraMultis, func(i, j int) bool {
		if extraMultis[i].wxWeight == extraMultis[j].wxWeight {
			return extraMultis[i].word < extraMultis[j].word
		}
		return extraMultis[i].wxWeight > extraMultis[j].wxWeight
	})

	// Hard cap honoring model.MaxVocabID AND guaranteeing English slots are never silently truncated!
	vocabLimit := *maxVocab
	if vocabLimit > model.MaxVocabID+1 {
		vocabLimit = model.MaxVocabID + 1
	}
	maxMulti := vocabLimit - 2 - len(singles) - len(enWords)
	if maxMulti < 0 {
		maxMulti = 0
	}
	if len(segMultis) > maxMulti {
		segMultis = segMultis[:maxMulti]
	}
	remain := maxMulti - len(segMultis)
	if remain > 0 && len(extraMultis) > remain {
		extraMultis = extraMultis[:remain]
	} else if remain <= 0 {
		extraMultis = nil
	}

	zhWords := make([]wordCand, 0, len(singles)+len(segMultis)+len(extraMultis))
	zhWords = append(zhWords, singles...)
	zhWords = append(zhWords, segMultis...)
	zhWords = append(zhWords, extraMultis...)
	sort.Slice(zhWords, func(i, j int) bool {
		if zhWords[i].corpus != zhWords[j].corpus {
			return zhWords[i].corpus > zhWords[j].corpus
		}
		if zhWords[i].wxWeight == zhWords[j].wxWeight {
			return zhWords[i].word < zhWords[j].word
		}
		return zhWords[i].wxWeight > zhWords[j].wxWeight
	})

	allWords := make([]wordCand, 0, len(zhWords)+len(enWords))
	allWords = append(allWords, zhWords...)
	for _, ee := range enWords {
		allWords = append(allWords, wordCand{
			word:     ee.word,
			wxWeight: ee.weight,
			rlen:     uint8(len(ee.word)),
			isEn:     true,
			enLower:  ee.lower,
		})
	}
	var placeCount int
	if *addDiming > 0 {
		existing := make(map[string]bool, len(allWords))
		for _, wc := range allWords {
			existing[wc.word] = true
		}
		placeMap := make(map[string]*wanxiangEntry)
		if _, err := loadRimeDict(filepath.Join(wxDir, "diming.dict.yaml"), false, tradOnly, placeMap); err != nil {
			fmt.Printf("  [warn] diming.dict.yaml: %v\n", err)
		}
		var places []wordCand
		for w, ent := range placeMap {
			if existing[w] {
				continue
			}
			places = append(places, wordCand{
				word:     w,
				corpus:   0,
				wxWeight: ent.totalWeight,
				rlen:     uint8(len([]rune(w))),
				inSeg:    false,
				readings: ent.readings,
			})
		}
		sort.Slice(places, func(i, j int) bool {
			if places[i].wxWeight == places[j].wxWeight {
				return places[i].word < places[j].word
			}
			return places[i].wxWeight > places[j].wxWeight
		})
		room := model.MaxVocabID + 1 - (len(allWords) + 2)
		n := min(*addDiming, len(places), room)
		if n > 0 {
			places = places[:n]
			allWords = append(allWords, places...)
			placeCount = n
		}
	}
	fmt.Printf("  Appended place lexicon entries: %d\n", placeCount)

	vocabSize := len(allWords) + 2
	wordToID := make(map[string]uint32, len(zhWords))
	vocabWords := make([]string, vocabSize)
	vocabCharLen := make([]uint8, vocabSize)
	vocabWxWeight := make([]float64, vocabSize)
	vocabIsEn := make([]bool, vocabSize)
	vocabEnLower := make([]string, vocabSize)
	vocabReadings := make([][]readingWeight, vocabSize)
	vocabWords[model.BOSWordID] = "<BOS>"
	vocabWords[model.EOSWordID] = "<EOS>"

	// Pass-2 segmenter uses ONLY atomic inSeg words with their Pass-1 corpus counts!
	pass2Freq := make(map[string]float64, len(singles)+len(segMultis))
	for i, wc := range allWords {
		id := uint32(i + 2)
		vocabWords[id] = wc.word
		vocabCharLen[id] = wc.rlen
		vocabWxWeight[id] = wc.wxWeight
		vocabIsEn[id] = wc.isEn
		vocabEnLower[id] = wc.enLower
		vocabReadings[id] = wc.readings
		if !wc.isEn {
			wordToID[wc.word] = id
			if wc.inSeg {
				f := float64(wc.corpus)
				if f < 1 {
					f = 1
				}
				pass2Freq[wc.word] = f
			}
		}
	}
	fmt.Printf("  Final vocab=%d (singles=%d, atomicSeg=%d, lexiconCoverage=%d, english=%d) (%.1fs)\n\n",
		vocabSize, len(singles), len(segMultis), len(extraMultis), len(enWords), time.Since(t2).Seconds())

	wxChars = nil
	wxWords = nil
	nonAtomic = nil
	wordCounts = nil
	singles = nil
	segMultis = nil
	extraMultis = nil
	zhWords = nil
	allWords = nil
	enWords = nil
	runtime.GC()

	sd2 := newSegDict(pass2Freq)
	pass2Freq = nil

	// 4. Pass 2a: Exact Unigram + Bit-Packed Bigram counting + 64 MB 2-bit Trigram Sketch (ZERO mid-pruning!)
	t3 := time.Now()
	fmt.Println("[4/7] Pass 2a: Counting exact 1/2-grams (unweighted+weighted) & building 64 MB 2-bit trigram sketch...")

	var biShards [numShards]bigramShard
	var sketchShards [numShards]sketchShard
	// 16 shards x 16M 2-bit slots (4 MB each) = 64 MB total sketch!
	const slotsPerSketch = uint64(1 << 24)
	for s := 0; s < numShards; s++ {
		biShards[s].m = make(map[uint64]uint32, 300000)
		sketchShards[s].s = newTwoBitSketch(slotsPerSketch)
	}
	uniCounts := make([]uint64, vocabSize)
	var uniMu sync.Mutex

	ch2a := make(chan workBatch, *workers*4)
	go streamCorpus(sources, ch2a)
	var totalPass2Clauses atomic.Uint64

	for i := 0; i < *workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			localUni := make([]uint64, vocabSize)
			var localBi [numShards]map[uint64]uint32
			var localSk [numShards][]uint64
			for s := 0; s < numShards; s++ {
				localBi[s] = make(map[uint64]uint32, 4096)
				localSk[s] = make([]uint64, 0, 8192)
			}
			var segBuf []string
			var idBuf []uint32
			var clauses uint64

			flushBi := func(s int) {
				if len(localBi[s]) == 0 {
					return
				}
				sh := &biShards[s]
				sh.mu.Lock()
				for k, v := range localBi[s] {
					sh.m[k] = mergePackedCount(sh.m[k], v)
				}
				sh.mu.Unlock()
				clear(localBi[s])
			}
			flushSk := func(s int) {
				if len(localSk[s]) == 0 {
					return
				}
				sh := &sketchShards[s]
				sh.mu.Lock()
				for _, tk := range localSk[s] {
					sh.s.Add(tk)
				}
				sh.mu.Unlock()
				localSk[s] = localSk[s][:0]
			}

			for batch := range ch2a {
				wt := batch.weight
				parseBatchClauses(batch, t2s, func(clause []rune) {
					clauses++
					segBuf = sd2.segment(clause, segBuf)
					idBuf = idBuf[:0]
					for _, tok := range segBuf {
						if id, ok := wordToID[tok]; ok {
							idBuf = append(idBuf, id)
						} else {
							for _, r := range tok {
								if cid, ok := wordToID[string(r)]; ok {
									idBuf = append(idBuf, cid)
								}
							}
						}
					}
					if len(idBuf) == 0 {
						return
					}
					localUni[model.BOSWordID] += uint64(wt)
					localUni[model.EOSWordID] += uint64(wt)
					prev2 := ^uint32(0)
					prev1 := model.BOSWordID
					for _, cur := range idBuf {
						localUni[cur] += uint64(wt)
						bs := prev1 & (numShards - 1)
						bk := packBi(prev1, cur)
						localBi[bs][bk] = addPackedCount(localBi[bs][bk], wt)
						if prev2 != ^uint32(0) {
							ts := prev2 & (numShards - 1)
							localSk[ts] = append(localSk[ts], packTri(prev2, prev1, cur))
						}
						prev2 = prev1
						prev1 = cur
					}
					bs := prev1 & (numShards - 1)
					bkEnd := packBi(prev1, model.EOSWordID)
					localBi[bs][bkEnd] = addPackedCount(localBi[bs][bkEnd], wt)
					if prev2 != ^uint32(0) {
						ts := prev2 & (numShards - 1)
						localSk[ts] = append(localSk[ts], packTri(prev2, prev1, model.EOSWordID))
					}
				})
				for s := 0; s < numShards; s++ {
					if len(localBi[s]) >= 30000 {
						flushBi(s)
					}
					if len(localSk[s]) >= 16384 {
						flushSk(s)
					}
				}
			}
			for s := 0; s < numShards; s++ {
				flushBi(s)
				flushSk(s)
			}
			uniMu.Lock()
			for id, c := range localUni {
				uniCounts[id] += c
			}
			uniMu.Unlock()
			totalPass2Clauses.Add(clauses)
		}()
	}
	wg.Wait()

	biMaps := make([]map[uint64]uint32, numShards)
	var rawBiTotal int
	for s := 0; s < numShards; s++ {
		biMaps[s] = biShards[s].m
		rawBiTotal += len(biMaps[s])
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Printf("  Pass 2a done: clauses=%d, rawBigrams=%d, heapAlloc=%.0fMB (%.1fs)\n\n",
		totalPass2Clauses.Load(), rawBiTotal, float64(ms.HeapAlloc)/1024/1024, time.Since(t3).Seconds())

	// 5. Compute Exact MKN Unigrams + Bigrams & Post-Prune Renormalization, then FREE biShards before Pass 2b!
	t4 := time.Now()
	fmt.Println("[5/7] Computing exact MKN bigrams & post-prune backoff renormalization...")
	cfg := mknConfig{
		LexBoost:    *lexBoost,
		VocabSize:   vocabSize,
		IsEn:        vocabIsEn,
		WxWeight:    vocabWxWeight,
		UniCounts:   uniCounts,
		KnMix:       *knMix,
		MinBiRaw:    uint32(*minBiCount),
		MinTriRaw:   uint32(*minTriCount),
		MaxBigrams:  *maxBigrams,
		MaxTrigrams: *maxTrigrams,
	}
	biRes := buildMKNBigrams(cfg, biMaps)
	for s := 0; s < numShards; s++ {
		biShards[s].m = nil
		biMaps[s] = nil
	}
	runtime.GC()
	fmt.Printf("  MKN Bigrams: kept=%d (from %d raw), D1=%.3f D2=%.3f D3+=%.3f (%.1fs)\n",
		len(biRes.Bigrams), rawBiTotal, biRes.D1, biRes.D2, biRes.D3, time.Since(t4).Seconds())

	// Atomicity Report: verify key compositional phrases recovered real atomic bigram probabilities!
	fmt.Println("  [Atomicity Check] Key atomic transitions:")
	for _, pair := range [][2]string{{"我", "记得"}, {"你", "知道"}, {"不", "知道"}, {"有", "什么"}, {"没", "关系"}} {
		id1, ok1 := wordToID[pair[0]]
		id2, ok2 := wordToID[pair[1]]
		if ok1 && ok2 {
			if idx, ok := biRes.KeptBiIdx[packBi(id1, id2)]; ok {
				fmt.Printf("    %s -> %s : log10P=%.3f (kept bigram)\n", pair[0], pair[1], biRes.Bigrams[idx].LogProb)
			} else {
				boLP := math.Log10(biRes.UniAlpha[id1] * biRes.UniProb[id2])
				fmt.Printf("    %s -> %s : log10P=%.3f (backed off)\n", pair[0], pair[1], boLP)
			}
		}
	}
	fmt.Println()

	// 6. Pass 2b: Exact Trigram counting for kept parent bigrams using 2-bit sketch singleton filter (ZERO mid-prune!)
	t5 := time.Now()
	fmt.Println("[6/7] Pass 2b: Counting exact trigrams (sketch-filtered singletons, ZERO mid-prune corruption)...")
	numBi := len(biRes.Bigrams)
	singletonWeighted := make([]float64, numBi)
	singletonN1 := make([]uint32, numBi)
	var singletonGt1 atomic.Uint64
	var singMu sync.Mutex

	var triShards [numShards]trigramShard
	for s := 0; s < numShards; s++ {
		triShards[s].m = make(map[uint64]uint32, 350000)
	}

	ch2b := make(chan workBatch, *workers*4)
	go streamCorpus(sources, ch2b)

	for i := 0; i < *workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var localTri [numShards]map[uint64]uint32
			for s := 0; s < numShards; s++ {
				localTri[s] = make(map[uint64]uint32, 8192)
			}
			localSingWt := make([]float64, numBi)
			localSingN1 := make([]uint32, numBi)
			var localGt1 uint64
			var segBuf []string
			var idBuf []uint32

			flushTri := func(s int) {
				if len(localTri[s]) == 0 {
					return
				}
				sh := &triShards[s]
				sh.mu.Lock()
				for k, v := range localTri[s] {
					sh.m[k] = mergePackedCount(sh.m[k], v)
				}
				sh.mu.Unlock()
				clear(localTri[s])
			}

			for batch := range ch2b {
				wt := batch.weight
				parseBatchClauses(batch, t2s, func(clause []rune) {
					segBuf = sd2.segment(clause, segBuf)
					idBuf = idBuf[:0]
					for _, tok := range segBuf {
						if id, ok := wordToID[tok]; ok {
							idBuf = append(idBuf, id)
						} else {
							for _, r := range tok {
								if cid, ok := wordToID[string(r)]; ok {
									idBuf = append(idBuf, cid)
								}
							}
						}
					}
					if len(idBuf) == 0 {
						return
					}
					prev2 := ^uint32(0)
					prev1 := model.BOSWordID
					for idx := 0; idx <= len(idBuf); idx++ {
						var cur uint32
						if idx < len(idBuf) {
							cur = idBuf[idx]
						} else {
							cur = model.EOSWordID
						}
						if prev2 != ^uint32(0) {
							if biIdx, ok := biRes.KeptBiIdx[packBi(prev2, prev1)]; ok {
								ts := prev2 & (numShards - 1)
								tk := packTri(prev2, prev1, cur)
								if sketchShards[ts].s.MinCount(tk) <= 1 {
									// Exact singleton: record exact mass & N1 without allocating map entry!
									localSingWt[biIdx] += float64(wt)
									localSingN1[biIdx]++
									localGt1++
								} else {
									localTri[ts][tk] = addPackedCount(localTri[ts][tk], wt)
								}
							}
						}
						prev2 = prev1
						prev1 = cur
					}
				})
				for s := 0; s < numShards; s++ {
					if len(localTri[s]) >= 60000 {
						flushTri(s)
					}
				}
			}
			for s := 0; s < numShards; s++ {
				flushTri(s)
			}
			singMu.Lock()
			for idx, c := range localSingN1 {
				if c > 0 {
					singletonN1[idx] += c
					singletonWeighted[idx] += localSingWt[idx]
				}
			}
			singMu.Unlock()
			singletonGt1.Add(localGt1)
		}()
	}
	wg.Wait()

	sd2 = nil
	wordToID = nil
	for s := 0; s < numShards; s++ {
		sketchShards[s].s = nil
	}
	triMaps := make([]map[uint64]uint32, numShards)
	var rawTriStored int
	for s := 0; s < numShards; s++ {
		triMaps[s] = triShards[s].m
		rawTriStored += len(triMaps[s])
	}
	runtime.ReadMemStats(&ms)
	fmt.Printf("  Pass 2b done: storedNonSingletonTri=%d, exactSketchSingletons=%d, heapAlloc=%.0fMB (%.1fs)\n",
		rawTriStored, singletonGt1.Load(), float64(ms.HeapAlloc)/1024/1024, time.Since(t5).Seconds())

	triCands, d3_1, d3_2, d3_3 := buildMKNTrigrams(cfg, biRes, triMaps, singletonWeighted, singletonN1, singletonGt1.Load())
	for s := 0; s < numShards; s++ {
		triShards[s].m = nil
		triMaps[s] = nil
	}
	singletonWeighted = nil
	singletonN1 = nil
	runtime.GC()

	maxBiErr, maxTriErr := verifyNormalization(vocabSize, vocabIsEn, biRes, triCands, 64)
	normRep := formatNormReport(maxBiErr, maxTriErr)
	fmt.Printf("  MKN Trigrams: kept=%d, D1=%.3f D2=%.3f D3+=%.3f | NormCheck: %s\n\n",
		len(triCands), d3_1, d3_2, d3_3, normRep)

	// 7. Build empirical-penalty Pinyin, Initials & English indexes & write binary model
	t6 := time.Now()
	fmt.Println("[7/7] Building pinyin/initials/English indexes & writing binary model...")
	pyMap := make(map[string][]model.PinyinPosting, vocabSize)
	initMap := make(map[string][]uint32, 120000)

	for id := 2; id < vocabSize; id++ {
		if vocabIsEn[id] {
			key := "$" + vocabEnLower[id]
			pyMap[key] = append(pyMap[key], model.PinyinPosting{
				WordID:  uint32(id),
				Penalty: 0.0,
			})
			continue
		}
		reads := vocabReadings[id]
		if len(reads) == 0 {
			continue
		}
		maxRW := 0.0
		for _, rw := range reads {
			if rw.weight > maxRW {
				maxRW = rw.weight
			}
		}
		if maxRW <= 0 {
			maxRW = 1
		}
		for _, rw := range reads {
			pen := math.Log10(rw.weight / maxRW)
			if pen < -3.0 {
				pen = -3.0
			}
			pyMap[rw.key] = append(pyMap[rw.key], model.PinyinPosting{
				WordID:  uint32(id),
				Penalty: pen,
			})
		}
		// Cover ALL 2..4-char Chinese words (removed legacy id < 95000 cutoff!)
		if vocabCharLen[id] >= 2 && vocabCharLen[id] <= 4 {
			bestIdx := 0
			for i := 1; i < len(reads); i++ {
				if reads[i].weight > reads[bestIdx].weight {
					bestIdx = i
				}
			}
			ik := pinyin.InitialKey(reads[bestIdx].syls)
			if *lexicon || len(initMap[ik]) < 24 {
				initMap[ik] = append(initMap[ik], uint32(id))
			}
		}
	}

	var lexTotal float64
	if *lexicon {
		for id := 2; id < vocabSize; id++ {
			if !vocabIsEn[id] {
				lexTotal += vocabWxWeight[id]
			}
		}
	}
	buildVocab := make([]model.BuildVocab, vocabSize)
	for id := 0; id < vocabSize; id++ {
		buildVocab[id] = model.BuildVocab{
			Word:    vocabWords[id],
			CharLen: vocabCharLen[id],
			LogProb: biRes.UniLogProb[id],
			Backoff: biRes.UniBackoff[id],
		}
		if lexTotal > 0 && !vocabIsEn[id] && vocabWxWeight[id] > 0 {
			buildVocab[id].LexiconLogProb = math.Log10(vocabWxWeight[id] / lexTotal)
		}
	}

	buildPy := make([]model.BuildPinyinKey, 0, len(pyMap))
	for k, posts := range pyMap {
		sort.Slice(posts, func(i, j int) bool {
			si := biRes.UniLogProb[posts[i].WordID] + posts[i].Penalty
			sj := biRes.UniLogProb[posts[j].WordID] + posts[j].Penalty
			if si == sj {
				return posts[i].WordID < posts[j].WordID
			}
			return si > sj
		})
		maxP := 40
		if !strings.ContainsRune(k, '\'') && !strings.HasPrefix(k, "$") {
			maxP = 120
		}
		if len(posts) > maxP {
			posts = posts[:maxP]
		}
		buildPy = append(buildPy, model.BuildPinyinKey{Key: k, Postings: posts})
	}
	pyMap = nil

	buildInit := make([]model.BuildInitKey, 0, len(initMap))
	for k, ids := range initMap {
		sort.Slice(ids, func(i, j int) bool {
			if biRes.UniLogProb[ids[i]] == biRes.UniLogProb[ids[j]] {
				return ids[i] < ids[j]
			}
			return biRes.UniLogProb[ids[i]] > biRes.UniLogProb[ids[j]]
		})
		if len(ids) > 16 {
			ids = ids[:16]
		}
		buildInit = append(buildInit, model.BuildInitKey{Key: k, WordIDs: ids})
	}
	initMap = nil

	d2_1, d2_2, d2_3 := biRes.D1, biRes.D2, biRes.D3
	buildBi := make([]model.BuildBigram, len(biRes.Bigrams))
	for i, bc := range biRes.Bigrams {
		buildBi[i] = model.BuildBigram{
			W1:      bc.W1,
			W2:      bc.W2,
			LogProb: bc.LogProb,
			Backoff: bc.Backoff,
		}
	}
	biRes = nil

	buildTri := make([]model.BuildTrigram, len(triCands))
	for i, tc := range triCands {
		buildTri[i] = model.BuildTrigram{
			W1:      tc.W1,
			W2:      tc.W2,
			W3:      tc.W3,
			LogProb: tc.LogProb,
		}
	}
	triCands = nil

	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		panic(err)
	}
	gitRev := ""
	if out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output(); err == nil {
		gitRev = strings.TrimSpace(string(out))
	}
	bd := &model.BuildData{
		Meta: model.Metadata{
			ModelVersion: *modelVer,
			TrainedAt:    time.Now().UTC().Format(time.RFC3339),
			GitCommit:    gitRev,
			CorpusSpec:   fmt.Sprintf("atomic-%s:clue12(w=%d)+zhihu_qa2+10k(w=%d)+lccc_train(w=%d),lexicon_prior=%t", *modelVer, *clueWeight, *zhihuWeight, *lcccWeight, *lexicon),
			Smoothing:    fmt.Sprintf("exact-MKN-3level(kn=%.2f,D2=%.2f/%.2f/%.2f,D3=%.2f/%.2f/%.2f,%s)", *knMix, d2_1, d2_2, d2_3, d3_1, d3_2, d3_3, normRep),
			Pruning:      "exact-2bit-sketch+pointwise-gain+post-prune-aligned-backoff-renorm",
		},
		Vocab:      buildVocab,
		PinyinKeys: buildPy,
		InitKeys:   buildInit,
		Bigrams:    buildBi,
		Trigrams:   buildTri,
	}
	if err := model.WriteFile(*outPath, bd); err != nil {
		panic(err)
	}
	fi, _ := os.Stat(*outPath)
	runtime.ReadMemStats(&ms)
	fmt.Printf("  Model written: %s (%.2f MB, peakSys=%.0fMB) (%.1fs)\n",
		*outPath, float64(fi.Size())/1024/1024, float64(ms.Sys)/1024/1024, time.Since(t6).Seconds())
	fmt.Printf("=== Training finished in %.1fs ===\n", time.Since(t0).Seconds())
}

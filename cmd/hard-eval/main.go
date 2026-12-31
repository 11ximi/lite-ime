// Command hard-eval runs the independent realistic evaluation snapshots in
// testdata/hard. These are synthetic-label diagnostics, not parameter fitting
// sets and not human keystroke logs.
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
)

type row struct {
	ID, Group, Domain, Source, Context, Text string
	Syls                                     []string
	ChunkLens                                []int
}

type entity struct {
	Kind, Text, Input, Source string
	Syls                      []string
}

type metric struct {
	Name    string  `json:"name"`
	N       int     `json:"n"`
	Top1    int     `json:"top1"`
	Top5    int     `json:"top5"`
	InList  int     `json:"in_list"`
	CharAcc float64 `json:"char_acc"`
	MRR     float64 `json:"mrr"`
	P50Ms   float64 `json:"p50_ms"`
	P95Ms   float64 `json:"p95_ms"`
	P99Ms   float64 `json:"p99_ms"`
	MaxMs   float64 `json:"max_ms"`
}

type acc struct {
	name              string
	n, top1, top5, in int
	edits, chars      int
	rr                float64
	lats              []time.Duration
}

func (a *acc) observe(cands []engine.Candidate, target string, lat time.Duration) int {
	a.n++
	a.lats = append(a.lats, lat)
	rank := 0
	for i, c := range cands {
		if c.IsFull && c.Text == target {
			rank = i + 1
			break
		}
	}
	if rank == 1 {
		a.top1++
	}
	if rank > 0 && rank <= 5 {
		a.top5++
	}
	if rank > 0 && rank <= 45 {
		a.in++
		a.rr += 1 / float64(rank)
	}
	pred := ""
	if len(cands) > 0 {
		pred = cands[0].Text
	}
	dist := editDistance([]rune(pred), []rune(target))
	a.edits += dist
	a.chars += utf8.RuneCountInString(target)
	return rank
}

func (a *acc) metric(domain string) metric {
	lname := domain
	if a.name != "" && domain == "" {
		lname = a.name
	}
	m := metric{Name: lname, N: a.n, Top1: a.top1, Top5: a.top5, InList: a.in}
	if a.n > 0 {
		m.MRR = round(a.rr / float64(a.n))
	}
	if a.chars > 0 {
		m.CharAcc = round(100 * float64(a.chars-a.edits) / float64(a.chars))
	}
	if len(a.lats) > 0 {
		ls := append([]time.Duration(nil), a.lats...)
		sort.Slice(ls, func(i, j int) bool { return ls[i] < ls[j] })
		ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
		pct := func(p float64) float64 {
			i := int(float64(len(ls)-1) * p)
			return ms(ls[i])
		}
		m.P50Ms, m.P95Ms, m.P99Ms, m.MaxMs = round(pct(.50)), round(pct(.95)), round(pct(.99)), round(ms(ls[len(ls)-1]))
	}
	return m
}

func round(v float64) float64 { return float64(int(v*100+0.5)) / 100 }

func editDistance(a, b []rune) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			cur[j] = v
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}

func readClauses(path string) ([]row, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.Comma = '\t'
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("empty clause file")
	}
	var out []row
	for i, rec := range records[1:] {
		if len(rec) < 8 {
			return nil, fmt.Errorf("clause row %d has %d columns", i+2, len(rec))
		}
		x := row{ID: rec[0], Group: rec[1], Domain: rec[2], Source: rec[3], Context: rec[4], Text: rec[5]}
		x.Syls = strings.Fields(rec[6])
		if utf8.RuneCountInString(x.Text) != len(x.Syls) {
			return nil, fmt.Errorf("%s: %d chars, %d syllables", x.ID, utf8.RuneCountInString(x.Text), len(x.Syls))
		}
		for _, s := range strings.Split(rec[7], ",") {
			n, err := strconv.Atoi(s)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("%s: bad chunk lens %q", x.ID, rec[7])
			}
			x.ChunkLens = append(x.ChunkLens, n)
		}
		out = append(out, x)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func readEntities(path string) ([]entity, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.Comma = '\t'
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	var out []entity
	for i, rec := range records[1:] {
		if len(rec) < 5 {
			return nil, fmt.Errorf("entity row %d has %d columns", i+2, len(rec))
		}
		syls := strings.Fields(rec[4])
		if len(syls) != utf8.RuneCountInString(rec[1]) {
			return nil, fmt.Errorf("entity %q: syllable mismatch", rec[1])
		}
		out = append(out, entity{Kind: rec[0], Text: rec[1], Input: rec[2], Source: rec[3], Syls: syls})
	}
	return out, nil
}

type failure struct {
	Mode, Domain, Target, Input, Top1 string
	Rank                              int
	Context                           string
}

func initialKey(syls []string) string {
	var b strings.Builder
	for _, s := range syls {
		if s == "" {
			continue
		}
		b.WriteByte(s[0])
	}
	return b.String()
}

func typoSwap(input string) (string, bool) {
	b := []byte(input)
	if len(b) < 2 {
		return "", false
	}
	h := fnv.New32a()
	h.Write([]byte(input))
	start := int(h.Sum32()) % (len(b) - 1)
	for off := 0; off < len(b)-1; off++ {
		i := (start + off) % (len(b) - 1)
		if b[i] != b[i+1] {
			c := append([]byte(nil), b...)
			c[i], c[i+1] = c[i+1], c[i]
			return string(c), true
		}
	}
	return "", false
}

func main() {
	modelPath := flag.String("model", "data/lite-ime-v10.lm", "language model")
	corpusPath := flag.String("corpus", "testdata/hard/clauses.tsv", "hard evaluation corpus")
	entityPath := flag.String("entities", "testdata/hard/entities.tsv", "hard entity list")
	examples := flag.Int("examples", 3, "failure examples per mode/domain")
	jsonPath := flag.String("json", "", "optional JSON report output")
	flag.Parse()

	m, err := model.LoadFile(*modelPath)
	if err != nil {
		log.Fatal(err)
	}
	rows, err := readClauses(*corpusPath)
	if err != nil {
		log.Fatal(err)
	}
	entities, err := readEntities(*entityPath)
	if err != nil {
		log.Fatal(err)
	}
	e := engine.New(m, engine.DefaultOptions())
	e.WarmUp()
	fmt.Printf("hard-eval model=%s (%s, %.2f MB) rows=%d entities=%d\n", *modelPath, m.Meta.ModelVersion, float64(m.SizeBytes())/1024/1024, len(rows), len(entities))

	domainAcc := map[string]*acc{}
	allClause := &acc{name: "all clauses"}
	lengthAcc := map[string]*acc{}
	lengthBuckets := []struct {
		name     string
		min, max int
	}{{"2-4", 2, 4}, {"5-8", 5, 8}, {"9-14", 9, 14}, {"15-24", 15, 24}, {"25+", 25, 1 << 30}}
	getDomain := func(domain string) *acc {
		if domainAcc[domain] == nil {
			domainAcc[domain] = &acc{}
		}
		return domainAcc[domain]
	}
	getLength := func(n int) *acc {
		name := "25+"
		for _, b := range lengthBuckets {
			if n >= b.min && n <= b.max {
				name = b.name
				break
			}
		}
		if lengthAcc[name] == nil {
			lengthAcc[name] = &acc{name: name}
		}
		return lengthAcc[name]
	}

	// Whole clauses and grouped sentences.
	type groupData struct {
		id, domain, source, context string
		text                        []rune
		syls                        []string
	}
	var groups []*groupData
	groupIndex := map[string]*groupData{}
	allGroup := &acc{name: "all groups"}
	groupDomain := map[string]*acc{}
	for _, r := range rows {
		_ = r
	}
	failClause := map[string][]failure{}
	failGroup := map[string][]failure{}
	for _, r := range rows {
		input := strings.Join(r.Syls, "")
		t0 := time.Now()
		cands := e.Decode(input)
		lat := time.Since(t0)
		rank := allClause.observe(cands, r.Text, lat)
		getDomain(r.Domain).observe(cands, r.Text, lat)
		getLength(utf8.RuneCountInString(r.Text)).observe(cands, r.Text, lat)
		if rank != 1 && len(failClause[r.Domain]) < *examples {
			top1 := ""
			if len(cands) > 0 {
				top1 = cands[0].Text
			}
			failClause[r.Domain] = append(failClause[r.Domain], failure{"clause", r.Domain, r.Text, input, top1, rank, r.Source})
		}
		g := groupIndex[r.Group]
		if g == nil {
			g = &groupData{id: r.Group, domain: r.Domain, source: r.Source, context: r.Context}
			groupIndex[r.Group] = g
			groups = append(groups, g)
		}
		g.text = append(g.text, []rune(r.Text)...)
		g.syls = append(g.syls, r.Syls...)
	}
	for _, g := range groups {
		target := string(g.text)
		if utf8.RuneCountInString(target) < 3 {
			continue
		}
		input := strings.Join(g.syls, "")
		t0 := time.Now()
		cands := e.Decode(input)
		lat := time.Since(t0)
		rank := allGroup.observe(cands, target, lat)
		if groupDomain[g.domain] == nil {
			groupDomain[g.domain] = &acc{}
		}
		groupDomain[g.domain].observe(cands, target, lat)
		if rank != 1 && len(failGroup[g.domain]) < *examples {
			top1 := ""
			if len(cands) > 0 {
				top1 = cands[0].Text
			}
			failGroup[g.domain] = append(failGroup[g.domain], failure{"group", g.domain, target, input, top1, rank, g.source})
		}
	}

	// Phrase chunks and fixed 2-char chunks.
	wordChunks := map[string]*acc{}
	wordChunkOverall := &acc{name: "word chunks"}
	fixed2Domain := map[string]*acc{}
	fixed2Overall := &acc{name: "fixed2 chunks"}
	recon := map[string]struct {
		n, exact, edits, chars int
	}{}
	reconCtx := map[string]struct {
		n, exact, edits, chars int
	}{}
	reconAdd := func(m map[string]struct {
		n, exact, edits, chars int
	}, domain, target, pred string) {
		x := m[domain]
		x.n++
		if target == pred {
			x.exact++
		}
		x.edits += editDistance([]rune(pred), []rune(target))
		x.chars += utf8.RuneCountInString(target)
		m[domain] = x
	}
	ctxWordOverall := &acc{name: "word chunks + context"}
	ctxWordDomain := map[string]*acc{}
	ctxFixedOverall := &acc{name: "fixed2 chunks + context"}
	ctxFixedDomain := map[string]*acc{}
	ctxWordCorr, ctxWordBrk, ctxFixedCorr, ctxFixedBrk := 0, 0, 0, 0
	ctxSess := e.NewSession()
	intialsAcc := map[string]*acc{}
	mixedAcc := map[string]*acc{}
	initByLen := map[int]*acc{}
	mixedByLen := map[int]*acc{}
	typoOverall := &acc{name: "typo"}
	typoDomain := map[string]*acc{}
	typoClean := &acc{name: "clean chunks (typo subset)"}
	typoBroken, typoRecovered, typoTotal := 0, 0, 0
	failChunk := map[string][]failure{}
	failFixed2 := map[string][]failure{}
	failInit := map[string][]failure{}
	failMixed := map[string][]failure{}
	failTypo := map[string][]failure{}

	clauseAccForMode := func(m map[string]*acc, domain string) *acc {
		if m[domain] == nil {
			m[domain] = &acc{}
		}
		return m[domain]
	}
	for _, r := range rows {
		runes := []rune(r.Text)
		addFailure := func(m map[string][]failure, mode string, cands []engine.Candidate, target, input string, rank int) {
			if rank == 1 || len(m[r.Domain]) >= *examples {
				return
			}
			top1 := ""
			if len(cands) > 0 {
				top1 = cands[0].Text
			}
			m[r.Domain] = append(m[r.Domain], failure{mode, r.Domain, target, input, top1, rank, r.Source})
		}
		// Word chunks.
		var predChunks, predChunksCtx strings.Builder
		var ctx []uint32
		off := 0
		var cleanPairs [][2]string
		for _, cl := range r.ChunkLens {
			if off+cl > len(runes) {
				break
			}
			target := string(runes[off : off+cl])
			syls := r.Syls[off : off+cl]
			input := strings.Join(syls, "")
			cands := e.Decode(input)
			rank := wordChunkOverall.observe(cands, target, 0)
			clauseAccForMode(wordChunks, r.Domain).observe(cands, target, 0)
			addFailure(failChunk, "chunk", cands, target, input, rank)
			if len(cands) > 0 {
				predChunks.WriteString(cands[0].Text)
			}
			cleanPairs = append(cleanPairs, [2]string{input, target})
			hot := ctxSess.UpdateWithContext(input, nil, ctx)
			hotRank := ctxWordOverall.observe(hot, target, 0)
			if ctxWordDomain[r.Domain] == nil {
				ctxWordDomain[r.Domain] = &acc{}
			}
			ctxWordDomain[r.Domain].observe(hot, target, 0)
			if rank == 1 && hotRank != 1 {
				ctxWordBrk++
			} else if rank != 1 && hotRank == 1 {
				ctxWordCorr++
			}
			if len(hot) > 0 {
				predChunksCtx.WriteString(hot[0].Text)
				for _, id := range hot[0].WordIDs {
					if id >= 2 {
						ctx = append(ctx, id)
					}
				}
				if len(ctx) > 2 {
					ctx = ctx[len(ctx)-2:]
				}
			}
			off += cl
		}
		reconAdd(recon, r.Domain, r.Text, predChunks.String())
		reconAdd(reconCtx, r.Domain, r.Text, predChunksCtx.String())

		// Fixed 2-char chunks (last chunk may be 1 char).
		ctx = nil
		var pred2, pred2Ctx strings.Builder
		for off := 0; off < len(runes); off += 2 {
			end := min(off+2, len(runes))
			target := string(runes[off:end])
			input := strings.Join(r.Syls[off:end], "")
			cands := e.Decode(input)
			rank := fixed2Overall.observe(cands, target, 0)
			if fixed2Domain[r.Domain] == nil {
				fixed2Domain[r.Domain] = &acc{}
			}
			fixed2Domain[r.Domain].observe(cands, target, 0)
			addFailure(failFixed2, "fixed2", cands, target, input, rank)
			if len(cands) > 0 {
				pred2.WriteString(cands[0].Text)
			}
			hot := ctxSess.UpdateWithContext(input, nil, ctx)
			hotRank := ctxFixedOverall.observe(hot, target, 0)
			if ctxFixedDomain[r.Domain] == nil {
				ctxFixedDomain[r.Domain] = &acc{}
			}
			ctxFixedDomain[r.Domain].observe(hot, target, 0)
			if rank == 1 && hotRank != 1 {
				ctxFixedBrk++
			} else if rank != 1 && hotRank == 1 {
				ctxFixedCorr++
			}
			if len(hot) > 0 {
				pred2Ctx.WriteString(hot[0].Text)
				for _, id := range hot[0].WordIDs {
					if id >= 2 {
						ctx = append(ctx, id)
					}
				}
				if len(ctx) > 2 {
					ctx = ctx[len(ctx)-2:]
				}
			}
		}
		reconAdd(recon, "fixed2:"+r.Domain, r.Text, pred2.String())
		reconAdd(reconCtx, "fixed2:"+r.Domain, r.Text, pred2Ctx.String())

		// Abbreviations on word chunks.
		off = 0
		for _, cl := range r.ChunkLens {
			if off+cl > len(runes) {
				break
			}
			target := string(runes[off : off+cl])
			syls := r.Syls[off : off+cl]
			off += cl
			if cl < 2 {
				continue
			}
			init := initialKey(syls)
			if init != "" && init != strings.Join(syls, "") {
				cands := e.Decode(init)
				rank := clauseAccForMode(intialsAcc, r.Domain).observe(cands, target, 0)
				addFailure(failInit, "initials", cands, target, init, rank)
				if initByLen[cl] == nil {
					initByLen[cl] = &acc{name: strconv.Itoa(cl)}
				}
				initByLen[cl].observe(cands, target, 0)
			}
			if len(syls) >= 2 {
				mixed := syls[0] + initialKey(syls[1:])
				if mixed != strings.Join(syls, "") && mixed != init {
					cands := e.Decode(mixed)
					rank := clauseAccForMode(mixedAcc, r.Domain).observe(cands, target, 0)
					addFailure(failMixed, "mixed", cands, target, mixed, rank)
					if mixedByLen[cl] == nil {
						mixedByLen[cl] = &acc{name: strconv.Itoa(cl)}
					}
					mixedByLen[cl].observe(cands, target, 0)
				}
			}
		}

		// Typo robustness on word chunks: one deterministic adjacent transposition.
		for _, pair := range cleanPairs {
			clean, target := pair[0], pair[1]
			typo, ok := typoSwap(clean)
			if !ok {
				continue
			}
			cleanCands := e.Decode(clean)
			cleanRank := 0
			if len(cleanCands) > 0 && cleanCands[0].IsFull && cleanCands[0].Text == target {
				cleanRank = 1
			}
			typoCands := e.Decode(typo)
			rank := typoOverall.observe(typoCands, target, 0)
			if typoDomain[r.Domain] == nil {
				typoDomain[r.Domain] = &acc{}
			}
			typoDomain[r.Domain].observe(typoCands, target, 0)
			typoClean.observe(cleanCands, target, 0)
			typoTotal++
			if cleanRank == 1 && rank != 1 {
				typoBroken++
			}
			if cleanRank != 1 && rank == 1 {
				typoRecovered++
			}
			addFailure(failTypo, "typo", typoCands, target, typo, rank)
		}
	}

	// Entities.
	entityKinds := []string{"place", "name", "abbrev"}
	entAcc := map[string]*acc{}
	entInit := map[string]*acc{}
	failEntity := map[string][]failure{}
	for _, en := range entities {
		if entAcc[en.Kind] == nil {
			entAcc[en.Kind] = &acc{}
		}
		t0 := time.Now()
		cands := e.Decode(en.Input)
		lat := time.Since(t0)
		rank := entAcc[en.Kind].observe(cands, en.Text, lat)
		if rank != 1 && len(failEntity[en.Kind]) < *examples {
			top1 := ""
			if len(cands) > 0 {
				top1 = cands[0].Text
			}
			failEntity[en.Kind] = append(failEntity[en.Kind], failure{"entity-" + en.Kind, en.Kind, en.Text, en.Input, top1, rank, en.Source})
		}
		if en.Kind == "place" || en.Kind == "name" {
			if entInit[en.Kind] == nil {
				entInit[en.Kind] = &acc{}
			}
			init := initialKey(en.Syls)
			cands := e.Decode(init)
			rank := entInit[en.Kind].observe(cands, en.Text, 0)
			if rank != 1 && len(failEntity[en.Kind+"_init"]) < *examples {
				top1 := ""
				if len(cands) > 0 {
					top1 = cands[0].Text
				}
				failEntity[en.Kind+"_init"] = append(failEntity[en.Kind+"_init"], failure{"entity-" + en.Kind + "-init", en.Kind, en.Text, init, top1, rank, en.Source})
			}
		}
	}

	pct := func(x, n int) float64 {
		if n == 0 {
			return 0
		}
		return round(100 * float64(x) / float64(n))
	}
	printMetric := func(label string, a *acc) {
		m := a.metric("")
		fmt.Printf("  %-18s n=%5d top1=%6.2f%% top5=%6.2f%% top45=%6.2f%% char=%6.2f%% mrr=%.2f",
			label, m.N, pct(m.Top1, m.N), pct(m.Top5, m.N), pct(m.InList, m.N), m.CharAcc, m.MRR)
		if m.MaxMs > 0 {
			fmt.Printf(" p50=%.2fms p95=%.2fms p99=%.2fms", m.P50Ms, m.P95Ms, m.P99Ms)
		}
		fmt.Println()
	}
	domains := make([]string, 0, len(domainAcc))
	for d := range domainAcc {
		domains = append(domains, d)
	}
	sort.Strings(domains)

	printFailures := func(title string, fm map[string][]failure, keys []string) {
		fmt.Printf("\n[%s failures, at most %d/domain]\n", title, *examples)
		if len(keys) == 0 {
			for k := range fm {
				keys = append(keys, k)
			}
			sort.Strings(keys)
		}
		for _, k := range keys {
			for _, f := range fm[k][:min(len(fm[k]), *examples)] {
				fmt.Printf("  [%s/%s] target=%q top1=%q rank=%d input=%s source=%s\n", f.Mode, f.Domain, f.Target, f.Top1, f.Rank, f.Input, f.Context)
			}
		}
	}

	fmt.Println("\n[1. Full-clause pinyin]")
	printMetric("overall", allClause)
	for _, d := range domains {
		printMetric(d, domainAcc[d])
	}
	fmt.Println("  by target length:")
	for _, b := range []struct{ name string }{{"2-4"}, {"5-8"}, {"9-14"}, {"15-24"}, {"25+"}} {
		if a := lengthAcc[b.name]; a != nil {
			printMetric(b.name, a)
		}
	}

	fmt.Println("\n[2. Multi-clause sentence pinyin]")
	printMetric("overall", allGroup)
	var gds []string
	for d := range groupDomain {
		gds = append(gds, d)
	}
	sort.Strings(gds)
	for _, d := range gds {
		printMetric(d, groupDomain[d])
	}

	fmt.Println("\n[3. Word-chunk phrase-by-phrase typing]")
	printMetric("overall", wordChunkOverall)
	ds := make([]string, 0, len(wordChunks))
	for d := range wordChunks {
		ds = append(ds, d)
	}
	sort.Strings(ds)
	for _, d := range ds {
		printMetric(d, wordChunks[d])
	}
	fmt.Println("  reconstructed sentence accuracy by domain (space after each word chunk):")
	for _, d := range ds {
		x := recon[d]
		fmt.Printf("  %-12s full-exact=%6.2f%% char=%6.2f%% n=%d\n", d, pct(x.exact, x.n), round(100*float64(x.chars-x.edits)/float64(max(1, x.chars))), x.n)
	}
	fmt.Printf("  with limited context: overall n=%d top1=%.2f%% top5=%.2f%% top45=%.2f%% corrected=%d broken=%d\n",
		ctxWordOverall.n, pct(ctxWordOverall.top1, ctxWordOverall.n), pct(ctxWordOverall.top5, ctxWordOverall.n), pct(ctxWordOverall.in, ctxWordOverall.n), ctxWordCorr, ctxWordBrk)
	for _, d := range ds {
		printMetric(d+"+ctx", ctxWordDomain[d])
	}
	for _, d := range ds {
		x := reconCtx[d]
		fmt.Printf("  %-12s ctx-full-exact=%6.2f%% ctx-char=%6.2f%% n=%d\n", d, pct(x.exact, x.n), round(100*float64(x.chars-x.edits)/float64(max(1, x.chars))), x.n)
	}

	fmt.Println("\n[4. Fixed 2-char chunk phrase typing]")
	printMetric("overall", fixed2Overall)
	ds = ds[:0]
	for d := range fixed2Domain {
		ds = append(ds, d)
	}
	sort.Strings(ds)
	for _, d := range ds {
		printMetric(d, fixed2Domain[d])
	}
	for _, d := range ds {
		x := recon["fixed2:"+d]
		fmt.Printf("  %-12s reconstructed full-exact=%6.2f%% char=%6.2f%% n=%d\n", d, pct(x.exact, x.n), round(100*float64(x.chars-x.edits)/float64(max(1, x.chars))), x.n)
	}
	fmt.Printf("  with limited context: overall n=%d top1=%.2f%% top5=%.2f%% top45=%.2f%% corrected=%d broken=%d\n",
		ctxFixedOverall.n, pct(ctxFixedOverall.top1, ctxFixedOverall.n), pct(ctxFixedOverall.top5, ctxFixedOverall.n), pct(ctxFixedOverall.in, ctxFixedOverall.n), ctxFixedCorr, ctxFixedBrk)
	for _, d := range ds {
		printMetric(d+"+ctx", ctxFixedDomain[d])
	}
	for _, d := range ds {
		x := reconCtx["fixed2:"+d]
		fmt.Printf("  %-12s ctx-full-exact=%6.2f%% ctx-char=%6.2f%% n=%d\n", d, pct(x.exact, x.n), round(100*float64(x.chars-x.edits)/float64(max(1, x.chars))), x.n)
	}

	fmt.Println("\n[5. Abbreviations on word chunks]")
	ds = ds[:0]
	for d := range intialsAcc {
		ds = append(ds, d)
	}
	sort.Strings(ds)
	for _, d := range ds {
		printMetric("initials/"+d, intialsAcc[d])
	}
	ds = ds[:0]
	for d := range mixedAcc {
		ds = append(ds, d)
	}
	sort.Strings(ds)
	for _, d := range ds {
		printMetric("mixed/"+d, mixedAcc[d])
	}
	fmt.Println("  pure initials by chunk length:")
	for _, l := range []int{2, 3, 4, 5} {
		if a := initByLen[l]; a != nil {
			printMetric(fmt.Sprintf("%d-char", l), a)
		}
	}
	fmt.Println("  mixed first-full initials by chunk length:")
	for _, l := range []int{2, 3, 4, 5} {
		if a := mixedByLen[l]; a != nil {
			printMetric(fmt.Sprintf("%d-char", l), a)
		}
	}

	fmt.Println("\n[6. One adjacent-letter transposition per word chunk]")
	printMetric("typo", typoOverall)
	printMetric("clean subset", typoClean)
	fmt.Printf("  clean top1 broken by typo=%d/%d (%.2f%%), clean wrong->typo top1=%d/%d\n",
		typoBroken, typoTotal, pct(typoBroken, typoTotal), typoRecovered, typoTotal)
	ds = ds[:0]
	for d := range typoDomain {
		ds = append(ds, d)
	}
	sort.Strings(ds)
	for _, d := range ds {
		printMetric(d, typoDomain[d])
	}

	fmt.Println("\n[7. Entities: places / names / shorthand codes]")
	for _, k := range entityKinds {
		if a := entAcc[k]; a != nil {
			printMetric(k, a)
		}
	}
	for _, k := range []string{"place", "name"} {
		if a := entInit[k]; a != nil {
			printMetric(k+"-initials", a)
		}
	}

	fmt.Println("\n=== Failure examples ===")
	printFailures("full clause", failClause, domains)
	printFailures("multi-clause group", failGroup, nil)
	printFailures("word chunks", failChunk, nil)
	printFailures("fixed 2-char", failFixed2, nil)
	printFailures("pure initials", failInit, nil)
	printFailures("mixed initials", failMixed, nil)
	printFailures("typo", failTypo, nil)
	printFailures("entities", failEntity, nil)

	if *jsonPath != "" {
		rep := map[string]any{
			"model": *modelPath, "rows": len(rows), "entities": len(entities),
			"clauses": allClause.metric("overall"), "groups": allGroup.metric("overall"),
			"chunks": wordChunkOverall.metric("overall"), "fixed2": fixed2Overall.metric("overall"),
			"typo": typoOverall.metric("overall"), "typo_clean": typoClean.metric("overall"),
			"typo_broken": typoBroken, "typo_recovered": typoRecovered, "typo_total": typoTotal,
		}
		b, _ := json.MarshalIndent(rep, "", "  ")
		if err := os.WriteFile(*jsonPath, b, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

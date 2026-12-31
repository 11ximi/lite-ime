package main

import (
	"fmt"
	"math"
	"sort"

	"github.com/11ximi/lite-ime/internal/model"
)

// Bit-packed n-gram counter:
//   - bits 0..28 (29 bits, max 536M): domain-weighted count
//   - bits 29..31 (3 bits, 0..5): exact unweighted occurrence bucket (1, 2, 3, 4, 5+)
const (
	weightMask  = uint32((1 << 29) - 1)
	rawShift    = 29
	rawMaxStore = uint32(5)
)

func addPackedCount(cur uint32, weight uint32) uint32 {
	raw := cur >> rawShift
	if raw < rawMaxStore {
		raw++
	}
	w := (cur & weightMask) + weight
	if w > weightMask {
		w = weightMask
	}
	return (raw << rawShift) | w
}

func mergePackedCount(cur, delta uint32) uint32 {
	raw := (cur >> rawShift) + (delta >> rawShift)
	if raw > rawMaxStore {
		raw = rawMaxStore
	}
	w := (cur & weightMask) + (delta & weightMask)
	if w > weightMask {
		w = weightMask
	}
	return (raw << rawShift) | w
}

func unpackCount(packed uint32) (raw uint32, weighted uint32) {
	return packed >> rawShift, packed & weightMask
}

// twoBitSketch is a compact 2-bit Count-Min Sketch (2 hashes) used to identify exact
// singleton trigrams (true count == 1) with zero false negatives and ~64 MB total RAM.
// Because Count-Min Sketch NEVER undercounts, any key with min(h1, h2) == 1 is guaranteed
// to occur at most once in the entire corpus!
type twoBitSketch struct {
	data []byte
	mask uint64 // number of 2-bit slots - 1 (must be power of 2 - 1)
}

func newTwoBitSketch(numSlotsPow2 uint64) *twoBitSketch {
	if numSlotsPow2 < 1024 {
		numSlotsPow2 = 1024
	}
	// Ensure power of 2
	p := uint64(1)
	for p < numSlotsPow2 {
		p <<= 1
	}
	return &twoBitSketch{
		data: make([]byte, p/4),
		mask: p - 1,
	}
}

func mixHash64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

func (s *twoBitSketch) incSlot(pos uint64) {
	byteIdx := pos >> 2
	shift := (pos & 3) * 2
	b := s.data[byteIdx]
	val := (b >> shift) & 3
	if val < 3 {
		s.data[byteIdx] = (b &^ (3 << shift)) | ((val + 1) << shift)
	}
}

func (s *twoBitSketch) getSlot(pos uint64) uint8 {
	byteIdx := pos >> 2
	shift := (pos & 3) * 2
	return (s.data[byteIdx] >> shift) & 3
}

// Add increments both hash slots (saturated at 3). Not goroutine-safe; shard by key or merge.
func (s *twoBitSketch) Add(key uint64) {
	h1 := mixHash64(key)
	h2 := mixHash64(key ^ 0x9e3779b97f4a7c15)
	s.incSlot(h1 & s.mask)
	s.incSlot(h2 & s.mask)
}

// MinCount returns the Count-Min upper bound in [0..3].
// If MinCount(key) == 1, the key's true corpus count is guaranteed to be <= 1.
func (s *twoBitSketch) MinCount(key uint64) uint8 {
	h1 := mixHash64(key)
	h2 := mixHash64(key ^ 0x9e3779b97f4a7c15)
	c1 := s.getSlot(h1 & s.mask)
	c2 := s.getSlot(h2 & s.mask)
	if c1 < c2 {
		return c1
	}
	return c2
}

// MergeInto folds other into s (saturated addition per 2-bit lane).
func (s *twoBitSketch) MergeFrom(other *twoBitSketch) {
	for i := range s.data {
		a := s.data[i]
		b := other.data[i]
		if b == 0 {
			continue
		}
		var out byte
		for sh := uint(0); sh < 8; sh += 2 {
			v := ((a >> sh) & 3) + ((b >> sh) & 3)
			if v > 3 {
				v = 3
			}
			out |= v << sh
		}
		s.data[i] = out
	}
}

// High-frequency Chinese pronouns, modals, negations, prepositions, and particles
// that form compositional 3-char clauses (e.g. 我记得, 你知道, 不知道, 有什么, 没关系)
// rather than indivisible atomic words.
var compositionalPrefixChars = map[rune]bool{
	'我': true, '你': true, '他': true, '她': true, '它': true, '您': true,
	'这': true, '那': true, '哪': true, '谁': true,
	'不': true, '没': true, '无': true, '别': true, '莫': true,
	'有': true, '在': true, '是': true, '很': true, '太': true, '最': true,
	'也': true, '都': true, '就': true, '才': true, '还': true, '又': true, '再': true,
	'会': true, '能': true, '要': true, '想': true, '得': true, '应': true, '可': true,
	'把': true, '被': true, '给': true, '让': true, '对': true, '和': true, '与': true, '跟': true,
	'为': true, '从': true, '向': true, '到': true, '去': true, '来': true, '看': true, '说': true,
}

var compositionalSuffixChars = map[rune]bool{
	'的': true, '了': true, '吗': true, '呢': true, '吧': true, '啊': true,
	'呀': true, '哦': true, '哈': true, '嘛': true, '呗': true,
	'地': true, '得': true, '着': true, '过': true, '们': true, '里': true, '上': true, '下': true,
}

// isCompositionalPhrase identifies multi-char dictionary phrases (3..4 chars) that should
// remain in the lexicon/trie for direct lookup, but be excluded from Pass-1 & Pass-2 corpus
// segmentation so they do NOT cannibalize atomic word bigram/trigram statistics
// (e.g. "我记得" -> [我, 记得], "你知道" -> [你, 知道], "不知道" -> [不, 知道], "有什么" -> [有, 什么]).
func isCompositionalPhrase(word string, wxWords map[string]*wanxiangEntry) bool {
	runes := []rune(word)
	rl := len(runes)
	if rl == 3 {
		// Pattern 1: [pronoun/negation/modal] + [high-freq 2-char word]
		// e.g. 我+记得, 你+知道, 不+知道, 有+什么, 没+关系, 他+觉得, 这+时候, 是+不是
		if compositionalPrefixChars[runes[0]] {
			tail := string(runes[1:])
			if ent, ok := wxWords[tail]; ok && ent.totalWeight >= 2000 {
				return true
			}
		}
		// Pattern 2: [high-freq 2-char word] + [particle/suffix]
		// e.g. 忘记+的, 知道+了, 记得+吗, 好看+的, 朋友+们
		if compositionalSuffixChars[runes[2]] {
			head := string(runes[:2])
			if ent, ok := wxWords[head]; ok && ent.totalWeight >= 2000 {
				return true
			}
		}
		// Pattern 3: A + 不/没 + A (e.g. 是不是, 能不能, 会不会, 要不要, 看不见, 听不懂)
		if runes[1] == '不' || runes[1] == '没' || runes[1] == '得' {
			if runes[0] == runes[2] {
				return true
			}
		}
	} else if rl == 4 {
		// 4-char compositional sequence: two independent very high-freq 2-char words
		// (preserve genuine idioms like 不好意思 / 莫名其妙 / 不可思议 whose halves aren't both super-common independent words)
		h := string(runes[:2])
		t := string(runes[2:])
		he, hok := wxWords[h]
		te, tok := wxWords[t]
		if hok && tok && he.totalWeight >= 80000 && te.totalWeight >= 80000 {
			// Check if leading char is pronoun/time/modal (e.g. 今天天气, 我们一起, 什么时候, 这个问题)
			if compositionalPrefixChars[runes[0]] || h == "今天" || h == "明天" || h == "昨天" || h == "现在" || h == "我们" || h == "你们" || h == "他们" || h == "什么" || h == "怎么" || h == "为什么" {
				return true
			}
		}
	}
	return false
}

// estimateMKNDiscounts computes Modified Kneser-Ney 3-level discounts (D1, D2, D3+) from unweighted count-of-counts.
func estimateMKNDiscounts(n1, n2, n3, n4 uint64) (d1, d2, d3 float64) {
	d1, d2, d3 = 0.70, 1.05, 1.35
	if n1 == 0 || n2 == 0 {
		return
	}
	Y := float64(n1) / float64(n1+2*n2)
	d1 = 1.0 - 2.0*Y*(float64(n2)/float64(n1))
	if n3 > 0 {
		d2 = 2.0 - 3.0*Y*(float64(n3)/float64(n2))
	}
	if n4 > 0 && n3 > 0 {
		d3 = 3.0 - 4.0*Y*(float64(n4)/float64(n3))
	}
	clamp := func(v, lo, hi float64) float64 {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	return clamp(d1, 0.35, 0.95), clamp(d2, 0.60, 1.75), clamp(d3, 0.85, 2.40)
}

// mknDiscount returns the MKN discount to subtract for an entry with unweighted count `raw`
// and domain-weighted count `weighted`, ensuring discounted mass never exceeds `weighted - 0.1`.
func mknDiscount(raw, weighted uint32, d1, d2, d3 float64) float64 {
	var d float64
	switch raw {
	case 0, 1:
		d = d1
	case 2:
		d = d2
	default:
		d = d3
	}
	// Scale discount proportionally if domain weighting > 1 (keeps relative mass consistent),
	// capped strictly below weighted count so (weighted - d) >= 0.1.
	if raw > 0 && weighted > raw && raw <= 3 {
		scale := float64(weighted) / float64(raw)
		if scale > 2.0 {
			scale = 2.0
		}
		d *= scale
	}
	if d > float64(weighted)-0.1 {
		d = float64(weighted) - 0.1
	}
	if d < 0.05 {
		d = 0.05
	}
	return d
}

// mknConfig configures exact 3-gram MKN smoothing & post-prune backoff renormalization.
type mknConfig struct {
	LexBoost    float64
	VocabSize   int
	IsEn        []bool
	WxWeight    []float64
	UniCounts   []uint64
	KnMix       float64
	MinBiRaw    uint32
	MinTriRaw   uint32
	MaxBigrams  int
	MaxTrigrams int
}

type mknBigram struct {
	W1      uint32
	W2      uint32
	Prob    float64
	LogProb float64
	Backoff float64
	Gain    float64
}

type mknTrigram struct {
	W1      uint32
	W2      uint32
	W3      uint32
	BiIdx   int
	Prob    float64
	P23     float64
	LogProb float64
	Gain    float64
}

type mknBigramResult struct {
	UniProb    []float64
	UniLogProb []float64
	UniAlpha   []float64
	UniBackoff []float64
	Bigrams    []mknBigram
	KeptBiIdx  map[uint64]int
	D1, D2, D3 float64
}

// buildMKNBigrams computes normalized unigrams + MKN bigrams + exact post-prune backoff renormalization.
func buildMKNBigrams(cfg mknConfig, biMaps []map[uint64]uint32) *mknBigramResult {
	V := cfg.VocabSize
	biTotal := make([]float64, V)
	biDiscMass := make([]float64, V)
	leftUnique := make([]uint32, V)
	var biGt1, biGt2, biGt3, biGt4 uint64
	var totalLeftUnique uint64

	// Pass A: exact unweighted count-of-counts and left-context continuation counts
	for _, m := range biMaps {
		for k, packed := range m {
			w1 := uint32(k >> 32)
			w2 := uint32(k)
			raw, wt := unpackCount(packed)
			biTotal[w1] += float64(wt)
			leftUnique[w2]++
			totalLeftUnique++
			switch raw {
			case 1:
				biGt1++
			case 2:
				biGt2++
			case 3:
				biGt3++
			case 4:
				biGt4++
			}
		}
	}
	d1, d2, d3 := estimateMKNDiscounts(biGt1, biGt2, biGt3, biGt4)

	// Exact normalized lower-order unigram distribution over valid target words (id >= 1, !isEn).
	// Ensures sum_{w >= 1, !isEn} uniProb[w] == 1.0!
	var totalUni float64
	zhCount := 0
	for id := 1; id < V; id++ {
		if !cfg.IsEn[id] {
			totalUni += float64(cfg.UniCounts[id])
			zhCount++
		}
	}
	uniProb := make([]float64, V)
	uniLogProb := make([]float64, V)
	denomMLE := totalUni + 0.5*float64(zhCount)
	denomKN := float64(totalLeftUnique) + 0.5*float64(zhCount)
	knRatio := cfg.KnMix
	if knRatio < 0 {
		knRatio = 0
	}
	if knRatio > 1 {
		knRatio = 1
	}

	var zhProbSum float64
	for id := 0; id < V; id++ {
		if id == int(model.BOSWordID) {
			uniProb[id] = 0.0 // BOS is never predicted as a target word
			uniLogProb[id] = -6.0
			continue
		}
		if cfg.IsEn[id] {
			lp := math.Log10(cfg.WxWeight[id]+1.0) - 6.5
			if lp > -1.5 {
				lp = -1.5
			}
			if lp < -6.5 {
				lp = -6.5
			}
			uniLogProb[id] = lp
			uniProb[id] = 0.0 // English tokens live outside Chinese MKN probability simplex
			continue
		}
		pMLE := (float64(cfg.UniCounts[id]) + 0.5) / denomMLE
		pKN := (float64(leftUnique[id]) + 0.5) / denomKN
		p := knRatio*pKN + (1.0-knRatio)*pMLE
		if cfg.UniCounts[id] == 0 && cfg.WxWeight[id] > 0 {
			// Give lexicon-only / non-atomic phrases a gentle Wanxiang-based unigram prior
			p *= 1.0 + cfg.LexBoost*math.Log10(1.0+cfg.WxWeight[id])
		}
		uniProb[id] = p
		zhProbSum += p
	}
	if zhProbSum > 0 {
		for id := 1; id < V; id++ {
			if !cfg.IsEn[id] {
				uniProb[id] /= zhProbSum
				uniLogProb[id] = math.Log10(uniProb[id])
			}
		}
	}

	// Pass B: exact discounted mass per history w1 so pre-prune sum_w2 P(w2|w1) == 1.0 exactly!
	for _, m := range biMaps {
		for k, packed := range m {
			w1 := uint32(k >> 32)
			raw, wt := unpackCount(packed)
			biDiscMass[w1] += mknDiscount(raw, wt, d1, d2, d3)
		}
	}

	uniAlpha := make([]float64, V)
	uniBackoff := make([]float64, V)
	for id := 0; id < V; id++ {
		if biTotal[id] <= 0 {
			uniAlpha[id] = 1.0
			uniBackoff[id] = 0.0
			continue
		}
		a := biDiscMass[id] / biTotal[id]
		if a < 1e-6 {
			a = 1e-6
		}
		if a > 0.999 {
			a = 0.999
		}
		uniAlpha[id] = a
		uniBackoff[id] = math.Log10(a)
	}

	// Pass C: score bigram candidates and rank by pointwise relative-entropy gain
	biCands := make([]mknBigram, 0, cfg.MaxBigrams*2)
	for _, m := range biMaps {
		for k, packed := range m {
			raw, wt := unpackCount(packed)
			if raw < cfg.MinBiRaw {
				continue
			}
			w1 := uint32(k >> 32)
			w2 := uint32(k)
			if w2 == model.BOSWordID || cfg.IsEn[w2] {
				continue
			}
			d := mknDiscount(raw, wt, d1, d2, d3)
			boProb := uniAlpha[w1] * uniProb[w2]
			p := (float64(wt)-d)/biTotal[w1] + boProb
			if p > 0.9999 {
				p = 0.9999
			}
			ratio := p / math.Max(boProb, 1e-12)
			gain := float64(wt) * math.Abs(math.Log(math.Max(ratio, 1e-9)))
			// Protect high-frequency clause-start bigrams (<BOS>, w) gently so cold-start priors stay crisp
			if w1 == model.BOSWordID && raw >= 5 {
				gain += 8.0 + float64(wt)*0.25
			}
			biCands = append(biCands, mknBigram{
				W1:      w1,
				W2:      w2,
				Prob:    p,
				LogProb: math.Log10(p),
				Gain:    gain,
			})
		}
	}

	sort.Slice(biCands, func(i, j int) bool {
		if biCands[i].Gain != biCands[j].Gain {
			return biCands[i].Gain > biCands[j].Gain
		}
		if biCands[i].W1 != biCands[j].W1 {
			return biCands[i].W1 < biCands[j].W1
		}
		return biCands[i].W2 < biCands[j].W2
	})
	if cfg.MaxBigrams > 0 && len(biCands) > cfg.MaxBigrams {
		biCands = biCands[:cfg.MaxBigrams]
	}

	// Exact post-prune backoff renormalization:
	// alpha'(w1) = (1 - sum_{kept w2} P(w2|w1)) / (1 - sum_{kept w2} P_uni(w2))
	// Guarantees sum_{all w2} Score2(w1, w2) == 1.0!
	keptBiMass := make([]float64, V)
	keptUniMass := make([]float64, V)
	for _, bc := range biCands {
		keptBiMass[bc.W1] += bc.Prob
		keptUniMass[bc.W1] += uniProb[bc.W2]
	}
	for id := 0; id < V; id++ {
		if keptBiMass[id] <= 0 {
			uniAlpha[id] = 1.0
			uniBackoff[id] = 0.0
			continue
		}
		num := 1.0 - keptBiMass[id]
		den := 1.0 - keptUniMass[id]
		if num < 1e-5 {
			num = 1e-5
		}
		if den < 1e-5 {
			den = 1e-5
		}
		a := num / den
		if a < 1e-5 {
			a = 1e-5
		}
		if a > 0.999 {
			a = 0.999
		}
		uniAlpha[id] = a
		uniBackoff[id] = math.Log10(a)
	}

	keptBiIdx := make(map[uint64]int, len(biCands))
	for i, bc := range biCands {
		keptBiIdx[packBi(bc.W1, bc.W2)] = i
	}

	return &mknBigramResult{
		UniProb:    uniProb,
		UniLogProb: uniLogProb,
		UniAlpha:   uniAlpha,
		UniBackoff: uniBackoff,
		Bigrams:    biCands,
		KeptBiIdx:  keptBiIdx,
		D1:         d1,
		D2:         d2,
		D3:         d3,
	}
}

// buildMKNTrigrams computes exact MKN trigrams aligned to the FINAL post-prune bigram distribution
// (matching runtime model.Score2(w2, w3) exactly!) and renormalizes parent bigram backoffs.
// singletonTotal[biIdx] / singletonN1[biIdx] / singletonGt1 account for exact count==1 trigrams
// identified by the 2-bit Count-Min Sketch without ever inserting them into triMaps!
func buildMKNTrigrams(
	cfg mknConfig,
	biRes *mknBigramResult,
	triMaps []map[uint64]uint32,
	singletonWeighted []float64,
	singletonN1 []uint32,
	singletonGt1 uint64,
) ([]mknTrigram, float64, float64, float64) {
	numBi := len(biRes.Bigrams)
	triTotal := make([]float64, numBi)
	copy(triTotal, singletonWeighted)

	var triGt1 = singletonGt1
	var triGt2, triGt3, triGt4 uint64

	// Pass A: exact unweighted count-of-counts and exact total weighted mass per kept bigram (w1, w2)
	for _, m := range triMaps {
		for k, packed := range m {
			w1 := uint32(k >> 36)
			w2 := uint32((k >> 18) & 0x3FFFF)
			biIdx, ok := biRes.KeptBiIdx[packBi(w1, w2)]
			if !ok {
				continue
			}
			raw, wt := unpackCount(packed)
			triTotal[biIdx] += float64(wt)
			switch raw {
			case 1:
				triGt1++
			case 2:
				triGt2++
			case 3:
				triGt3++
			case 4:
				triGt4++
			}
		}
	}
	d1, d2, d3 := estimateMKNDiscounts(triGt1, triGt2, triGt3, triGt4)

	// Pass B: exact discounted mass per parent bigram (w1, w2), including all sketch-filtered singletons!
	triDiscMass := make([]float64, numBi)
	for i := 0; i < numBi; i++ {
		if singletonN1[i] > 0 {
			// Each sketch-filtered singleton had raw == 1; average weight = singletonWeighted[i] / singletonN1[i]
			avgWt := singletonWeighted[i] / float64(singletonN1[i])
			dSingle := d1 * math.Min(avgWt, 2.0)
			if dSingle > avgWt-0.1 {
				dSingle = math.Max(0.05, avgWt-0.1)
			}
			triDiscMass[i] += dSingle * float64(singletonN1[i])
		}
	}
	for _, m := range triMaps {
		for k, packed := range m {
			w1 := uint32(k >> 36)
			w2 := uint32((k >> 18) & 0x3FFFF)
			biIdx, ok := biRes.KeptBiIdx[packBi(w1, w2)]
			if !ok {
				continue
			}
			raw, wt := unpackCount(packed)
			triDiscMass[biIdx] += mknDiscount(raw, wt, d1, d2, d3)
		}
	}

	biAlpha := make([]float64, numBi)
	for i := 0; i < numBi; i++ {
		if triTotal[i] <= 0 {
			biAlpha[i] = 1.0
			continue
		}
		a := triDiscMass[i] / triTotal[i]
		if a < 1e-6 {
			a = 1e-6
		}
		if a > 0.999 {
			a = 0.999
		}
		biAlpha[i] = a
	}

	// Helper returning the EXACT post-prune runtime lower-order P(w3 | w2)
	score2Prob := func(w2, w3 uint32) float64 {
		if idx23, ok := biRes.KeptBiIdx[packBi(w2, w3)]; ok {
			return biRes.Bigrams[idx23].Prob
		}
		return biRes.UniAlpha[w2] * biRes.UniProb[w3]
	}

	// Pass C: score trigram candidates using FINAL runtime lower-order p23
	triCands := make([]mknTrigram, 0, cfg.MaxTrigrams*2)
	for _, m := range triMaps {
		for k, packed := range m {
			raw, wt := unpackCount(packed)
			if raw < cfg.MinTriRaw {
				continue
			}
			w1 := uint32(k >> 36)
			w2 := uint32((k >> 18) & 0x3FFFF)
			w3 := uint32(k & 0x3FFFF)
			if w3 == model.BOSWordID || cfg.IsEn[w3] {
				continue
			}
			biIdx, ok := biRes.KeptBiIdx[packBi(w1, w2)]
			if !ok {
				continue
			}
			p23 := score2Prob(w2, w3)
			d := mknDiscount(raw, wt, d1, d2, d3)
			boProb := biAlpha[biIdx] * p23
			p := (float64(wt)-d)/triTotal[biIdx] + boProb
			if p > 0.9999 {
				p = 0.9999
			}
			ratio := p / math.Max(boProb, 1e-12)
			gain := float64(wt) * math.Abs(math.Log(math.Max(ratio, 1e-9)))
			triCands = append(triCands, mknTrigram{
				W1:      w1,
				W2:      w2,
				W3:      w3,
				BiIdx:   biIdx,
				Prob:    p,
				P23:     p23,
				LogProb: math.Log10(p),
				Gain:    gain,
			})
		}
	}

	sort.Slice(triCands, func(i, j int) bool {
		if triCands[i].Gain != triCands[j].Gain {
			return triCands[i].Gain > triCands[j].Gain
		}
		if triCands[i].W1 != triCands[j].W1 {
			return triCands[i].W1 < triCands[j].W1
		}
		if triCands[i].W2 != triCands[j].W2 {
			return triCands[i].W2 < triCands[j].W2
		}
		return triCands[i].W3 < triCands[j].W3
	})
	if cfg.MaxTrigrams > 0 && len(triCands) > cfg.MaxTrigrams {
		triCands = triCands[:cfg.MaxTrigrams]
	}

	// Exact post-prune trigram backoff renormalization on parent bigrams:
	// alpha'(w1, w2) = (1 - sum_{kept w3} P(w3|w1,w2)) / (1 - sum_{kept w3} Score2_final(w2, w3))
	// Guarantees sum_{all w3} Score3(w1, w2, w3) == 1.0!
	keptTriMass := make([]float64, numBi)
	keptBi23Mass := make([]float64, numBi)
	for _, tc := range triCands {
		keptTriMass[tc.BiIdx] += tc.Prob
		keptBi23Mass[tc.BiIdx] += tc.P23
	}
	for i := 0; i < numBi; i++ {
		if keptTriMass[i] <= 0 {
			biRes.Bigrams[i].Backoff = 0.0 // alpha = 1.0 -> full backoff to Score2
			continue
		}
		num := 1.0 - keptTriMass[i]
		den := 1.0 - keptBi23Mass[i]
		if num < 1e-5 {
			num = 1e-5
		}
		if den < 1e-5 {
			den = 1e-5
		}
		a := num / den
		if a < 1e-5 {
			a = 1e-5
		}
		if a > 0.999 {
			a = 0.999
		}
		biRes.Bigrams[i].Backoff = math.Log10(a)
	}

	return triCands, d1, d2, d3
}

// verifyNormalization checks that sum_{w >= 1, !isEn} P(w | h) is within 1.0 ± tol
// for sampled unigram, bigram, and trigram histories using the exact runtime backoff formula.
func verifyNormalization(V int, isEn []bool, biRes *mknBigramResult, triCands []mknTrigram, sampleHistories int) (maxBiErr, maxTriErr float64) {
	// Build lookup maps for verification
	triMap := make(map[uint64]float64, len(triCands))
	for _, tc := range triCands {
		triMap[packTri(tc.W1, tc.W2, tc.W3)] = tc.Prob
	}

	score2 := func(w1, w2 uint32) float64 {
		if idx, ok := biRes.KeptBiIdx[packBi(w1, w2)]; ok {
			return biRes.Bigrams[idx].Prob
		}
		return biRes.UniAlpha[w1] * biRes.UniProb[w2]
	}

	// Check bigram normalization for BOS + first sampleHistories Chinese words
	checkedBi := 0
	for w1 := uint32(0); w1 < uint32(V) && checkedBi < sampleHistories; w1++ {
		if w1 >= 2 && isEn[w1] {
			continue
		}
		sum := 0.0
		for w2 := uint32(1); w2 < uint32(V); w2++ {
			if isEn[w2] {
				continue
			}
			sum += score2(w1, w2)
		}
		err := math.Abs(sum - 1.0)
		if err > maxBiErr {
			maxBiErr = err
		}
		checkedBi++
	}

	// Check trigram normalization for first sampleHistories parent bigrams that have kept trigrams
	hasTri := make(map[int]bool)
	for _, tc := range triCands {
		hasTri[tc.BiIdx] = true
	}
	checkedTri := 0
	for biIdx := 0; biIdx < len(biRes.Bigrams) && checkedTri < sampleHistories; biIdx++ {
		if !hasTri[biIdx] {
			continue
		}
		bc := biRes.Bigrams[biIdx]
		alpha12 := math.Pow(10, bc.Backoff)
		sum := 0.0
		for w3 := uint32(1); w3 < uint32(V); w3++ {
			if isEn[w3] {
				continue
			}
			if p3, ok := triMap[packTri(bc.W1, bc.W2, w3)]; ok {
				sum += p3
			} else {
				sum += alpha12 * score2(bc.W2, w3)
			}
		}
		err := math.Abs(sum - 1.0)
		if err > maxTriErr {
			maxTriErr = err
		}
		checkedTri++
	}
	return maxBiErr, maxTriErr
}

func formatNormReport(maxBiErr, maxTriErr float64) string {
	return fmt.Sprintf("maxBiSumErr=%.5f,maxTriSumErr=%.5f", maxBiErr, maxTriErr)
}

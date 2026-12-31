package main

import (
	"math"
	"testing"

	"github.com/11ximi/lite-ime/internal/model"
)

func TestMKNExhaustiveNormalizationAfterPruning(t *testing.T) {
	// Small synthetic corpus with 20 words (BOS=0, EOS=1, words 2..19, plus 2 English tokens 20..21)
	const V = 22
	isEn := make([]bool, V)
	isEn[20], isEn[21] = true, true
	wxWeight := make([]float64, V)
	wxWeight[20], wxWeight[21] = 1000, 500

	// Synthetic sentences with mixed domain weights (1 and 2) to verify unweighted count-of-counts + exact normalization
	type sent struct {
		ids []uint32
		wt  uint32
	}
	corpus := []sent{
		{[]uint32{2, 3, 4, 5}, 1},
		{[]uint32{2, 3, 4, 6}, 2},
		{[]uint32{2, 3, 7, 5}, 1},
		{[]uint32{2, 8, 4, 5}, 2},
		{[]uint32{3, 4, 5, 9}, 1},
		{[]uint32{2, 3, 4, 5}, 2},
		{[]uint32{2, 3, 4, 5}, 1},
		{[]uint32{10, 11, 12, 13}, 2},
		{[]uint32{10, 11, 12, 14}, 1},
		{[]uint32{10, 11, 15, 16}, 1},
		{[]uint32{2, 3, 17, 18}, 2},
		{[]uint32{14, 15, 16, 19}, 1},
	}

	uniCounts := make([]uint64, V)
	biMap := make(map[uint64]uint32)
	sketch := newTwoBitSketch(4096)

	for _, s := range corpus {
		uniCounts[model.BOSWordID] += uint64(s.wt)
		uniCounts[model.EOSWordID] += uint64(s.wt)
		p2, p1 := ^uint32(0), model.BOSWordID
		for _, cur := range s.ids {
			uniCounts[cur] += uint64(s.wt)
			biMap[packBi(p1, cur)] = addPackedCount(biMap[packBi(p1, cur)], s.wt)
			if p2 != ^uint32(0) {
				sketch.Add(packTri(p2, p1, cur))
			}
			p2, p1 = p1, cur
		}
		biMap[packBi(p1, model.EOSWordID)] = addPackedCount(biMap[packBi(p1, model.EOSWordID)], s.wt)
		if p2 != ^uint32(0) {
			sketch.Add(packTri(p2, p1, model.EOSWordID))
		}
	}

	cfg := mknConfig{
		VocabSize:   V,
		IsEn:        isEn,
		WxWeight:    wxWeight,
		UniCounts:   uniCounts,
		KnMix:       0.85,
		MinBiRaw:    2, // intentionally prune singletons to stress-test post-prune renormalization!
		MinTriRaw:   2,
		MaxBigrams:  25, // prune even further
		MaxTrigrams: 15,
	}

	biRes := buildMKNBigrams(cfg, []map[uint64]uint32{biMap})

	// Pass 2b with exact sketch singleton accounting
	triMap := make(map[uint64]uint32)
	singWt := make([]float64, len(biRes.Bigrams))
	singN1 := make([]uint32, len(biRes.Bigrams))
	var singGt1 uint64

	for _, s := range corpus {
		p2, p1 := ^uint32(0), model.BOSWordID
		all := append(append([]uint32(nil), s.ids...), model.EOSWordID)
		for _, cur := range all {
			if p2 != ^uint32(0) {
				if biIdx, ok := biRes.KeptBiIdx[packBi(p2, p1)]; ok {
					tk := packTri(p2, p1, cur)
					if sketch.MinCount(tk) <= 1 {
						singWt[biIdx] += float64(s.wt)
						singN1[biIdx]++
						singGt1++
					} else {
						triMap[tk] = addPackedCount(triMap[tk], s.wt)
					}
				}
			}
			p2, p1 = p1, cur
		}
	}

	triCands, _, _, _ := buildMKNTrigrams(cfg, biRes, []map[uint64]uint32{triMap}, singWt, singN1, singGt1)

	// Verify exact unigram sum == 1.0
	uniSum := 0.0
	for id := 1; id < V; id++ {
		if !isEn[id] {
			uniSum += biRes.UniProb[id]
		}
	}
	if math.Abs(uniSum-1.0) > 1e-6 {
		t.Fatalf("unigram sum = %.8f, want 1.0", uniSum)
	}

	// Exhaustively check ALL bigram & trigram histories sum to 1.0 ± 1e-3!
	maxBiErr, maxTriErr := verifyNormalization(V, isEn, biRes, triCands, V+len(biRes.Bigrams))
	if maxBiErr > 1e-3 {
		t.Fatalf("bigram normalization error too large: %.6f (want <= 1e-3)", maxBiErr)
	}
	if maxTriErr > 1e-3 {
		t.Fatalf("trigram normalization error too large: %.6f (want <= 1e-3)", maxTriErr)
	}
}

func TestTwoBitSketchNeverUndercounts(t *testing.T) {
	s := newTwoBitSketch(65536)
	for i := uint64(0); i < 5000; i++ {
		s.Add(i)
		if i%3 == 0 {
			s.Add(i)
		}
		if i%7 == 0 {
			s.Add(i)
		}
	}
	for i := uint64(0); i < 5000; i++ {
		want := uint8(1)
		if i%3 == 0 {
			want++
		}
		if i%7 == 0 {
			want++
		}
		got := s.MinCount(i)
		if got < want {
			t.Fatalf("sketch undercounted key %d: got %d < true %d", i, got, want)
		}
	}
}

func TestAtomicCompositionalFilter(t *testing.T) {
	wx := map[string]*wanxiangEntry{
		"记得": {word: "记得", totalWeight: 50000},
		"知道": {word: "知道", totalWeight: 200000},
		"什么": {word: "什么", totalWeight: 500000},
		"关系": {word: "关系", totalWeight: 100000},
		"忘记": {word: "忘记", totalWeight: 40000},
		"今天": {word: "今天", totalWeight: 300000},
		"天气": {word: "天气", totalWeight: 120000},
		"数据": {word: "数据", totalWeight: 200000},
		"服务": {word: "服务", totalWeight: 250000},
		"输入": {word: "输入", totalWeight: 150000},
		"不好": {word: "不好", totalWeight: 50000},
		"意思": {word: "意思", totalWeight: 100000},
	}

	mustSplit := []string{"我记得", "你知道", "不知道", "有什么", "没关系", "忘记的", "是不是", "今天天气"}
	for _, w := range mustSplit {
		if !isCompositionalPhrase(w, wx) {
			t.Errorf("expected %q to be marked compositional (excluded from segmentation)", w)
		}
	}

	mustKeepAtomic := []string{"数据库", "服务器", "输入法", "不好意思", "人民币", "程序员"}
	for _, w := range mustKeepAtomic {
		if isCompositionalPhrase(w, wx) {
			t.Errorf("expected %q to remain atomic (kept in segmentation)", w)
		}
	}
}

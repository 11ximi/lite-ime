package engine

import (
	"sort"

	"github.com/11ximi/lite-ime/internal/model"
)

// RerankWeights holds dev-calibrated linear reranker weights for post-beam top-K candidate refinement.
// Calibrated strictly on Dev splits (dev_articles + dev_lccc_valid) to counteract two structural
// backoff N-gram biases:
//  1. Rare-word backoff advantage (AvgUnigramPrior > 0 favors common words over rare homophones
//     whose sparse bigram tables yield artificially lenient backoff weights).
//  2. Over-fragmented single-char parses (WordCountPen < 0, SingleCharRatioPen < 0).
type RerankWeights struct {
	LexicalPrior       float64
	MissingPairPen     float64
	WordCountPen       float64 // mild penalty per extra word boundary
	SingleCharRatioPen float64 // mild penalty for single-char-heavy fragmentation
	AvgUnigramPrior    float64 // mild reward on mean word log10 unigram probability
}

// DefaultRerankWeights returns the dev-calibrated v5 reranker weights.
func DefaultRerankWeights() RerankWeights {
	return RerankWeights{
		// Experimental prior and missing-pair features remain off by default.
		WordCountPen:       -0.15,
		SingleCharRatioPen: -0.15,
		AvgUnigramPrior:    0.25,
	}
}

const RerankLimit = 16

func rerankFullCandidates(m *model.Model, cands []Candidate, rw RerankWeights) {
	if rw == (RerankWeights{}) || len(cands) <= 1 {
		return
	}
	window := cands[:min(len(cands), RerankLimit)]
	for i := range window {
		c := &window[i]
		delta := extractFeatures(m, *c, rw.LexicalPrior != 0, rw.MissingPairPen != 0).Delta(rw)
		c.Score += delta
		c.RankDelta += delta
	}
	sort.SliceStable(window, func(i, j int) bool { return window[i].Score > window[j].Score })
}

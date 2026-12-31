package engine

import (
	"math"
	"sort"

	"github.com/11ximi/lite-ime/internal/model"
)

// rerankWithContext adjusts the leading complete candidates with the previous
// committed words from the same continuous typing stream. It only uses a
// bounded residual on top of the base decoder and requires the context evidence
// to beat the existing top candidate by minGain before changing rank 1.
func rerankWithContext(m *model.Model, set *candidateSet, cprev2, cprev1 uint32, weight, maxDelta, minGain float64, standalone bool) {
	if weight <= 0 || maxDelta <= 0 || len(set.list) < 2 {
		return
	}
	if cprev1 < 2 || cprev1 >= m.VocabCount {
		return
	}
	if cprev2 == 0 || cprev2 < 2 || cprev2 >= m.VocabCount {
		cprev2 = 0
	}
	window := set.list[:min(len(set.list), RerankLimit)]
	if window[0].FromUser {
		return
	}
	top := window[0].Score
	deltas := make([]float64, len(window))
	bestIdx := 0
	bestRaw := math.Inf(-1)
	any := false
	for i, c := range window {
		d := 0.0
		if c.IsFull && len(c.WordIDs) > 0 && !c.FromUser {
			first := c.WordIDs[0]
			var base float64
			if standalone {
				base, _ = m.Unigram(first)
			} else {
				base = m.Score2(model.BOSWordID, first)
			}
			var ctxScore float64
			if cprev2 != 0 {
				ctxScore = m.Score3(cprev2, cprev1, first)
			} else {
				ctxScore = m.Score2(cprev1, first)
			}
			d = ctxScore - base
			if math.IsNaN(d) || math.IsInf(d, 0) {
				d = 0
			}
			if d > maxDelta {
				d = maxDelta
			} else if d < -maxDelta {
				d = -maxDelta
			}
			d *= weight
			any = true
		}
		deltas[i] = d
		if raw := window[i].Score + d; raw > bestRaw {
			bestRaw = raw
			bestIdx = i
		}
	}
	if !any {
		return
	}
	// Blind-typing stability: context may only replace the default top candidate
	// when its contextual advantage has a clear margin. Small LM score ties stay
	// on the base decoder's winner.
	if bestIdx != 0 && bestRaw-(window[0].Score+deltas[0]) < minGain {
		return
	}
	// Keep the winning score on its original scale so typo penalties and
	// personal phrase baselines remain comparable.
	shift := top - bestRaw
	for i := range window {
		adj := deltas[i] + shift
		window[i].Score += adj
		window[i].RankDelta += adj
	}
	sort.SliceStable(window, func(i, j int) bool { return window[i].Score > window[j].Score })
	for i, c := range window {
		set.index[c.Text] = i
	}
}

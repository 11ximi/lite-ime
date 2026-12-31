package engine

import (
	"sort"

	"github.com/11ximi/lite-ime/internal/model"
)

// ChoiceSchema identifies the feature order in the model trailer. Both training
// and inference use the same vectors. No surface text or query IDs are features.
const ChoiceSchema = "path-log10-v1"

// ChoiceFeatureNames is the stable training/inference schema contract.
var ChoiceFeatureNames = [...]string{"lexicon", "unigram", "lexicon_minus_unigram", "weakest_lexicon", "start", "internal_links", "missing_pairs", "boundaries", "single_ratio", "abbrev", "abbrev_start", "abbrev_boundaries", "abbrev_lexicon", "abbrev_single_ratio"}

type ChoiceVector [14]float64

// ChoiceFeatures describes the lexical evidence and internal transitions of a
// complete path. The LM score remains a fixed offset in the choice model.
func ChoiceFeatures(m *model.Model, c Candidate) ChoiceVector {
	ids := c.WordIDs
	if len(ids) == 0 {
		return ChoiceVector{}
	}
	var lex, uni, weakest, links, missing, singles, abbr float64
	if c.Abbreviated {
		abbr = 1
	}
	for i, id := range ids {
		lp, _ := m.Unigram(id)
		prior := m.LexiconLogProb(id)
		if prior == 0 {
			prior = lp
		}
		lex += prior
		uni += lp
		weakest = min(weakest, prior)
		if m.WordCharLen(id) == 1 {
			singles++
		}
		if i > 0 {
			if pair, _, ok := m.LookupBigram(ids[i-1], id); ok {
				links += pair - lp
			} else {
				missing++
			}
		}
	}
	n := float64(len(ids))
	first, _ := m.Unigram(ids[0])
	start := first - m.Score2(model.BOSWordID, ids[0])
	return ChoiceVector{lex / n, uni / n, lex - uni, weakest, start, links / n, missing, n - 1, singles / n, abbr, abbr * start, abbr * (n - 1), abbr * lex / n, abbr * singles / n}
}

func (x ChoiceVector) Dot(w []float64) float64 {
	var s float64
	for i, v := range x {
		s += v * w[i]
	}
	return s
}

// Calibrate the system list before applying personal evidence. Keep the best
// score on its original scale for comparison with typo paths and new phrases.
func rankChoices(m *model.Model, set *candidateSet, rank *model.RankModel) {
	window := set.list[:min(len(set.list), RerankLimit)]
	if len(window) < 2 {
		return
	}
	top := window[0].Score
	best := -1e30
	for i, c := range window {
		delta := rank.Scale * ChoiceFeatures(m, c).Dot(rank.Weights)
		window[i].Score += delta
		window[i].RankDelta += delta
		best = max(best, window[i].Score)
	}
	for i := range window {
		window[i].Score += top - best
		window[i].RankDelta += top - best
	}
	sort.SliceStable(window, func(i, j int) bool { return window[i].Score > window[j].Score })
	for i, c := range window {
		set.index[c.Text] = i
	}
}

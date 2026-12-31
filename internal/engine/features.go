package engine

import (
	"unicode/utf8"

	"github.com/11ximi/lite-ime/internal/model"
)

// RankFeatures describes the actual model path. The evaluator uses these same
// features when replaying alternative weights, without decoding each grid point.
type RankFeatures struct {
	Boundaries, SingleRatio, MeanUnigram float64
	LexicalPrior, MissingPairs           float64
}

func ExtractFeatures(m *model.Model, c Candidate) RankFeatures {
	return extractFeatures(m, c, true, true)
}

func extractFeatures(m *model.Model, c Candidate, lexical, pairs bool) RankFeatures {
	var f RankFeatures
	n := len(c.WordIDs)
	if n == 0 || n != len(c.Words) || c.FromUser {
		return f
	}
	if n == 1 {
		// Use the word prior as evidence for completing a partial reading.
		// Exact homophones already share the same fully specified reading.
		if !lexical || !c.Abbreviated {
			return f
		}
		id := c.WordIDs[0]
		uni, _ := m.Unigram(id)
		// An isolated dictionary entry need not be frequent at sentence start.
		f.LexicalPrior = uni - m.Score2(model.BOSWordID, id)
		return f
	}
	chars, singles := 0, 0
	for i, id := range c.WordIDs {
		l := utf8.RuneCountInString(c.Words[i])
		chars += l
		if l == 1 {
			singles++
		}
		if pairs && i > 0 {
			if _, _, ok := m.LookupBigram(c.WordIDs[i-1], id); !ok {
				f.MissingPairs++
			}
		}
		lp, _ := m.Unigram(id)
		f.MeanUnigram += lp
	}
	// Preserve the domain of the original v5 fragmentation features.
	if chars > 3 {
		f.Boundaries = float64(n - 1)
		f.SingleRatio = float64(singles) / float64(n)
		f.MeanUnigram /= float64(n)
	} else {
		f.MeanUnigram = 0
	}
	return f
}

func (f RankFeatures) Delta(w RerankWeights) float64 {
	return f.Boundaries*w.WordCountPen + f.SingleRatio*w.SingleCharRatioPen + f.MeanUnigram*w.AvgUnigramPrior + f.LexicalPrior*w.LexicalPrior + f.MissingPairs*w.MissingPairPen
}

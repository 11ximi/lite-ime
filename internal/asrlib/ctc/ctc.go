package ctc

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

const negInf = -1e30

// Hypothesis is a decoded token sequence with its CTC acoustic log-probability (natural log).
type Hypothesis struct {
	TokenIDs []int
	Tokens   []string
	Score    float64
}

// BeamOptions configures CTC prefix beam search.
type BeamOptions struct {
	BeamWidth     int     // active prefixes kept per frame (default 16)
	TopKPerFrame  int     // max non-blank symbols expanded per frame (default 12)
	BlankSkipProb float64 // skip non-blank expansion if P(blank) exceeds this (default 0.999)
	MaxHypotheses int     // number of final hypotheses to return (default 8)
}

func DefaultBeamOptions() BeamOptions {
	return BeamOptions{
		BeamWidth:     16,
		TopKPerFrame:  12,
		BlankSkipProb: 0.999,
		MaxHypotheses: 8,
	}
}

func logAddExp(a, b float64) float64 {
	if a <= negInf/2 {
		return b
	}
	if b <= negInf/2 {
		return a
	}
	if a < b {
		a, b = b, a
	}
	return a + math.Log1p(math.Exp(b-a))
}

// GreedyDecode performs fast argmax CTC collapse.
func GreedyDecode(logProbs []float32, numFrames, vocabSize, blankID int, vocab []string) Hypothesis {
	var ids []int
	var toks []string
	prev := -1
	var score float64

	for t := 0; t < numFrames; t++ {
		row := logProbs[t*vocabSize : (t+1)*vocabSize]
		bestID := 0
		bestV := row[0]
		for c := 1; c < vocabSize; c++ {
			if row[c] > bestV {
				bestV = row[c]
				bestID = c
			}
		}
		score += float64(bestV)
		if bestID != blankID && bestID != prev {
			ids = append(ids, bestID)
			if bestID >= 0 && bestID < len(vocab) {
				toks = append(toks, vocab[bestID])
			}
		}
		prev = bestID
	}
	return Hypothesis{
		TokenIDs: ids,
		Tokens:   toks,
		Score:    score,
	}
}

type prefixState struct {
	ids   []int
	pB    float64 // log P(prefix ending in blank)
	pNB   float64 // log P(prefix ending in non-blank)
	total float64
}

func prefixKey(ids []int) string {
	if len(ids) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(ids) * 4)
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(id))
	}
	return b.String()
}

type tokProb struct {
	id int
	lp float64
}

// PrefixBeamSearch computes exact CTC prefix beam search returning top-N hypotheses.
func PrefixBeamSearch(logProbs []float32, numFrames, vocabSize, blankID int, vocab []string, opts BeamOptions) []Hypothesis {
	if opts.BeamWidth <= 0 {
		opts.BeamWidth = 16
	}
	if opts.TopKPerFrame <= 0 {
		opts.TopKPerFrame = 12
	}
	if opts.MaxHypotheses <= 0 {
		opts.MaxHypotheses = 8
	}
	if opts.BlankSkipProb <= 0 {
		opts.BlankSkipProb = 0.999
	}
	blankSkipLP := math.Log(opts.BlankSkipProb)

	beam := map[string]*prefixState{
		"": {ids: nil, pB: 0.0, pNB: negInf, total: 0.0},
	}

	topToks := make([]tokProb, 0, vocabSize)
	for t := 0; t < numFrames; t++ {
		row := logProbs[t*vocabSize : (t+1)*vocabSize]
		blankLP := float64(row[blankID])

		// Fast path: near-100% blank frame simply shifts mass into pB
		if blankLP >= blankSkipLP {
			for _, st := range beam {
				st.pB = logAddExp(st.pB+blankLP, st.pNB+blankLP)
				st.pNB = negInf
				st.total = st.pB
			}
			continue
		}

		// Pick top-K non-blank tokens for this frame
		topToks = topToks[:0]
		for c := 0; c < vocabSize; c++ {
			if c == blankID {
				continue
			}
			topToks = append(topToks, tokProb{id: c, lp: float64(row[c])})
		}
		sort.Slice(topToks, func(i, j int) bool {
			return topToks[i].lp > topToks[j].lp
		})
		if len(topToks) > opts.TopKPerFrame {
			topToks = topToks[:opts.TopKPerFrame]
		}

		nextBeam := make(map[string]*prefixState, len(beam)*2)
		getOrCreate := func(key string, ids []int) *prefixState {
			if st, ok := nextBeam[key]; ok {
				return st
			}
			cp := make([]int, len(ids))
			copy(cp, ids)
			st := &prefixState{ids: cp, pB: negInf, pNB: negInf}
			nextBeam[key] = st
			return st
		}

		for key, st := range beam {
			prevTot := logAddExp(st.pB, st.pNB)

			// 1. Extend with blank -> same prefix
			ns := getOrCreate(key, st.ids)
			ns.pB = logAddExp(ns.pB, prevTot+blankLP)

			lastID := -1
			if len(st.ids) > 0 {
				lastID = st.ids[len(st.ids)-1]
			}

			// 2. Extend with top-K non-blank symbols
			for _, tp := range topToks {
				if tp.id == lastID {
					// Repeated symbol without blank stays on same prefix
					ns.pNB = logAddExp(ns.pNB, st.pNB+tp.lp)
					// Repeated symbol after blank extends prefix
					if st.pB > negInf/2 {
						extIDs := append(append([]int(nil), st.ids...), tp.id)
						extKey := prefixKey(extIDs)
						es := getOrCreate(extKey, extIDs)
						es.pNB = logAddExp(es.pNB, st.pB+tp.lp)
					}
				} else {
					extIDs := append(append([]int(nil), st.ids...), tp.id)
					extKey := prefixKey(extIDs)
					es := getOrCreate(extKey, extIDs)
					es.pNB = logAddExp(es.pNB, prevTot+tp.lp)
				}
			}
		}

		// Prune to BeamWidth
		list := make([]*prefixState, 0, len(nextBeam))
		for _, st := range nextBeam {
			st.total = logAddExp(st.pB, st.pNB)
			list = append(list, st)
		}
		sort.Slice(list, func(i, j int) bool {
			return list[i].total > list[j].total
		})
		if len(list) > opts.BeamWidth {
			list = list[:opts.BeamWidth]
		}
		beam = make(map[string]*prefixState, len(list))
		for _, st := range list {
			beam[prefixKey(st.ids)] = st
		}
	}

	final := make([]*prefixState, 0, len(beam))
	for _, st := range beam {
		st.total = logAddExp(st.pB, st.pNB)
		final = append(final, st)
	}
	sort.Slice(final, func(i, j int) bool {
		return final[i].total > final[j].total
	})
	if len(final) > opts.MaxHypotheses {
		final = final[:opts.MaxHypotheses]
	}

	out := make([]Hypothesis, len(final))
	for i, st := range final {
		toks := make([]string, len(st.ids))
		for j, id := range st.ids {
			if id >= 0 && id < len(vocab) {
				toks[j] = vocab[id]
			}
		}
		out[i] = Hypothesis{
			TokenIDs: st.ids,
			Tokens:   toks,
			Score:    st.total,
		}
	}
	return out
}

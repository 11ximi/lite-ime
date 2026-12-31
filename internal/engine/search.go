package engine

import (
	"sort"
	"strings"

	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

type beamState struct {
	prev2   uint32
	prev1   uint32
	score   float64
	backPos int32
	backIdx int32
	wordID  uint32
	spanIdx int32 // index into spans[backPos] so beamState has ZERO pointers!
}

func search(m *model.Model, cfg *engineConfig, clean string, splitSyls []string, spans [][]wordSpan, cud *compiledUD, prev2, prev1 uint32) [][]beamState {
	n, opts, sp := len(clean), cfg.opts, cfg.sp
	// 4. Beam Search DP across byte positions 0..n with hoisted backoffs & lock-free ID userdict scoring
	beams := make([][]beamState, n+1)
	bestAt := make([]float64, n+1)
	for i := range bestAt {
		bestAt[i] = -1e18
	}
	beams[0] = []beamState{{
		prev2:   prev2,
		prev1:   prev1,
		score:   0,
		backPos: -1,
		backIdx: -1,
		spanIdx: -1,
	}}
	bestAt[0] = 0

	biByID, demoteByID := cud.biByID, cud.demoteByID
	hasBiID := len(biByID) > 0
	hasDemID := len(demoteByID) > 0

	dedupMap := make(map[uint64]int, opts.BeamWidth*4)
	const beamScoreMargin = 6.5

	// Symmetry with adaptive EOSWeight: for a standalone single-syllable query (full pinyin or
	// a single-letter initial) with NO preceding word context (prev1 == BOS), score single-char
	// matches by unigram frequency rather than sentence-initial P(w | <BOS>), so common
	// particles/pronouns like "了/的/吗/我" are not crushed merely because sentences rarely
	// start with them.
	standaloneSingleSylAtBOS := sp == nil && prev1 == model.BOSWordID &&
		standaloneLexicalInput(clean, true)

	for pos := 0; pos < n; pos++ {
		curBeams := beams[pos]
		if len(curBeams) == 0 {
			continue
		}
		if len(curBeams) > opts.BeamWidth {
			curBeams = pruneBeamsReuse(curBeams, opts.BeamWidth, dedupMap)
			beams[pos] = curBeams
		}
		if clean[pos] == '\'' {
			beams[pos+1] = append(beams[pos+1], curBeams...)
			if bestAt[pos] > bestAt[pos+1] {
				bestAt[pos+1] = bestAt[pos]
			}
			continue
		}
		spList := spans[pos]
		if len(spList) == 0 {
			continue
		}
		for bi, bs := range curBeams {
			var bo12 float64
			hasPrev2 := bs.prev2 != ^uint32(0)
			if hasPrev2 {
				if _, b12, ok12 := m.LookupBigram(bs.prev2, bs.prev1); ok12 {
					bo12 = b12
				}
			}
			_, bo1 := m.Unigram(bs.prev1)
			prev1Shift := uint64(bs.prev1) << 32
			canCheckBi := hasBiID && bs.prev1 >= 2

			for si := range spList {
				sp := &spList[si]
				var tr float64
				if standaloneSingleSylAtBOS && pos == 0 && sp.end == n && bs.prev1 == model.BOSWordID {
					tr = sp.uniLP
				} else if hasPrev2 {
					if lp3, ok3 := m.LookupTrigram(bs.prev2, bs.prev1, sp.wordID); ok3 {
						tr = lp3
					} else if lp2, _, ok2 := m.LookupBigram(bs.prev1, sp.wordID); ok2 {
						tr = bo12 + lp2
					} else {
						tr = bo12 + bo1 + sp.uniLP
					}
				} else {
					if lp2, _, ok2 := m.LookupBigram(bs.prev1, sp.wordID); ok2 {
						tr = lp2
					} else {
						tr = bo1 + sp.uniLP
					}
				}

				sc := bs.score + tr + sp.penalty
				if canCheckBi {
					if boost, ok := biByID[prev1Shift|uint64(sp.wordID)]; ok {
						sc += boost * userBigramWeight
					}
				}
				if hasDemID {
					if dpen, ok := demoteByID[sp.wordID]; ok {
						sc += dpen
					}
				}

				end := sp.end
				if sc < bestAt[end]-beamScoreMargin {
					continue
				}
				if sc > bestAt[end] {
					bestAt[end] = sc
				}
				beams[end] = append(beams[end], beamState{
					prev2:   bs.prev1,
					prev1:   sp.wordID,
					score:   sc,
					backPos: int32(pos),
					backIdx: int32(bi),
					wordID:  sp.wordID,
					spanIdx: int32(si),
				})
			}
		}
	}

	// Adaptive EOSWeight: single standalone syllable/char queries must not be crushed by P(EOS | char).
	effEOS := opts.EOSWeight
	if len(splitSyls) <= 1 || (sp == nil && !strings.ContainsRune(clean, '\'') && pinyin.IsFullSyllable(clean)) {
		effEOS = 0.0
	} else if len(splitSyls) == 2 {
		effEOS = opts.EOSWeight * 0.35
	}

	finalBeams := beams[n]
	for i := range finalBeams {
		bs := &finalBeams[i]
		if effEOS > 0 {
			bs.score += effEOS * m.Score3(bs.prev2, bs.prev1, model.EOSWordID)
		}
	}
	return beams
}

func pruneBeamsReuse(list []beamState, width int, best map[uint64]int) []beamState {
	clear(best)
	w := 0
	for i := range list {
		bs := list[i]
		key := (uint64(bs.prev2) << 32) | uint64(bs.prev1)
		if idx, ok := best[key]; ok {
			if bs.score > list[idx].score {
				list[idx] = bs
			}
		} else {
			best[key] = w
			list[w] = bs
			w++
		}
	}
	dedup := list[:w]
	sort.Slice(dedup, func(i, j int) bool {
		return dedup[i].score > dedup[j].score
	})
	if len(dedup) > width {
		dedup = dedup[:width]
	}
	return dedup
}

package engine

import (
	"strings"

	"github.com/11ximi/lite-ime/internal/pinyin"
)

const typoTranspositionPenalty = -1.95

// decodeSingleTypoTransposition attempts controlled single adjacent-letter transposition recovery
// (e.g. "niaho" -> "nihao", "wosih" -> "woshi", "zhdiao" -> "zhidao", "jinitan" -> "jintian",
// "shenem" -> "shenme", "xieixe" -> "xiexie") strictly when:
//   - Full Pinyin mode is active (never touches Shuangpin)
//   - Input has no exact English match and cannot be segmented as full Chinese pinyin
//   - Swapping two adjacent letters yields a 100% valid full-pinyin sequence
func (e *Engine) decodeSingleTypoTransposition(clean string, cfg *engineConfig, prev2, prev1 uint32) []Candidate {
	n := len(clean)
	if cfg.sp != nil || n < 4 || n > 24 || strings.ContainsRune(clean, '\'') {
		return nil
	}

	buf := []byte(clean)
	var best []Candidate
	bestScore := -1e18

	for i := 0; i+1 < n; i++ {
		if buf[i] == buf[i+1] {
			continue
		}
		buf[i], buf[i+1] = buf[i+1], buf[i]
		swapped := string(buf)
		buf[i], buf[i+1] = buf[i+1], buf[i]

		lat := pinyin.BuildSyllableLattice(swapped)
		if !canFullySegmentSyllables(swapped, lat) {
			continue
		}
		cands := e.decodeCore(swapped, cfg, prev2, prev1, 0, 0, false)
		if len(cands) == 0 || !cands[0].IsFull {
			continue
		}
		sc := cands[0].Score + typoTranspositionPenalty
		if sc > bestScore {
			bestScore = sc
			best = make([]Candidate, 0, min(6, len(cands)))
			for j := 0; j < len(cands) && j < 6; j++ {
				if !cands[j].IsFull {
					break
				}
				c := cands[j]
				c.Score += typoTranspositionPenalty
				c.Corrected = true
				c.ConsumedLen = n
				best = append(best, c)
			}
		}
	}
	return best
}

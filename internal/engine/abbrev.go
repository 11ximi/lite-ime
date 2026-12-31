package engine

import (
	"github.com/11ximi/lite-ime/internal/model"
)

// supplementAbbreviations inserts dictionary shorthand candidates for short
// non-full-pinyin letter queries. The existing first candidate and any learned
// preference stay at rank 1; dictionary entries fill the following slots so
// shorthand users can select them reliably instead of losing them past the
// candidate limit.
func supplementAbbreviations(m *model.Model, clean string, out []Candidate, limit int) []Candidate {
	if len(clean) < 2 || len(clean) > 4 || limit <= 0 || len(m.Meta.Abbreviations) == 0 {
		return out
	}
	for i := 0; i < len(clean); i++ {
		if clean[i] < 'a' || clean[i] > 'z' {
			return out
		}
	}
	ids := m.Meta.Abbreviations[clean]
	extras := m.Meta.AbbrevExtra[clean]
	if len(ids) == 0 && len(extras) == 0 {
		return out
	}
	seen := make(map[string]bool, len(out)+len(ids))
	res := make([]Candidate, 0, min(limit, len(out)+len(ids)))
	score := -5.0
	// Preserve the existing top page first: standard initials candidates and
	// learned preferences must not be displaced by the auxiliary shorthand
	// lexicon. Dictionary entries fill subsequent pages.
	keep := min(len(out), 5)
	if keep > 0 {
		for _, c := range out[:keep] {
			res = append(res, c)
			seen[c.Text] = true
		}
		score = out[keep-1].Score - 0.02
	}
	key := formatInitialKey([]byte(clean))
	for _, id := range ids {
		if len(res) >= limit {
			break
		}
		word := m.Word(id)
		if word == "" || seen[word] {
			continue
		}
		seen[word] = true
		res = append(res, Candidate{
			Text:        word,
			Score:       score,
			ConsumedLen: len(clean),
			IsFull:      true,
			PinyinKey:   key,
			Words:       []string{word},
			WordIDs:     []uint32{id},
		})
		score -= 0.02
	}
	for _, word := range extras {
		if len(res) >= limit {
			break
		}
		if word == "" || seen[word] {
			continue
		}
		seen[word] = true
		res = append(res, Candidate{
			Text:        word,
			Score:       score,
			ConsumedLen: len(clean),
			IsFull:      true,
			PinyinKey:   key,
			Words:       []string{word},
		})
		score -= 0.02
	}
	for i := keep; i < len(out) && len(res) < limit; i++ {
		c := out[i]
		if seen[c.Text] {
			continue
		}
		seen[c.Text] = true
		res = append(res, c)
	}
	return res
}

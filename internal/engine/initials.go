package engine

import (
	"strings"

	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

// supplementInitials recovers whole dictionary words missed by trie pruning or
// crowded out by alternative parses. It never replaces the reranked window,
// a partial selection, a learned preference, or another indexed word.
func supplementInitials(m *model.Model, clean string, out []Candidate, set *candidateSet, limit int) []Candidate {
	if clean == "" || m.InitKeyCount == 0 {
		return out
	}
	for i := range clean {
		if clean[i] < 'a' || clean[i] > 'z' || isASCIIVowel(clean[i]) {
			return out
		}
	}
	key := formatInitialKey([]byte(clean))
	var buf [16]uint32
	ids := m.LookupInitials(key, 0, buf[:0])
	if len(ids) == 0 {
		return out
	}
	var extra []Candidate
	for _, id := range ids {
		word := m.Word(id)
		if word == "" || set.ud.demoteText[word] != 0 {
			continue
		}
		found := false
		for i := range out {
			if out[i].Text == word {
				found = true
				break
			}
		}
		if found {
			continue
		}
		if idx, ok := set.index[word]; ok {
			c := set.list[idx]
			c.IndexFallback = true
			extra = append(extra, c)
		} else {
			// Init postings only contain IDs. Preserve the actual initials rather
			// than guessing a canonical reading for a polyphonic character.
			lp, _ := m.Unigram(id)
			extra = append(extra, Candidate{Text: word, WordIDs: []uint32{id}, Words: []string{word}, Score: lp, ConsumedLen: len(clean), PinyinKey: key, IsFull: true, Abbreviated: true, IndexFallback: true})
		}
	}
	if len(extra) == 0 {
		return out
	}
	for i := len(out) - 1; i >= RerankLimit && len(out)+len(extra) > limit; i-- {
		c := out[i]
		if !c.IsFull || c.FromUser || len(c.WordIDs) == 0 {
			continue
		}
		// Preserve complete lexical alternatives even when their segmentation
		// differs from the raw initials (notably digraphs). Replace stitched
		// tails before displacing a word with its own index bucket.
		if len(c.WordIDs) == 1 {
			reading := pinyin.InitialKey(strings.Split(c.PinyinKey, "'"))
			var first [1]uint32
			if reading == key || len(m.LookupInitials(reading, 1, first[:0])) > 0 {
				continue
			}
		} else {
			// The beam may have reconstructed an indexed word as several tokens.
			protected := false
			for _, id := range ids {
				if c.Text == m.Word(id) {
					protected = true
					break
				}
			}
			if protected {
				continue
			}
		}
		out = append(out[:i], out[i+1:]...)
	}
	return append(out, extra[:min(len(extra), limit-len(out))]...)
}

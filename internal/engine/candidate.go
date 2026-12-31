package engine

import (
	"sort"
	"strings"

	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/userdict"
)

// Candidate represents one IME candidate shown to the user.
type Candidate struct {
	IndexFallback bool // supplied by the secondary initials index
	Corrected     bool // adjacent transposition recovery
	Abbreviated   bool // the selected path consumed an initial or incomplete syllable
	Text          string
	Score         float64
	ConsumedLen   int      // bytes consumed in cleaned input
	IsFull        bool     // whether it covers the entire input
	FromUser      bool     // matched an explicit user preference
	UserDelta     float64  // phrase contribution, excluding internal word transitions
	RankDelta     float64  // system rerank contribution
	PinyinKey     string   // canonical syllable or initials key for learning on commit
	Words         []string // segmented word tokens along the decoded path (for bigram learning)
	WordIDs       []uint32 // model word IDs for the selected prefix within a composition
}

type candidateSet struct {
	list  []Candidate
	index map[string]int
	ud    *compiledUD
}

func (s *candidateSet) sort() {
	sort.SliceStable(s.list, func(i, j int) bool { return s.list[i].Score > s.list[j].Score })
	for i, c := range s.list {
		s.index[c.Text] = i
	}
}

func (s *candidateSet) add(c Candidate, applyTextDemote bool) {
	if c.Text == "" {
		return
	}
	if applyTextDemote && len(s.ud.demoteText) > 0 {
		if dpen, ok := s.ud.demoteText[c.Text]; ok {
			alreadyDemoted := len(c.WordIDs) == 1 && s.ud.demoteByID != nil && s.ud.demoteByID[c.WordIDs[0]] != 0
			if !alreadyDemoted {
				c.Score += dpen
			}
		}
	}
	if idx, ok := s.index[c.Text]; ok {
		if c.Score > s.list[idx].Score {
			s.list[idx] = c
		}
	} else {
		s.index[c.Text] = len(s.list)
		s.list = append(s.list, c)
	}
}

func reconstructCandidates(m *model.Model, spans [][]wordSpan, beams [][]beamState, ud *compiledUD) *candidateSet {
	n := len(beams) - 1
	finalBeams := beams[n]
	set := &candidateSet{index: make(map[string]int, 64), ud: ud}
	reconstruct := func(pos, idx int) (string, []string, []uint32, string, bool) {
		var abbreviated bool
		var words []string
		var wordIDs []uint32
		var syls []string
		for pos > 0 && idx >= 0 {
			st := beams[pos][idx]
			if st.wordID >= 2 {
				words = append(words, m.Word(st.wordID))
				wordIDs = append(wordIDs, st.wordID)
				if st.backPos >= 0 && st.spanIdx >= 0 && int(st.spanIdx) < len(spans[st.backPos]) {
					span := spans[st.backPos][st.spanIdx]
					abbreviated = abbreviated || span.isAbbrev
					if sk := span.sylKey; sk != "" {
						syls = append(syls, sk)
					}
				}
			}
			pos, idx = int(st.backPos), int(st.backIdx)
		}
		for l, r := 0, len(words)-1; l < r; l, r = l+1, r-1 {
			words[l], words[r] = words[r], words[l]
			wordIDs[l], wordIDs[r] = wordIDs[r], wordIDs[l]
		}
		for l, r := 0, len(syls)-1; l < r; l, r = l+1, r-1 {
			syls[l], syls[r] = syls[r], syls[l]
		}
		return strings.Join(words, ""), words, wordIDs, strings.Join(syls, "'"), abbreviated
	}

	sort.Slice(finalBeams, func(i, j int) bool {
		return finalBeams[i].score > finalBeams[j].score
	})

	// 4a. Reconstruct beam-decoded full candidates FIRST so userdict applies principled delta boosts
	scanLimit := len(finalBeams)
	if scanLimit > 96 {
		scanLimit = 96
	}
	for i := 0; i < scanLimit; i++ {
		txt, words, wordIDs, pyKey, abbreviated := reconstruct(n, i)
		if txt == "" {
			continue
		}
		set.add(Candidate{
			Text:        txt,
			Abbreviated: abbreviated,
			Score:       finalBeams[i].score,
			ConsumedLen: n,
			IsFull:      true,
			PinyinKey:   pyKey,
			Words:       words,
			WordIDs:     wordIDs,
		}, true)
	}
	return set
}

func assembleCandidates(m *model.Model, opts Options, clean string, splitSyls []string, set *candidateSet, english Candidate, canFullZh bool, firstSpans []wordSpan, userPrefixMatches []userdict.Match) []Candidate {
	n, fullList := len(clean), set.list
	enMatch := english.Text
	demoteByID, demoteText := set.ud.demoteByID, set.ud.demoteText
	hasDemID := len(demoteByID) > 0
	// 5. Assemble final candidate list with clean structural Chinese-vs-English gating
	out := make([]Candidate, 0, opts.MaxCandidates)
	seenText := make(map[string]bool, opts.MaxCandidates*2)

	firstEnglish := englishFirst(clean, enMatch, canFullZh, fullList)
	if firstEnglish {
		seenText[enMatch] = true
		out = append(out, english)
	}

	maxFull := opts.MaxCandidates
	// Long complete inputs keep a small prefix-completion reserve (for partial
	// selections such as "today ..."), while still exposing full-sentence paths
	// beyond the first eight instead of dropping them from the candidate list.
	if len(splitSyls) > 2 && n > 6 {
		maxFull = max(8, opts.MaxCandidates-1)
	}
	if opts.MaxCandidates < maxFull {
		maxFull = opts.MaxCandidates
	}

	allowSecondaryEn := enMatch != "" && !firstEnglish && (!canFullZh || !englishPinyinStopwords[clean])

	for _, fc := range fullList {
		if len(out) >= maxFull {
			break
		}
		if seenText[fc.Text] {
			continue
		}
		seenText[fc.Text] = true
		out = append(out, fc)
		if allowSecondaryEn && !seenText[enMatch] && len(out) == 1 && len(out) < opts.MaxCandidates {
			seenText[enMatch] = true
			out = append(out, english)
		}
	}

	// 6. Fill remaining slots with smart prefix words starting at pos 0 (plus userdict prefix completions)
	if len(out) < opts.MaxCandidates {
		type prefCand struct {
			cand    Candidate
			charLen int
			rank    float64
		}
		var prefs []prefCand
		for _, um := range userPrefixMatches {
			if seenText[um.Text] {
				continue
			}
			clen := len([]rune(um.Text))
			rank := -3.0 + float64(clen)*1.8 + um.Boost
			if len(demoteText) > 0 {
				rank += demoteText[um.Text]
			}
			prefs = append(prefs, prefCand{
				cand: Candidate{
					Text:        um.Text,
					Score:       rank,
					ConsumedLen: n,
					IsFull:      true,
					FromUser:    true,
					PinyinKey:   um.PinyinKey,
					Words:       []string{um.Text},
				},
				charLen: clen,
				rank:    rank,
			})
		}
		for _, sp := range firstSpans {
			txt := m.Word(sp.wordID)
			if txt == "" || seenText[txt] {
				continue
			}
			clen := m.WordCharLen(sp.wordID)
			rank := sp.uniLP + float64(clen)*1.8
			if !sp.isAbbrev {
				rank += 1.2 + sp.penalty
			} else {
				rank += -0.4
			}
			if hasDemID {
				rank += demoteByID[sp.wordID]
			}
			prefs = append(prefs, prefCand{
				cand: Candidate{
					Text:        txt,
					Score:       rank,
					ConsumedLen: sp.end,
					IsFull:      sp.end == n,
					PinyinKey:   sp.sylKey,
					Words:       []string{txt},
					WordIDs:     []uint32{sp.wordID},
				},
				charLen: clen,
				rank:    rank,
			})
		}
		sort.Slice(prefs, func(i, j int) bool {
			if prefs[i].rank == prefs[j].rank {
				return prefs[i].cand.Text < prefs[j].cand.Text
			}
			return prefs[i].rank > prefs[j].rank
		})
		for _, pc := range prefs {
			if len(out) >= opts.MaxCandidates {
				break
			}
			if seenText[pc.cand.Text] {
				continue
			}
			seenText[pc.cand.Text] = true
			out = append(out, pc.cand)
		}
	}

	return out
}

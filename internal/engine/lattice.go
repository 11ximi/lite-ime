package engine

import (
	"sort"
	"strings"

	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

type wordSpan struct {
	end      int
	wordID   uint32
	penalty  float64
	uniLP    float64 // cached unigram logProb for fast sorting & zero-lookup backoff
	sylKey   string
	isAbbrev bool
}

func (e *Engine) buildLattice(clean string, cfg *engineConfig) ([][]pinyin.Edge, [][]wordSpan) {
	n, m, trie := len(clean), e.m, e.getTrie()
	sp, opts := cfg.sp, cfg.opts
	// 2. Build syllable lattice (Full Pinyin or Shuangpin)
	var edges [][]pinyin.Edge
	if sp != nil {
		edges = sp.BuildLattice(clean)
	} else {
		edges = pinyin.BuildSyllableLattice(clean)
	}

	// Phonological boundary guards (Full Pinyin only):
	//   - singleSylSpans: identifies pairs [prevStart, end) forming a single valid Mandarin syllable
	//     without apostrophe (e.g. "xi"+"an" in "xian", "da"+"n" in "dan")
	//   - isSyllableCoda: marks trailing 'n' of -n and 'n'/'g' of -ng syllables so codas aren't re-parsed as initials
	//   - hasFullEdgeAt:  marks positions where at least one full syllable begins
	type spanPair struct{ start, end int }
	var singleSylSpans map[spanPair]bool
	var isSyllableCoda []bool
	var hasFullEdgeAt []bool
	if sp == nil {
		if opts.VowelSplitPenalty != 0 {
			singleSylSpans = make(map[spanPair]bool, n*2)
		}
		isSyllableCoda = make([]bool, n)
		hasFullEdgeAt = make([]bool, n)
		for i := 0; i < n; i++ {
			for _, ed := range edges[i] {
				if !ed.IsPrefix && !ed.IsInitial {
					hasFullEdgeAt[i] = true
				}
				if !ed.IsPrefix && !ed.IsInitial && !ed.IsCorrection {
					rawEnd := ed.End
					if rawEnd > 0 && clean[rawEnd-1] == '\'' {
						rawEnd--
					}
					if singleSylSpans != nil {
						singleSylSpans[spanPair{i, rawEnd}] = true
					}
					if rawEnd-i >= 2 && clean[rawEnd-1] == 'n' {
						isSyllableCoda[rawEnd-1] = true
					}
					if rawEnd-i >= 3 && clean[rawEnd-2] == 'n' && clean[rawEnd-1] == 'g' {
						isSyllableCoda[rawEnd-2] = true
						isSyllableCoda[rawEnd-1] = true
					}
				}
			}
		}
	}

	// Expand fuzzy pinyin variants into lattice edges when enabled
	if opts.Fuzzy.Enabled() {
		for i := range edges {
			if len(edges[i]) == 0 {
				continue
			}
			origLen := len(edges[i])
			for j := 0; j < origLen; j++ {
				ed := edges[i][j]
				if ed.IsPrefix || ed.IsInitial {
					continue
				}
				vars := pinyin.ExpandFuzzy(ed.Syllable, opts.Fuzzy)
				for _, v := range vars[1:] {
					edges[i] = append(edges[i], pinyin.Edge{
						Start:        ed.Start,
						End:          ed.End,
						Syllable:     v.Syllable,
						Raw:          ed.Raw,
						IsCorrection: ed.IsCorrection,
						Penalty:      ed.Penalty + v.Penalty,
					})
				}
			}
		}
	}

	// 3. Unified Syllable Trie traversal: ONE single algorithm handles full pinyin, trailing prefixes,
	//    single-letter initials, pure initials, ALL 2^L mixed-pinyin patterns, and all Shuangpin schemes!
	spans := make([][]wordSpan, n)
	var postBuf []model.PinyinPosting
	var keyBuf [64]byte
	var sylPath [8]string
	var sylStarts [8]int

	joinPath := func(depth int) string {
		b := keyBuf[:0]
		for k := 0; k <= depth; k++ {
			if k > 0 {
				b = append(b, '\'')
			}
			b = append(b, sylPath[k]...)
		}
		return string(b)
	}

	emitNode := func(origin, end, depth, numAbbrev int, nd trieNode, pen float64, limit int, isAbbrev bool) {
		if nd.postCount == 0 {
			return
		}
		postBuf = m.ReadPinyinPostings(nd.postOff, nd.postCount, limit, postBuf)
		if len(postBuf) == 0 {
			return
		}
		keyStr := joinPath(depth)
		for _, p := range postBuf {
			spans[origin] = append(spans[origin], wordSpan{
				end:      end,
				wordID:   p.WordID,
				penalty:  pen + p.Penalty,
				sylKey:   keyStr,
				isAbbrev: isAbbrev,
			})
		}
	}

	// bestEndScore tracks the tightest upper bound seen for abbreviated spans ending at `end` for the current origin,
	// enabling exact branch-and-bound pruning on high-fanout pure-initial subtrees.
	bestEndScore := make([]float64, n+1)

	var trieDFS func(nodeIdx uint32, origin, pos, depth, numAbbrev int, pen float64)
	trieDFS = func(nodeIdx uint32, origin, pos, depth, numAbbrev int, pen float64) {
		if depth >= opts.MaxWordSyls || pos >= n {
			return
		}
		if clean[pos] == '\'' {
			trieDFS(nodeIdx, origin, pos+1, depth, numAbbrev, pen)
			return
		}
		sylStarts[depth] = pos

		// Track if an IsPrefix edge already covers a trailing prefix at pos (to avoid duplicate work in Step B)
		var handledTailPrefix string

		// A. Full-syllable & trailing-prefix edges from the lattice (both Full Pinyin and Shuangpin)
		for _, ed := range edges[pos] {
			edgePen := ed.Penalty
			if singleSylSpans != nil && depth > 0 && pos > 0 && clean[pos-1] != '\'' && isVowelInitial(ed.Syllable) {
				rawEnd := ed.End
				if rawEnd > 0 && clean[rawEnd-1] == '\'' {
					rawEnd--
				}
				if singleSylSpans[spanPair{sylStarts[depth-1], rawEnd}] {
					edgePen += opts.VowelSplitPenalty
				}
			}

			if ed.IsPrefix {
				if ed.End != n || depth > 3 {
					continue
				}
				// Never split an unseparated valid single syllable like "dan" into "da"+"n" or "jin" into "ji"+"n"
				if singleSylSpans != nil && depth > 0 && pos > 0 && clean[pos-1] != '\'' {
					rawEnd := ed.End
					if rawEnd > 0 && clean[rawEnd-1] == '\'' {
						rawEnd--
					}
					if singleSylSpans[spanPair{sylStarts[depth-1], rawEnd}] {
						continue
					}
				}
				handledTailPrefix = ed.Syllable
				start, end := trie.letterRange(nodeIdx, ed.Syllable[0])
				if start >= end {
					continue
				}
				// Trailing incomplete syllable (e.g. "ces", "cesh", "gongn", or single letter "n"):
				// Children are sorted by descending maxSubScore; collect matching children cleanly.
				prefPen := pen + edgePen - 0.35
				if numAbbrev > 0 {
					// Mixed path ending in prefix (e.g. "n'z'd" tail): stay aligned with unified AbbrevPenalty
					prefPen = pen + opts.AbbrevPenalty
				}
				firstMax := float64(trie.nodes[start].maxSubScore) / model.ProbScale
				margin := 4.5
				if numAbbrev >= 2 {
					margin = 3.2
				}
				matchedChildren := 0
				for idx := start; idx < end; idx++ {
					ch := trie.nodes[idx]
					chMax := float64(ch.maxSubScore) / model.ProbScale
					if matchedChildren > 0 && chMax < firstMax-margin {
						break
					}
					syl := sylTable[ch.sylID]
					if !strings.HasPrefix(syl, ed.Syllable) {
						continue
					}
					matchedChildren++
					if ch.postCount == 0 {
						continue
					}
					sylPath[depth] = syl
					lim := 8
					if depth == 0 && len(ed.Syllable) == 1 {
						lim = 6
					} else if numAbbrev >= 2 {
						lim = 4
					}
					emitNode(origin, ed.End, depth, numAbbrev+1, ch, prefPen, lim, true)
					if matchedChildren >= 24 {
						break
					}
				}
				continue
			}

			// Exact full-syllable transition: O(1) at root, tiny L1 scan at depth >= 1
			sid, ok := sylToID[ed.Syllable]
			if !ok {
				continue
			}
			childIdx := trie.findExact(nodeIdx, sid)
			if childIdx < 0 {
				continue
			}
			ch := trie.nodes[childIdx]
			sylPath[depth] = ed.Syllable
			totalPen := pen + edgePen

			if ch.postCount > 0 {
				maxP := opts.MaxPostPerKey
				if numAbbrev > 0 {
					if numAbbrev == 1 {
						maxP = 8
					} else {
						maxP = 6
					}
				} else if depth == 0 {
					if ed.Start == 0 && ed.End == n {
						maxP = 64
					} else {
						maxP = 32
					}
				} else if depth >= 3 {
					maxP = 12
				}
				emitNode(origin, ed.End, depth, numAbbrev, ch, totalPen, maxP, numAbbrev > 0)
				if sc := float64(ch.maxSubScore)/model.ProbScale + totalPen; sc > bestEndScore[ed.End] {
					bestEndScore[ed.End] = sc
				}
			}
			if ch.childCount > 0 {
				trieDFS(uint32(childIdx), origin, ed.End, depth+1, numAbbrev, totalPen)
			}
		}

		// B. Unified initial / digraph abbreviation transition (Full Pinyin mode ONLY).
		// Pure phonological guards — ZERO ad-hoc phrase/length special cases:
		//   1. Never before a vowel ('a','e','i','o','u','v') unless separated by '\''
		//   2. Never split 'z'/'c'/'s' off "zh"/"ch"/"sh"+vowel (e.g. "zhen", "shang")
		//   3. Never re-parse a syllable coda ('n'/'g' of -n/-ng) as a leading initial without '\''
		//   4. At depth 0, only when no full syllable starts at pos (protects pure full-pinyin zero overhead)
		if sp != nil || (depth == 0 && hasFullEdgeAt[pos]) {
			return
		}
		if depth == 0 && (pos == 0 || clean[pos-1] != '\'') && isSyllableCoda != nil && isSyllableCoda[pos] {
			return
		}

		maxIL := 1
		if pos+2 <= n && isDigraphInitial(clean[pos:pos+2]) {
			maxIL = 2
		}
		for il := 1; il <= maxIL; il++ {
			endInit := pos + il
			if endInit < n && isASCIIVowel(clean[endInit]) {
				continue
			}
			if il == 1 && pos+2 < n && isDigraphInitial(clean[pos:pos+2]) && isASCIIVowel(clean[pos+2]) {
				continue
			}
			initStr := clean[pos:endInit]
			if pinyin.IsFullSyllable(initStr) {
				continue
			}
			if depth > 0 && singleSylSpans != nil && pos > 0 && clean[pos-1] != '\'' && singleSylSpans[spanPair{sylStarts[depth-1], endInit}] {
				continue
			}
			nextPos := endInit
			if nextPos < n && clean[nextPos] == '\'' {
				nextPos++
			}
			// If Step A's trailing IsPrefix already emitted this exact tail span (and we're at end of input), skip duplicate
			if nextPos == n && handledTailPrefix == initStr {
				continue
			}

			start, end := trie.letterRange(nodeIdx, initStr[0])
			if start >= end {
				continue
			}

			newAbbrev := numAbbrev + 1
			stepPen := pen + opts.AbbrevPenalty
			// Branch-and-bound pruning margins scaled by abbreviation depth (children are sorted by descending maxSubScore!)
			firstMax := float64(trie.nodes[start].maxSubScore) / model.ProbScale
			margin := 4.5
			maxBranch := 18
			if newAbbrev == 2 {
				margin = 3.2
				maxBranch = 10
			} else if newAbbrev >= 3 {
				margin = 2.6
				maxBranch = 6
			}

			visited := 0
			for idx := start; idx < end; idx++ {
				ch := trie.nodes[idx]
				chMax := float64(ch.maxSubScore) / model.ProbScale
				if visited > 0 && chMax < firstMax-margin {
					break
				}
				syl := sylTable[ch.sylID]
				if il == 2 && !strings.HasPrefix(syl, initStr) {
					continue
				}
				visited++
				sylPath[depth] = syl

				if ch.postCount > 0 {
					// Emit word at this node (single-char initial at depth 0, or 2..4-char mixed/pure-initial word)
					if chMax+stepPen >= bestEndScore[nextPos]-5.5 {
						lim := 6
						if depth == 0 {
							lim = 6
						} else if newAbbrev >= 3 {
							lim = 3
						}
						emitNode(origin, nextPos, depth, newAbbrev, ch, stepPen, lim, true)
						if sc := chMax + stepPen; sc > bestEndScore[nextPos] {
							bestEndScore[nextPos] = sc
						}
					}
				}
				if ch.childCount > 0 && nextPos < n && depth+1 < opts.MaxWordSyls {
					trieDFS(idx, origin, nextPos, depth+1, newAbbrev, stepPen)
				}
				if visited >= maxBranch {
					break
				}
			}
		}
	}

	// Track reachability from pos 0 so interior bytes of syllables that no beam can ever reach
	// skip span generation completely (100% lossless speedup!).
	reach := make([]bool, n+1)
	reach[0] = true

	for i := 0; i < n; i++ {
		if !reach[i] {
			continue
		}
		if clean[i] == '\'' {
			reach[i+1] = true
			continue
		}
		for k := i; k <= n; k++ {
			bestEndScore[k] = -1e9
		}
		trieDFS(0, i, i, 0, 0, 0)
		for _, sp := range spans[i] {
			if sp.end <= n {
				reach[sp.end] = true
			}
		}
	}

	// Deduplicate identical (end, wordID) spans keeping highest penalty (tie-break: longer canonical sylKey),
	// then sort best unigram first so beam-pruning threshold tightens immediately.
	for i := 0; i < n; i++ {
		if len(spans[i]) == 0 {
			continue
		}
		if len(spans[i]) > 1 {
			sort.Slice(spans[i], func(a, b int) bool {
				if spans[i][a].end != spans[i][b].end {
					return spans[i][a].end < spans[i][b].end
				}
				if spans[i][a].wordID != spans[i][b].wordID {
					return spans[i][a].wordID < spans[i][b].wordID
				}
				if spans[i][a].penalty != spans[i][b].penalty {
					return spans[i][a].penalty > spans[i][b].penalty
				}
				return len(spans[i][a].sylKey) > len(spans[i][b].sylKey)
			})
			w := 0
			for _, sp := range spans[i] {
				if w == 0 || spans[i][w-1].end != sp.end || spans[i][w-1].wordID != sp.wordID {
					spans[i][w] = sp
					w++
				}
			}
			spans[i] = spans[i][:w]
		}
		for j := range spans[i] {
			lp, _ := m.Unigram(spans[i][j].wordID)
			spans[i][j].uniLP = lp
		}
		sort.Slice(spans[i], func(a, b int) bool {
			return spans[i][a].uniLP+spans[i][a].penalty > spans[i][b].uniLP+spans[i][b].penalty
		})
	}

	return edges, spans
}

func canFullySegmentSyllables(clean string, edges [][]pinyin.Edge) bool {
	n := len(clean)
	reach := make([]bool, n+1)
	reach[0] = true
	for i := 0; i < n; i++ {
		if !reach[i] {
			continue
		}
		if clean[i] == '\'' {
			reach[i+1] = true
			continue
		}
		for _, ed := range edges[i] {
			if !ed.IsPrefix && !ed.IsInitial && !ed.IsCorrection {
				reach[ed.End] = true
			}
		}
	}
	return reach[n]
}

func canSegmentWithCorrections(clean string, edges [][]pinyin.Edge) bool {
	n := len(clean)
	reach := make([]bool, n+1)
	reach[0] = true
	for i := 0; i < n; i++ {
		if !reach[i] {
			continue
		}
		if clean[i] == '\'' {
			reach[i+1] = true
			continue
		}
		for _, ed := range edges[i] {
			if !ed.IsPrefix && !ed.IsInitial {
				reach[ed.End] = true
			}
		}
	}
	return reach[n]
}

func isVowelInitial(syl string) bool {
	if len(syl) == 0 {
		return false
	}
	c := syl[0]
	return c == 'a' || c == 'e' || c == 'o'
}

func isDigraphInitial(s string) bool {
	return s == "zh" || s == "ch" || s == "sh"
}

func isASCIIVowel(c byte) bool {
	return c == 'a' || c == 'e' || c == 'i' || c == 'o' || c == 'u' || c == 'v'
}

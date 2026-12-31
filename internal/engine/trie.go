package engine

import (
	"bytes"
	"sort"
	"strings"

	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

const invalidSylID = uint16(0xFFFF)

var (
	sylTable   []string          // sylID -> canonical syllable string
	sylFirst   []byte            // sylID -> first ASCII letter ('a'..'z')
	sylToID    map[string]uint16 // canonical syllable string -> sylID
	sylIDCount int
)

func init() {
	all := pinyin.CanonicalSyllables()
	sylTable = make([]string, len(all))
	sylFirst = make([]byte, len(all))
	sylToID = make(map[string]uint16, len(all)*2)
	for i, s := range all {
		sylTable[i] = s
		if len(s) > 0 {
			sylFirst[i] = s[0]
		}
		sylToID[s] = uint16(i)
	}
	sylIDCount = len(all)
}

// trieNode is a 16-byte, zero-pointer CSR node in the unified Mandarin Syllable Trie.
// Children of any node are stored contiguously at nodes[childOff : childOff+childCount],
// grouped by sylFirst ('a'..'z') and sorted by descending maxSubScore within each letter group.
type trieNode struct {
	sylID       uint16 // syllable ID leading into this node (invalidSylID for root)
	childCount  uint16 // number of contiguous child nodes
	childOff    uint32 // start index of children in trie.nodes
	postOff     uint32 // offset into model's flat pyPostTable (zero posting data copied!)
	postCount   uint16 // number of postings at this exact syllable path
	maxSubScore int16  // quantized max(uniLP + postPenalty) across this node and its entire subtree
}

// syllableTrie is a flat, zero-GC-pointer prefix tree over all canonical Mandarin pinyin keys in a Model.
// It unifies full pinyin, incomplete trailing prefixes, single-letter initials, pure initials,
// and ALL 2^L mixed-pinyin combinations into one single traversal algorithm.
type syllableTrie struct {
	nodes         []trieNode
	rootBySyl     []int32    // sylID -> node index at depth 1 (-1 if absent)
	rootLetterOff [26]uint32 // 'a'..'z' -> start index of depth-1 children
	rootLetterEnd [26]uint32 // 'a'..'z' -> end index (exclusive) of depth-1 children
}

func buildSyllableTrie(m *model.Model) *syllableTrie {
	type buildNode struct {
		sylID       uint16
		postOff     uint32
		postCount   uint16
		maxSubScore int16
		children    []uint32
	}

	const minScore = int16(-32000)
	bNodes := make([]buildNode, 1, int(m.PinyinKeyCount)+1024)
	bNodes[0] = buildNode{sylID: invalidSylID, maxSubScore: minScore}

	// Fast child lookup for root (O(1) by sylID)
	rootMap := make([]uint32, sylIDCount)
	var postBuf [1]model.PinyinPosting

	m.ForEachPinyinKey(func(key []byte, postOff uint32, postCount uint16) {
		if len(key) == 0 || key[0] == '$' || postCount == 0 {
			return
		}
		cur := uint32(0)
		start := 0
		for i := 0; i <= len(key); i++ {
			if i < len(key) && key[i] != '\'' {
				continue
			}
			seg := key[start:i]
			start = i + 1
			sid, ok := sylToID[string(seg)]
			if !ok {
				return
			}
			if cur == 0 {
				next := rootMap[sid]
				if next == 0 {
					next = uint32(len(bNodes))
					bNodes = append(bNodes, buildNode{sylID: sid, maxSubScore: minScore})
					rootMap[sid] = next
					bNodes[0].children = append(bNodes[0].children, next)
				}
				cur = next
			} else {
				var next uint32
				for _, ch := range bNodes[cur].children {
					if bNodes[ch].sylID == sid {
						next = ch
						break
					}
				}
				if next == 0 {
					next = uint32(len(bNodes))
					bNodes = append(bNodes, buildNode{sylID: sid, maxSubScore: minScore})
					bNodes[cur].children = append(bNodes[cur].children, next)
				}
				cur = next
			}
		}

		// Model postings are pre-sorted by descending (uniLP + penalty), so posting #0 is the max score.
		p0 := m.ReadPinyinPostings(postOff, postCount, 1, postBuf[:0])
		if len(p0) > 0 {
			lp, _ := m.Unigram(p0[0].WordID)
			q := model.Quantize(lp + p0[0].Penalty)
			bNodes[cur].postOff = postOff
			bNodes[cur].postCount = postCount
			if q > bNodes[cur].maxSubScore {
				bNodes[cur].maxSubScore = q
			}
		}
	})

	// Bottom-up propagation of maxSubScore (parent index is always < child index by construction)
	for i := len(bNodes) - 1; i >= 0; i-- {
		best := bNodes[i].maxSubScore
		for _, ch := range bNodes[i].children {
			if bNodes[ch].maxSubScore > best {
				best = bNodes[ch].maxSubScore
			}
		}
		bNodes[i].maxSubScore = best
	}

	// Flatten into contiguous CSR order (BFS) with children grouped by (sylFirst, -maxSubScore, sylID)
	nodes := make([]trieNode, len(bNodes))
	oldToNew := make([]uint32, len(bNodes))
	queue := make([]uint32, 0, len(bNodes))
	queue = append(queue, 0)
	nextAlloc := uint32(1)

	for head := 0; head < len(queue); head++ {
		oldIdx := queue[head]
		newIdx := oldToNew[oldIdx]
		bn := &bNodes[oldIdx]

		childOff := nextAlloc
		childCount := len(bn.children)
		if childCount > 1 {
			sort.Slice(bn.children, func(a, b int) bool {
				ca, cb := &bNodes[bn.children[a]], &bNodes[bn.children[b]]
				fa, fb := sylFirst[ca.sylID], sylFirst[cb.sylID]
				if fa != fb {
					return fa < fb
				}
				if ca.maxSubScore != cb.maxSubScore {
					return ca.maxSubScore > cb.maxSubScore
				}
				return ca.sylID < cb.sylID
			})
		}

		for _, chOld := range bn.children {
			oldToNew[chOld] = nextAlloc
			nextAlloc++
			queue = append(queue, chOld)
		}

		nodes[newIdx] = trieNode{
			sylID:       bn.sylID,
			childCount:  uint16(childCount),
			childOff:    childOff,
			postOff:     bn.postOff,
			postCount:   bn.postCount,
			maxSubScore: bn.maxSubScore,
		}
	}

	t := &syllableTrie{
		nodes:     nodes,
		rootBySyl: make([]int32, sylIDCount),
	}
	for i := range t.rootBySyl {
		t.rootBySyl[i] = -1
	}

	// Precompute O(1) root lookup tables by sylID and by first letter
	root := nodes[0]
	for idx := root.childOff; idx < root.childOff+uint32(root.childCount); idx++ {
		sid := nodes[idx].sylID
		t.rootBySyl[sid] = int32(idx)
		fl := sylFirst[sid]
		if fl >= 'a' && fl <= 'z' {
			li := fl - 'a'
			if t.rootLetterEnd[li] == 0 {
				t.rootLetterOff[li] = idx
			}
			t.rootLetterEnd[li] = idx + 1
		}
	}
	return t
}

// findExact returns the child node index matching sylID, or -1 if absent.
func (t *syllableTrie) findExact(nodeIdx uint32, sylID uint16) int32 {
	if nodeIdx == 0 {
		if int(sylID) < len(t.rootBySyl) {
			return t.rootBySyl[sylID]
		}
		return -1
	}
	start, end := t.letterRange(nodeIdx, sylFirst[sylID])
	for idx := start; idx < end; idx++ {
		if t.nodes[idx].sylID == sylID {
			return int32(idx)
		}
	}
	return -1
}

// letterRange returns the contiguous child index range [start, end) under nodeIdx whose syllable starts with first.
// Children within [start, end) are sorted by descending maxSubScore!
func (t *syllableTrie) letterRange(nodeIdx uint32, first byte) (uint32, uint32) {
	if first < 'a' || first > 'z' {
		return 0, 0
	}
	if nodeIdx == 0 {
		li := first - 'a'
		return t.rootLetterOff[li], t.rootLetterEnd[li]
	}
	nd := t.nodes[nodeIdx]
	if nd.childCount == 0 {
		return 0, 0
	}
	base := nd.childOff
	cnt := uint32(nd.childCount)
	// Small fan-out: linear scan in L1 cache is faster than binary search
	if cnt <= 12 {
		i := uint32(0)
		for i < cnt && sylFirst[t.nodes[base+i].sylID] < first {
			i++
		}
		if i == cnt || sylFirst[t.nodes[base+i].sylID] != first {
			return 0, 0
		}
		start := base + i
		for i < cnt && sylFirst[t.nodes[base+i].sylID] == first {
			i++
		}
		return start, base + i
	}
	// Binary search first occurrence of letter `first`
	lo, hi := uint32(0), cnt
	for lo < hi {
		mid := (lo + hi) >> 1
		if sylFirst[t.nodes[base+mid].sylID] < first {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo == cnt || sylFirst[t.nodes[base+lo].sylID] != first {
		return 0, 0
	}
	start := base + lo
	end := start + 1
	limit := base + cnt
	for end < limit && sylFirst[t.nodes[end].sylID] == first {
		end++
	}
	return start, end
}

// runeMatchesSeg checks whether rune r can be pronounced as seg (a full syllable like "dao" or digraph "zh")
// using the trie's O(1) root index directly (zero extra caches!).
func (t *syllableTrie) runeMatchesSeg(m *model.Model, r rune, seg string) bool {
	if len(seg) < 2 && !pinyin.IsFullSyllable(seg) {
		return true
	}
	var rb [4]byte
	rBytes := []byte(string(r))
	_ = rb
	checkNode := func(nodeIdx int32) bool {
		if nodeIdx < 0 {
			return false
		}
		nd := t.nodes[nodeIdx]
		if nd.postCount == 0 {
			return false
		}
		var buf [128]model.PinyinPosting
		posts := m.ReadPinyinPostings(nd.postOff, nd.postCount, 120, buf[:0])
		for _, p := range posts {
			if m.WordCharLen(p.WordID) == 1 && bytes.Equal(m.WordBytes(p.WordID), rBytes) {
				return true
			}
		}
		return false
	}

	if sid, ok := sylToID[seg]; ok {
		return checkNode(t.rootBySyl[sid])
	}
	// Digraph or prefix (e.g. "zh", "ch", "sh")
	start, end := t.letterRange(0, seg[0])
	for idx := start; idx < end; idx++ {
		if strings.HasPrefix(sylTable[t.nodes[idx].sylID], seg) {
			if checkNode(int32(idx)) {
				return true
			}
		}
	}
	return false
}

// wordMatchesSegments verifies that word's runes satisfy all full-syllable / digraph constraints in segs.
func (t *syllableTrie) wordMatchesSegments(m *model.Model, word string, segs []string) bool {
	k := 0
	for _, r := range word {
		if k >= len(segs) {
			return false
		}
		if !t.runeMatchesSeg(m, r, segs[k]) {
			return false
		}
		k++
	}
	return k == len(segs)
}

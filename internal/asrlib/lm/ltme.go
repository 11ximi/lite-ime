package lm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"

	"github.com/11ximi/lite-ime/internal/asrlib/ctc"
)

const (
	ltmeMagic       = "LTME"
	ltmeHeaderSize  = 128
	ltmeProbScale   = 1000.0
	bosWordID       = uint32(0)
	eosWordID       = uint32(1)
	vocabEntrySize  = 12
	keyEntrySize    = 16
	pinyinPostSize  = 8
	bigramEntrySize = 8
	trigramSize     = 7
)

// Model is a zero-pointer read-only loader for lite-ime's flat binary .lm (LTME v1/v2) files.
type Model struct {
	data            []byte
	VocabCount      uint32
	PinyinKeyCount  uint32
	PinyinPostCount uint32
	BigramCount     uint32
	TrigramCount    uint32

	strPoolOff     uint64
	vocabOff       uint64
	pyKeyPoolOff   uint64
	pyKeyTableOff  uint64
	pyPostTableOff uint64
	biIdxOff       uint64
	biTableOff     uint64
	triIdxOff      uint64
	triTableOff    uint64

	wordToID map[string]uint32 // lazily built only if Hanzi-mode rescoring is used
}

// LoadFile loads a lite-ime .lm file.
func LoadFile(path string) (*Model, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return OpenBytes(b)
}

// OpenBytes parses a lite-ime LTME v1/v2 binary slab without copying.
func OpenBytes(b []byte) (*Model, error) {
	if len(b) < ltmeHeaderSize {
		return nil, errors.New("lm: file too small")
	}
	if string(b[0:4]) != ltmeMagic {
		return nil, fmt.Errorf("lm: invalid magic %q", string(b[0:4]))
	}
	ver := binary.LittleEndian.Uint32(b[4:8])
	if ver != 1 && ver != 2 {
		return nil, fmt.Errorf("lm: unsupported LTME version %d", ver)
	}
	m := &Model{
		data:            b,
		VocabCount:      binary.LittleEndian.Uint32(b[8:12]),
		PinyinKeyCount:  binary.LittleEndian.Uint32(b[12:16]),
		PinyinPostCount: binary.LittleEndian.Uint32(b[16:20]),
		BigramCount:     binary.LittleEndian.Uint32(b[28:32]),
		TrigramCount:    binary.LittleEndian.Uint32(b[32:36]),
		strPoolOff:      binary.LittleEndian.Uint64(b[40:48]),
		vocabOff:        binary.LittleEndian.Uint64(b[56:64]),
		pyKeyPoolOff:    binary.LittleEndian.Uint64(b[64:72]),
		pyKeyTableOff:   binary.LittleEndian.Uint64(b[72:80]),
		pyPostTableOff:  binary.LittleEndian.Uint64(b[80:88]),
		biIdxOff:        binary.LittleEndian.Uint64(b[112:120]),
		biTableOff:      binary.LittleEndian.Uint64(b[120:128]),
	}
	biEnd := align8(m.biTableOff + uint64(m.BigramCount)*bigramEntrySize)
	m.triIdxOff = biEnd
	m.triTableOff = align8(m.triIdxOff + uint64(m.VocabCount+1)*4)
	end := m.triTableOff + uint64(m.TrigramCount)*trigramSize
	if uint64(len(b)) < end {
		return nil, fmt.Errorf("lm: truncated file: have %d need %d", len(b), end)
	}
	return m, nil
}

func align8(n uint64) uint64 {
	return (n + 7) &^ 7
}

func dequant(q int16) float64 {
	return float64(q) / ltmeProbScale
}

func readUint40(b []byte) uint64 {
	return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 | uint64(b[4])<<32
}

// Word returns the UTF-8 word string for id.
func (m *Model) Word(id uint32) string {
	if id >= m.VocabCount {
		return ""
	}
	off := m.vocabOff + uint64(id)*vocabEntrySize
	strOff := binary.LittleEndian.Uint32(m.data[off : off+4])
	strLen := m.data[off+4]
	start := m.strPoolOff + uint64(strOff)
	return string(m.data[start : start+uint64(strLen)])
}

// Unigram returns (log10Prob, backoffWeight).
func (m *Model) Unigram(id uint32) (float64, float64) {
	if id >= m.VocabCount {
		return -10.0, 0.0
	}
	off := m.vocabOff + uint64(id)*vocabEntrySize
	lp := int16(binary.LittleEndian.Uint16(m.data[off+6 : off+8]))
	bo := int16(binary.LittleEndian.Uint16(m.data[off+8 : off+10]))
	return dequant(lp), dequant(bo)
}

// PinyinPosting is one candidate word for a syllable sequence key like "jin'tian".
type PinyinPosting struct {
	WordID  uint32
	Penalty float64
}

// LookupPinyin finds up to limit candidate words for an exact pinyin key.
func (m *Model) LookupPinyin(key string, limit int, dst []PinyinPosting) []PinyinPosting {
	dst = dst[:0]
	if m.PinyinKeyCount == 0 {
		return dst
	}
	kb := []byte(key)
	lo, hi := 0, int(m.PinyinKeyCount)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		eOff := m.pyKeyTableOff + uint64(mid)*keyEntrySize
		kOff := binary.LittleEndian.Uint32(m.data[eOff : eOff+4])
		kLen := binary.LittleEndian.Uint16(m.data[eOff+4 : eOff+6])
		cur := m.data[m.pyKeyPoolOff+uint64(kOff) : m.pyKeyPoolOff+uint64(kOff)+uint64(kLen)]
		cmp := bytes.Compare(cur, kb)
		if cmp < 0 {
			lo = mid + 1
		} else if cmp > 0 {
			hi = mid
		} else {
			postCount := int(binary.LittleEndian.Uint16(m.data[eOff+6 : eOff+8]))
			postOff := binary.LittleEndian.Uint32(m.data[eOff+8 : eOff+12])
			if limit > 0 && postCount > limit {
				postCount = limit
			}
			base := m.pyPostTableOff + uint64(postOff)*pinyinPostSize
			for i := 0; i < postCount; i++ {
				p := base + uint64(i)*pinyinPostSize
				wid := binary.LittleEndian.Uint32(m.data[p : p+4])
				pen := int16(binary.LittleEndian.Uint16(m.data[p+4 : p+6]))
				dst = append(dst, PinyinPosting{WordID: wid, Penalty: dequant(pen)})
			}
			return dst
		}
	}
	return dst
}

func (m *Model) lookupBigram(w1, w2 uint32) (float64, float64, bool) {
	if w1 >= m.VocabCount {
		return 0, 0, false
	}
	idxPos := m.biIdxOff + uint64(w1)*4
	lo := int(binary.LittleEndian.Uint32(m.data[idxPos : idxPos+4]))
	hi := int(binary.LittleEndian.Uint32(m.data[idxPos+4 : idxPos+8]))
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		p := m.biTableOff + uint64(mid)*bigramEntrySize
		curW2 := binary.LittleEndian.Uint32(m.data[p : p+4])
		if curW2 < w2 {
			lo = mid + 1
		} else if curW2 > w2 {
			hi = mid
		} else {
			lp := int16(binary.LittleEndian.Uint16(m.data[p+4 : p+6]))
			bo := int16(binary.LittleEndian.Uint16(m.data[p+6 : p+8]))
			return dequant(lp), dequant(bo), true
		}
	}
	return 0, 0, false
}

func (m *Model) lookupTrigram(w1, w2, w3 uint32) (float64, bool) {
	if w1 >= m.VocabCount || m.TrigramCount == 0 {
		return 0, false
	}
	idxPos := m.triIdxOff + uint64(w1)*4
	lo := int(binary.LittleEndian.Uint32(m.data[idxPos : idxPos+4]))
	hi := int(binary.LittleEndian.Uint32(m.data[idxPos+4 : idxPos+8]))
	target := (uint64(w2) << 18) | uint64(w3)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		p := m.triTableOff + uint64(mid)*trigramSize
		cur := readUint40(m.data[p : p+5])
		if cur < target {
			lo = mid + 1
		} else if cur > target {
			hi = mid
		} else {
			lp := int16(binary.LittleEndian.Uint16(m.data[p+5 : p+7]))
			return dequant(lp), true
		}
	}
	return 0, false
}

// Score2 computes backed-off log10 P(w2 | w1).
func (m *Model) Score2(w1, w2 uint32) float64 {
	if lp, _, ok := m.lookupBigram(w1, w2); ok {
		return lp
	}
	_, bo1 := m.Unigram(w1)
	lp2, _ := m.Unigram(w2)
	return bo1 + lp2
}

// Score3 computes backed-off log10 P(w3 | w1, w2).
func (m *Model) Score3(w1, w2, w3 uint32) float64 {
	if w1 != ^uint32(0) {
		if lp, ok := m.lookupTrigram(w1, w2, w3); ok {
			return lp
		}
		_, bo12, ok12 := m.lookupBigram(w1, w2)
		if ok12 {
			return bo12 + m.Score2(w2, w3)
		}
	}
	return m.Score2(w2, w3)
}

type decodeState struct {
	w1    uint32
	w2    uint32
	score float64
	text  string
}

// DecodePinyin decodes a sequence of canonical Pinyin syllables into Chinese text using 3-gram beam search.
// Returns (bestText, log10Score).
func (m *Model) DecodePinyin(syllables []string, beamWidth int) (string, float64) {
	n := len(syllables)
	if n == 0 {
		return "", 0
	}
	if beamWidth <= 0 {
		beamWidth = 32
	}
	const maxWordSyls = 4
	const maxPost = 24
	const eosWeight = 0.85

	layers := make([][]decodeState, n+1)
	layers[0] = []decodeState{{w1: ^uint32(0), w2: bosWordID, score: 0, text: ""}}

	var posts []PinyinPosting
	for i := 0; i < n; i++ {
		if len(layers[i]) == 0 {
			continue
		}
		// Keep top beamWidth states at position i
		if len(layers[i]) > beamWidth {
			sort.Slice(layers[i], func(a, b int) bool { return layers[i][a].score > layers[i][b].score })
			layers[i] = layers[i][:beamWidth]
		}
		// Deduplicate by (w1, w2) state
		type pair struct{ a, b uint32 }
		bestByPair := make(map[pair]decodeState, len(layers[i]))
		for _, st := range layers[i] {
			k := pair{st.w1, st.w2}
			if prev, ok := bestByPair[k]; !ok || st.score > prev.score {
				bestByPair[k] = st
			}
		}

		for span := 1; span <= maxWordSyls && i+span <= n; span++ {
			key := strings.Join(syllables[i:i+span], "'")
			posts = m.LookupPinyin(key, maxPost, posts)
			if len(posts) == 0 && span == 1 {
				// Unknown syllable fallback: emit raw syllable with penalty
				for _, st := range bestByPair {
					layers[i+1] = append(layers[i+1], decodeState{
						w1:    st.w2,
						w2:    bosWordID,
						score: st.score - 8.0,
						text:  st.text + syllables[i],
					})
				}
				continue
			}
			for _, p := range posts {
				word := m.Word(p.WordID)
				for _, st := range bestByPair {
					sc := st.score + m.Score3(st.w1, st.w2, p.WordID) + p.Penalty
					layers[i+span] = append(layers[i+span], decodeState{
						w1:    st.w2,
						w2:    p.WordID,
						score: sc,
						text:  st.text + word,
					})
				}
			}
		}
	}

	if len(layers[n]) == 0 {
		return strings.Join(syllables, " "), -100.0
	}
	bestIdx := 0
	bestScore := -1e30
	for i, st := range layers[n] {
		s := st.score + eosWeight*m.Score3(st.w1, st.w2, eosWordID)
		if s > bestScore {
			bestScore = s
			bestIdx = i
		}
	}
	return layers[n][bestIdx].text, bestScore
}

// RescorePinyinHypotheses combines acoustic CTC scores (natural log) with lite-ime 3-gram LM scores (log10 -> ln)
// plus a per-syllable insertion bonus to compensate for negative LM log-probabilities on longer utterances.
func (m *Model) RescorePinyinHypotheses(hyps []ctc.Hypothesis, lmWeight float64) (bestText, bestPinyin string, bestScore float64) {
	if len(hyps) == 0 {
		return "", "", 0
	}
	if lmWeight <= 0 {
		lmWeight = 0.6
	}
	const tokenBonus = 1.5
	bestScore = -1e30
	for _, h := range hyps {
		txt, lmLog10 := m.DecodePinyin(h.Tokens, 32)
		lmLn := lmLog10 * math.Ln10
		combined := h.Score + lmWeight*lmLn + tokenBonus*float64(len(h.Tokens))
		if combined > bestScore {
			bestScore = combined
			bestText = txt
			bestPinyin = strings.Join(h.Tokens, " ")
		}
	}
	return bestText, bestPinyin, bestScore
}

func (m *Model) ensureWordMap() {
	if m.wordToID != nil {
		return
	}
	m.wordToID = make(map[string]uint32, m.VocabCount)
	for id := uint32(2); id < m.VocabCount; id++ {
		w := m.Word(id)
		if w != "" {
			if _, exists := m.wordToID[w]; !exists {
				m.wordToID[w] = id
			}
		}
	}
}

// ScoreHanziText computes an approximate 3-gram natural-log LM score for a Chinese character string
// using greedy longest-word segmentation against the lite-ime vocabulary.
func (m *Model) ScoreHanziText(text string) float64 {
	m.ensureWordMap()
	runes := []rune(text)
	if len(runes) == 0 {
		return 0
	}
	var ids []uint32
	for i := 0; i < len(runes); {
		matched := false
		for l := min(4, len(runes)-i); l >= 1; l-- {
			if id, ok := m.wordToID[string(runes[i:i+l])]; ok {
				ids = append(ids, id)
				i += l
				matched = true
				break
			}
		}
		if !matched {
			ids = append(ids, ^uint32(0)) // OOV penalty marker
			i++
		}
	}
	w1, w2 := ^uint32(0), bosWordID
	var log10Sum float64
	for _, id := range ids {
		if id == ^uint32(0) {
			log10Sum -= 6.5
			w1, w2 = ^uint32(0), bosWordID
			continue
		}
		log10Sum += m.Score3(w1, w2, id)
		w1, w2 = w2, id
	}
	log10Sum += 0.85 * m.Score3(w1, w2, eosWordID)
	return log10Sum * math.Ln10
}

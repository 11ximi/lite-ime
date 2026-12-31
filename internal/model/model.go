package model

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
)

const (
	Magic      = "LTME"
	Version    = uint32(2) // v2 adds optional JSON metadata trailer; OpenBytes remains backward-compatible with v1
	HeaderSize = 128
	ProbScale  = 1000.0 // int16 stores log10(prob) * 1000, range [-32.768, 32.767]
	BOSWordID  = uint32(0)
	EOSWordID  = uint32(1)
	MaxVocabID = (1 << 18) - 1 // 262,143 words so (w2<<18 | w3) fits in 36 bits (5 bytes)
)

// Metadata records provenance & build parameters inside v2 .lm files.
type Metadata struct {
	Rank          *RankModel          `json:"rank,omitempty"`
	Abbreviations map[string][]uint32 `json:"abbreviations,omitempty"`
	AbbrevExtra   map[string][]string `json:"abbrev_extra,omitempty"`
	ModelVersion  string              `json:"model_version,omitempty"`
	TrainedAt     string              `json:"trained_at,omitempty"`
	GitCommit     string              `json:"git_commit,omitempty"`
	CorpusSpec    string              `json:"corpus_spec,omitempty"`
	Smoothing     string              `json:"smoothing,omitempty"`
	Pruning       string              `json:"pruning,omitempty"`
}

const (
	vocabEntrySize   = 12 // StrOff(4) + StrLen(1) + CharLen(1) + LogProb(2) + Backoff(2) + LogLexicon(2)
	keyEntrySize     = 16 // KeyOff(4) + KeyLen(2) + PostCount(2) + PostOff(4) + Pad(4)
	pinyinPostSize   = 8  // WordID(4) + Penalty(2) + Pad(2)
	initPostSize     = 4  // WordID(4)
	bigramEntrySize  = 8  // W2(4) + LogProb(2) + Backoff(2)
	trigramEntrySize = 7  // W2W3(5) + LogProb(2)
)

// Quantize converts a log10 probability or backoff weight to int16.
func Quantize(v float64) int16 {
	q := int(v * ProbScale)
	if q < -32767 {
		q = -32767
	}
	if q > 32767 {
		q = 32767
	}
	return int16(q)
}

// Dequantize converts an int16 quantized log10 value back to float64.
func Dequantize(q int16) float64 {
	return float64(q) / ProbScale
}

// Model is a zero-pointer flat binary language model backed by a single []byte slab.
type Model struct {
	data []byte

	FormatVersion   uint32
	Meta            Metadata
	VocabCount      uint32
	PinyinKeyCount  uint32
	PinyinPostCount uint32
	InitKeyCount    uint32
	InitPostCount   uint32
	BigramCount     uint32
	TrigramCount    uint32

	strPoolOff     uint64
	strPoolLen     uint64
	vocabOff       uint64
	pyKeyPoolOff   uint64
	pyKeyTableOff  uint64
	pyPostTableOff uint64
	inKeyPoolOff   uint64
	inKeyTableOff  uint64
	inPostTableOff uint64
	biIdxOff       uint64
	biTableOff     uint64
	triIdxOff      uint64
	triTableOff    uint64
}

// LoadFile loads a binary .lm model into a single contiguous byte slice (zero internal GC pointers).
func LoadFile(path string) (*Model, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return OpenBytes(b)
}

// OpenBytes parses a flat .lm byte slab without copying.
func OpenBytes(b []byte) (*Model, error) {
	if len(b) < HeaderSize {
		return nil, errors.New("model file too small")
	}
	if string(b[0:4]) != Magic {
		return nil, fmt.Errorf("invalid model magic: %q", string(b[0:4]))
	}
	ver := binary.LittleEndian.Uint32(b[4:8])
	if ver != 1 && ver != 2 {
		return nil, fmt.Errorf("unsupported model version: %d", ver)
	}
	m := &Model{
		data:            b,
		FormatVersion:   ver,
		VocabCount:      binary.LittleEndian.Uint32(b[8:12]),
		PinyinKeyCount:  binary.LittleEndian.Uint32(b[12:16]),
		PinyinPostCount: binary.LittleEndian.Uint32(b[16:20]),
		InitKeyCount:    binary.LittleEndian.Uint32(b[20:24]),
		InitPostCount:   binary.LittleEndian.Uint32(b[24:28]),
		BigramCount:     binary.LittleEndian.Uint32(b[28:32]),
		TrigramCount:    binary.LittleEndian.Uint32(b[32:36]),
		strPoolOff:      binary.LittleEndian.Uint64(b[40:48]),
		strPoolLen:      binary.LittleEndian.Uint64(b[48:56]),
		vocabOff:        binary.LittleEndian.Uint64(b[56:64]),
		pyKeyPoolOff:    binary.LittleEndian.Uint64(b[64:72]),
		pyKeyTableOff:   binary.LittleEndian.Uint64(b[72:80]),
		pyPostTableOff:  binary.LittleEndian.Uint64(b[80:88]),
		inKeyPoolOff:    binary.LittleEndian.Uint64(b[88:96]),
		inKeyTableOff:   binary.LittleEndian.Uint64(b[96:104]),
		inPostTableOff:  binary.LittleEndian.Uint64(b[104:112]),
		biIdxOff:        binary.LittleEndian.Uint64(b[112:120]),
		biTableOff:      binary.LittleEndian.Uint64(b[120:128]),
	}
	// Derive trigram offsets right after bigram table (aligned to 8 bytes)
	biEnd := align8(m.biTableOff + uint64(m.BigramCount)*bigramEntrySize)
	m.triIdxOff = biEnd
	m.triTableOff = align8(m.triIdxOff + uint64(m.VocabCount+1)*4)
	end := m.triTableOff + uint64(m.TrigramCount)*trigramEntrySize
	if uint64(len(b)) < end {
		return nil, fmt.Errorf("model file truncated: have %d, need %d", len(b), end)
	}
	if ver >= 2 {
		metaOff := align8(end)
		if metaOff+4 <= uint64(len(b)) {
			metaLen := uint64(binary.LittleEndian.Uint32(b[metaOff : metaOff+4]))
			if metaLen > 0 && metaOff+4+metaLen <= uint64(len(b)) {
				_ = json.Unmarshal(b[metaOff+4:metaOff+4+metaLen], &m.Meta)
			}
		}
	}
	return m, nil
}

// RankModel holds additive log10 weights for a frozen feature schema.
// A nil model preserves the original decoder for older files.
type RankModel struct {
	Schema   string    `json:"schema"`
	Weights  []float64 `json:"weights"`
	Scale    float64   `json:"scale"`
	Examples int       `json:"examples"`
	Excluded string    `json:"excluded,omitempty"`
}

// WriteWithRank appends the trained parameters in the existing v2 metadata
// trailer. Never overwrite the training input or an installed model.
func (m *Model) WriteWithRank(path string, rank RankModel) error {
	meta := m.Meta
	meta.Rank = &rank
	return m.WriteWithMeta(path, meta)
}

// WriteWithMeta writes a copy of the model with a replaced metadata trailer.
// The base tables remain byte-identical; existing metadata fields are kept by
// the caller unless intentionally changed.
func (m *Model) WriteWithMeta(path string, meta Metadata) error {
	if m.FormatVersion != 2 {
		return errors.New("metadata requires v2 model")
	}
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	off := align8(m.triTableOff + uint64(m.TrigramCount)*trigramEntrySize)
	if off > uint64(len(m.data)) {
		return errors.New("missing model trailer")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	if _, err = f.Write(m.data[:off]); err == nil {
		trailer := binary.LittleEndian.AppendUint32(nil, uint32(len(b)))
		_, err = f.Write(append(trailer, b...))
	}
	return errors.Join(err, f.Close())
}

// SizeBytes returns total binary size in bytes.
func (m *Model) SizeBytes() int {
	return len(m.data)
}

// Word returns the UTF-8 string for wordID.
func (m *Model) Word(id uint32) string {
	b := m.WordBytes(id)
	if len(b) == 0 {
		return ""
	}
	return string(b)
}

// WordBytes returns a zero-allocation slice of the UTF-8 bytes for wordID backed by the model slab.
func (m *Model) WordBytes(id uint32) []byte {
	if id >= m.VocabCount {
		return nil
	}
	off := m.vocabOff + uint64(id)*vocabEntrySize
	strOff := binary.LittleEndian.Uint32(m.data[off : off+4])
	strLen := m.data[off+4]
	start := m.strPoolOff + uint64(strOff)
	return m.data[start : start+uint64(strLen)]
}

// WordCharLen returns the Chinese rune count of wordID.
func (m *Model) WordCharLen(id uint32) int {
	if id >= m.VocabCount {
		return 0
	}
	off := m.vocabOff + uint64(id)*vocabEntrySize
	return int(m.data[off+5])
}

// LexiconLogProb returns the independent lexicon prior, or zero if absent.
// The last two bytes were reserved and zero-filled by earlier writers.
func (m *Model) LexiconLogProb(id uint32) float64 {
	if id >= m.VocabCount {
		return 0
	}
	off := m.vocabOff + uint64(id)*vocabEntrySize
	return Dequantize(int16(binary.LittleEndian.Uint16(m.data[off+10 : off+12])))
}

// Unigram returns (log10Prob, backoffWeight) for wordID.
func (m *Model) Unigram(id uint32) (float64, float64) {
	if id >= m.VocabCount {
		return -10.0, 0.0
	}
	off := m.vocabOff + uint64(id)*vocabEntrySize
	lp := int16(binary.LittleEndian.Uint16(m.data[off+6 : off+8]))
	bo := int16(binary.LittleEndian.Uint16(m.data[off+8 : off+10]))
	return Dequantize(lp), Dequantize(bo)
}

// PinyinPosting is a candidate word matching a pinyin key.
type PinyinPosting struct {
	WordID  uint32
	Penalty float64
}

// ForEachPinyinKey iterates every pinyin key entry in the model with zero heap allocations.
func (m *Model) ForEachPinyinKey(fn func(key []byte, postOff uint32, postCount uint16)) {
	for idx := uint32(0); idx < m.PinyinKeyCount; idx++ {
		eOff := m.pyKeyTableOff + uint64(idx)*keyEntrySize
		kOff := binary.LittleEndian.Uint32(m.data[eOff : eOff+4])
		kLen := binary.LittleEndian.Uint16(m.data[eOff+4 : eOff+6])
		postCount := binary.LittleEndian.Uint16(m.data[eOff+6 : eOff+8])
		postOff := binary.LittleEndian.Uint32(m.data[eOff+8 : eOff+12])
		cur := m.data[m.pyKeyPoolOff+uint64(kOff) : m.pyKeyPoolOff+uint64(kOff)+uint64(kLen)]
		fn(cur, postOff, postCount)
	}
}

// ReadPinyinPostings reads up to limit postings directly from a known (postOff, postCount) range.
func (m *Model) ReadPinyinPostings(postOff uint32, postCount uint16, limit int, dst []PinyinPosting) []PinyinPosting {
	dst = dst[:0]
	n := int(postCount)
	if limit > 0 && n > limit {
		n = limit
	}
	base := m.pyPostTableOff + uint64(postOff)*pinyinPostSize
	for i := 0; i < n; i++ {
		p := base + uint64(i)*pinyinPostSize
		wid := binary.LittleEndian.Uint32(m.data[p : p+4])
		pen := int16(binary.LittleEndian.Uint16(m.data[p+4 : p+6]))
		dst = append(dst, PinyinPosting{
			WordID:  wid,
			Penalty: Dequantize(pen),
		})
	}
	return dst
}

// LookupPinyin returns up to limit words matching an exact syllable key like "jin'tian".
func (m *Model) LookupPinyin(key string, limit int, dst []PinyinPosting) []PinyinPosting {
	return m.LookupPinyinBytes([]byte(key), limit, dst)
}

// LookupPinyinBytes is a zero-allocation variant of LookupPinyin taking a byte slice key.
func (m *Model) LookupPinyinBytes(kb []byte, limit int, dst []PinyinPosting) []PinyinPosting {
	dst = dst[:0]
	if m.PinyinKeyCount == 0 {
		return dst
	}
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
				dst = append(dst, PinyinPosting{
					WordID:  wid,
					Penalty: Dequantize(pen),
				})
			}
			return dst
		}
	}
	return dst
}

// LookupPinyinPrefix scans all pinyin keys starting with keyPrefix that contain no additional '\” separator
// after keyPrefix (i.e. matching the last syllable as a prefix, e.g. "ce's" -> "ce'shi", "ce'suo", "ce'suan"),
// returning up to limit highest-scoring postings.
func (m *Model) LookupPinyinPrefix(keyPrefix string, limit int, dst []PinyinPosting) []PinyinPosting {
	return m.LookupPinyinPrefixBytes([]byte(keyPrefix), limit, dst)
}

// LookupPinyinPrefixBytes is a zero-allocation variant of LookupPinyinPrefix.
func (m *Model) LookupPinyinPrefixBytes(kb []byte, limit int, dst []PinyinPosting) []PinyinPosting {
	dst = dst[:0]
	if m.PinyinKeyCount == 0 || len(kb) == 0 {
		return dst
	}
	lo, hi := 0, int(m.PinyinKeyCount)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		eOff := m.pyKeyTableOff + uint64(mid)*keyEntrySize
		kOff := binary.LittleEndian.Uint32(m.data[eOff : eOff+4])
		kLen := binary.LittleEndian.Uint16(m.data[eOff+4 : eOff+6])
		cur := m.data[m.pyKeyPoolOff+uint64(kOff) : m.pyKeyPoolOff+uint64(kOff)+uint64(kLen)]
		if bytes.Compare(cur, kb) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}

	type scoredPost struct {
		post  PinyinPosting
		score float64
	}
	var stackBuf [64]scoredPost
	collected := stackBuf[:0]
	for idx := lo; idx < int(m.PinyinKeyCount); idx++ {
		eOff := m.pyKeyTableOff + uint64(idx)*keyEntrySize
		kOff := binary.LittleEndian.Uint32(m.data[eOff : eOff+4])
		kLen := binary.LittleEndian.Uint16(m.data[eOff+4 : eOff+6])
		cur := m.data[m.pyKeyPoolOff+uint64(kOff) : m.pyKeyPoolOff+uint64(kOff)+uint64(kLen)]
		if !bytes.HasPrefix(cur, kb) {
			break
		}
		if bytes.IndexByte(cur[len(kb):], '\'') >= 0 {
			continue
		}
		postCount := int(binary.LittleEndian.Uint16(m.data[eOff+6 : eOff+8]))
		postOff := binary.LittleEndian.Uint32(m.data[eOff+8 : eOff+12])
		take := postCount
		if take > 6 {
			take = 6
		}
		base := m.pyPostTableOff + uint64(postOff)*pinyinPostSize
		for i := 0; i < take; i++ {
			p := base + uint64(i)*pinyinPostSize
			wid := binary.LittleEndian.Uint32(m.data[p : p+4])
			pen := Dequantize(int16(binary.LittleEndian.Uint16(m.data[p+4 : p+6])))
			lp, _ := m.Unigram(wid)
			collected = append(collected, scoredPost{
				post:  PinyinPosting{WordID: wid, Penalty: pen},
				score: lp + pen,
			})
		}
	}
	if len(collected) == 0 {
		return dst
	}
	sort.Slice(collected, func(i, j int) bool {
		return collected[i].score > collected[j].score
	})
	if limit > 0 && len(collected) > limit {
		collected = collected[:limit]
	}
	for _, sp := range collected {
		dst = append(dst, sp.post)
	}
	return dst
}

// LookupInitials returns up to limit words matching an abbreviation key like "z'g" or "j't't'q".
func (m *Model) LookupInitials(key string, limit int, dst []uint32) []uint32 {
	dst = dst[:0]
	if m.InitKeyCount == 0 {
		return dst
	}
	kb := []byte(key)
	lo, hi := 0, int(m.InitKeyCount)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		eOff := m.inKeyTableOff + uint64(mid)*keyEntrySize
		kOff := binary.LittleEndian.Uint32(m.data[eOff : eOff+4])
		kLen := binary.LittleEndian.Uint16(m.data[eOff+4 : eOff+6])
		cur := m.data[m.inKeyPoolOff+uint64(kOff) : m.inKeyPoolOff+uint64(kOff)+uint64(kLen)]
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
			base := m.inPostTableOff + uint64(postOff)*initPostSize
			for i := 0; i < postCount; i++ {
				p := base + uint64(i)*initPostSize
				dst = append(dst, binary.LittleEndian.Uint32(m.data[p:p+4]))
			}
			return dst
		}
	}
	return dst
}

// LookupBigram looks up (w1, w2) -> (logProb, backoff, found).
func (m *Model) LookupBigram(w1, w2 uint32) (float64, float64, bool) {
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
			return Dequantize(lp), Dequantize(bo), true
		}
	}
	return 0, 0, false
}

// LookupTrigram looks up (w1, w2, w3) -> (logProb, found).
func (m *Model) LookupTrigram(w1, w2, w3 uint32) (float64, bool) {
	if w1 >= m.VocabCount || m.TrigramCount == 0 {
		return 0, false
	}
	idxPos := m.triIdxOff + uint64(w1)*4
	lo := int(binary.LittleEndian.Uint32(m.data[idxPos : idxPos+4]))
	hi := int(binary.LittleEndian.Uint32(m.data[idxPos+4 : idxPos+8]))
	target := (uint64(w2) << 18) | uint64(w3)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		p := m.triTableOff + uint64(mid)*trigramEntrySize
		cur := readUint40(m.data[p : p+5])
		if cur < target {
			lo = mid + 1
		} else if cur > target {
			hi = mid
		} else {
			lp := int16(binary.LittleEndian.Uint16(m.data[p+5 : p+7]))
			return Dequantize(lp), true
		}
	}
	return 0, false
}

// Score3 computes backed-off log10 P(w3 | w1, w2).
// If w1 == ^uint32(0), falls back directly to bigram P(w3 | w2).
func (m *Model) Score3(w1, w2, w3 uint32) float64 {
	if w1 != ^uint32(0) {
		if lp, ok := m.LookupTrigram(w1, w2, w3); ok {
			return lp
		}
		// Need backoff(w1, w2) if bigram (w1, w2) exists
		_, bo12, ok12 := m.LookupBigram(w1, w2)
		if !ok12 {
			bo12 = 0.0
		}
		return bo12 + m.Score2(w2, w3)
	}
	return m.Score2(w2, w3)
}

// Score2 computes backed-off log10 P(w2 | w1).
func (m *Model) Score2(w1, w2 uint32) float64 {
	if lp, _, ok := m.LookupBigram(w1, w2); ok {
		return lp
	}
	_, bo1 := m.Unigram(w1)
	lp2, _ := m.Unigram(w2)
	return bo1 + lp2
}

// ---------- Writer ----------

type BuildVocab struct {
	LexiconLogProb float64
	Word           string
	CharLen        uint8
	LogProb        float64
	Backoff        float64
}

type BuildPinyinKey struct {
	Key      string
	Postings []PinyinPosting
}

type BuildInitKey struct {
	Key     string
	WordIDs []uint32
}

type BuildBigram struct {
	W1      uint32
	W2      uint32
	LogProb float64
	Backoff float64
}

type BuildTrigram struct {
	W1      uint32
	W2      uint32
	W3      uint32
	LogProb float64
}

type BuildData struct {
	Meta       Metadata
	Vocab      []BuildVocab
	PinyinKeys []BuildPinyinKey
	InitKeys   []BuildInitKey
	Bigrams    []BuildBigram
	Trigrams   []BuildTrigram
}

// WriteFile serializes BuildData into the compact flat binary .lm format.
func WriteFile(path string, bd *BuildData) error {
	if len(bd.Vocab) > MaxVocabID+1 {
		return fmt.Errorf("vocab size %d exceeds max %d", len(bd.Vocab), MaxVocabID+1)
	}

	// Sort keys & n-grams to guarantee binary search invariants
	sort.Slice(bd.PinyinKeys, func(i, j int) bool { return bd.PinyinKeys[i].Key < bd.PinyinKeys[j].Key })
	sort.Slice(bd.InitKeys, func(i, j int) bool { return bd.InitKeys[i].Key < bd.InitKeys[j].Key })
	sort.Slice(bd.Bigrams, func(i, j int) bool {
		if bd.Bigrams[i].W1 != bd.Bigrams[j].W1 {
			return bd.Bigrams[i].W1 < bd.Bigrams[j].W1
		}
		return bd.Bigrams[i].W2 < bd.Bigrams[j].W2
	})
	sort.Slice(bd.Trigrams, func(i, j int) bool {
		if bd.Trigrams[i].W1 != bd.Trigrams[j].W1 {
			return bd.Trigrams[i].W1 < bd.Trigrams[j].W1
		}
		if bd.Trigrams[i].W2 != bd.Trigrams[j].W2 {
			return bd.Trigrams[i].W2 < bd.Trigrams[j].W2
		}
		return bd.Trigrams[i].W3 < bd.Trigrams[j].W3
	})

	// Build string pools & count postings
	var strPool bytes.Buffer
	strOffsets := make([]uint32, len(bd.Vocab))
	for i, v := range bd.Vocab {
		strOffsets[i] = uint32(strPool.Len())
		strPool.WriteString(v.Word)
	}

	var pyKeyPool bytes.Buffer
	pyKeyOffsets := make([]uint32, len(bd.PinyinKeys))
	var pyPostCount uint32
	for i, pk := range bd.PinyinKeys {
		pyKeyOffsets[i] = uint32(pyKeyPool.Len())
		pyKeyPool.WriteString(pk.Key)
		pyPostCount += uint32(len(pk.Postings))
	}

	var inKeyPool bytes.Buffer
	inKeyOffsets := make([]uint32, len(bd.InitKeys))
	var inPostCount uint32
	for i, ik := range bd.InitKeys {
		inKeyOffsets[i] = uint32(inKeyPool.Len())
		inKeyPool.WriteString(ik.Key)
		inPostCount += uint32(len(ik.WordIDs))
	}

	vocabCount := uint32(len(bd.Vocab))
	biCount := uint32(len(bd.Bigrams))
	triCount := uint32(len(bd.Trigrams))

	// Compute section offsets (8-byte aligned)
	strPoolOff := uint64(HeaderSize)
	vocabOff := align8(strPoolOff + uint64(strPool.Len()))
	pyKeyPoolOff := align8(vocabOff + uint64(vocabCount)*vocabEntrySize)
	pyKeyTableOff := align8(pyKeyPoolOff + uint64(pyKeyPool.Len()))
	pyPostTableOff := align8(pyKeyTableOff + uint64(len(bd.PinyinKeys))*keyEntrySize)
	inKeyPoolOff := align8(pyPostTableOff + uint64(pyPostCount)*pinyinPostSize)
	inKeyTableOff := align8(inKeyPoolOff + uint64(inKeyPool.Len()))
	inPostTableOff := align8(inKeyTableOff + uint64(len(bd.InitKeys))*keyEntrySize)
	biIdxOff := align8(inPostTableOff + uint64(inPostCount)*initPostSize)
	biTableOff := align8(biIdxOff + uint64(vocabCount+1)*4)
	triIdxOff := align8(biTableOff + uint64(biCount)*bigramEntrySize)
	triTableOff := align8(triIdxOff + uint64(vocabCount+1)*4)
	metaOff := align8(triTableOff + uint64(triCount)*trigramEntrySize)
	metaBytes, _ := json.Marshal(bd.Meta)
	totalSize := align8(metaOff + 4 + uint64(len(metaBytes)))

	buf := make([]byte, totalSize)

	// Write Header
	copy(buf[0:4], Magic)
	binary.LittleEndian.PutUint32(buf[4:8], Version)
	binary.LittleEndian.PutUint32(buf[8:12], vocabCount)
	binary.LittleEndian.PutUint32(buf[12:16], uint32(len(bd.PinyinKeys)))
	binary.LittleEndian.PutUint32(buf[16:20], pyPostCount)
	binary.LittleEndian.PutUint32(buf[20:24], uint32(len(bd.InitKeys)))
	binary.LittleEndian.PutUint32(buf[24:28], inPostCount)
	binary.LittleEndian.PutUint32(buf[28:32], biCount)
	binary.LittleEndian.PutUint32(buf[32:36], triCount)
	binary.LittleEndian.PutUint64(buf[40:48], strPoolOff)
	binary.LittleEndian.PutUint64(buf[48:56], uint64(strPool.Len()))
	binary.LittleEndian.PutUint64(buf[56:64], vocabOff)
	binary.LittleEndian.PutUint64(buf[64:72], pyKeyPoolOff)
	binary.LittleEndian.PutUint64(buf[72:80], pyKeyTableOff)
	binary.LittleEndian.PutUint64(buf[80:88], pyPostTableOff)
	binary.LittleEndian.PutUint64(buf[88:96], inKeyPoolOff)
	binary.LittleEndian.PutUint64(buf[96:104], inKeyTableOff)
	binary.LittleEndian.PutUint64(buf[104:112], inPostTableOff)
	binary.LittleEndian.PutUint64(buf[112:120], biIdxOff)
	binary.LittleEndian.PutUint64(buf[120:128], biTableOff)

	// Write StringPool & Vocab
	copy(buf[strPoolOff:], strPool.Bytes())
	for i, v := range bd.Vocab {
		p := vocabOff + uint64(i)*vocabEntrySize
		binary.LittleEndian.PutUint32(buf[p:p+4], strOffsets[i])
		buf[p+4] = uint8(len(v.Word))
		buf[p+5] = v.CharLen
		binary.LittleEndian.PutUint16(buf[p+6:p+8], uint16(Quantize(v.LogProb)))
		binary.LittleEndian.PutUint16(buf[p+8:p+10], uint16(Quantize(v.Backoff)))
		binary.LittleEndian.PutUint16(buf[p+10:p+12], uint16(Quantize(v.LexiconLogProb)))
	}

	// Write Pinyin Keys & Postings
	copy(buf[pyKeyPoolOff:], pyKeyPool.Bytes())
	var curPyPost uint32
	for i, pk := range bd.PinyinKeys {
		p := pyKeyTableOff + uint64(i)*keyEntrySize
		binary.LittleEndian.PutUint32(buf[p:p+4], pyKeyOffsets[i])
		binary.LittleEndian.PutUint16(buf[p+4:p+6], uint16(len(pk.Key)))
		binary.LittleEndian.PutUint16(buf[p+6:p+8], uint16(len(pk.Postings)))
		binary.LittleEndian.PutUint32(buf[p+8:p+12], curPyPost)
		for _, post := range pk.Postings {
			pp := pyPostTableOff + uint64(curPyPost)*pinyinPostSize
			binary.LittleEndian.PutUint32(buf[pp:pp+4], post.WordID)
			binary.LittleEndian.PutUint16(buf[pp+4:pp+6], uint16(Quantize(post.Penalty)))
			curPyPost++
		}
	}

	// Write Initial Keys & Postings
	copy(buf[inKeyPoolOff:], inKeyPool.Bytes())
	var curInPost uint32
	for i, ik := range bd.InitKeys {
		p := inKeyTableOff + uint64(i)*keyEntrySize
		binary.LittleEndian.PutUint32(buf[p:p+4], inKeyOffsets[i])
		binary.LittleEndian.PutUint16(buf[p+4:p+6], uint16(len(ik.Key)))
		binary.LittleEndian.PutUint16(buf[p+6:p+8], uint16(len(ik.WordIDs)))
		binary.LittleEndian.PutUint32(buf[p+8:p+12], curInPost)
		for _, wid := range ik.WordIDs {
			pp := inPostTableOff + uint64(curInPost)*initPostSize
			binary.LittleEndian.PutUint32(buf[pp:pp+4], wid)
			curInPost++
		}
	}

	// Write Bigram Index & Table
	biCounts := make([]uint32, vocabCount)
	for _, b := range bd.Bigrams {
		biCounts[b.W1]++
	}
	var acc uint32
	for w := uint32(0); w < vocabCount; w++ {
		binary.LittleEndian.PutUint32(buf[biIdxOff+uint64(w)*4:biIdxOff+uint64(w)*4+4], acc)
		acc += biCounts[w]
	}
	binary.LittleEndian.PutUint32(buf[biIdxOff+uint64(vocabCount)*4:biIdxOff+uint64(vocabCount)*4+4], acc)
	for i, b := range bd.Bigrams {
		p := biTableOff + uint64(i)*bigramEntrySize
		binary.LittleEndian.PutUint32(buf[p:p+4], b.W2)
		binary.LittleEndian.PutUint16(buf[p+4:p+6], uint16(Quantize(b.LogProb)))
		binary.LittleEndian.PutUint16(buf[p+6:p+8], uint16(Quantize(b.Backoff)))
	}

	// Write Trigram Index & Table
	triCounts := make([]uint32, vocabCount)
	for _, t := range bd.Trigrams {
		triCounts[t.W1]++
	}
	acc = 0
	for w := uint32(0); w < vocabCount; w++ {
		binary.LittleEndian.PutUint32(buf[triIdxOff+uint64(w)*4:triIdxOff+uint64(w)*4+4], acc)
		acc += triCounts[w]
	}
	binary.LittleEndian.PutUint32(buf[triIdxOff+uint64(vocabCount)*4:triIdxOff+uint64(vocabCount)*4+4], acc)
	for i, t := range bd.Trigrams {
		p := triTableOff + uint64(i)*trigramEntrySize
		packed := (uint64(t.W2) << 18) | uint64(t.W3)
		writeUint40(buf[p:p+5], packed)
		binary.LittleEndian.PutUint16(buf[p+5:p+7], uint16(Quantize(t.LogProb)))
	}

	// Write v2 JSON metadata trailer
	binary.LittleEndian.PutUint32(buf[metaOff:metaOff+4], uint32(len(metaBytes)))
	copy(buf[metaOff+4:], metaBytes)

	return os.WriteFile(path, buf, 0o644)
}

func align8(n uint64) uint64 {
	return (n + 7) &^ 7
}

func writeUint40(b []byte, v uint64) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
	b[4] = byte(v >> 32)
}

func readUint40(b []byte) uint64 {
	return uint64(b[0]) |
		uint64(b[1])<<8 |
		uint64(b[2])<<16 |
		uint64(b[3])<<24 |
		uint64(b[4])<<32
}

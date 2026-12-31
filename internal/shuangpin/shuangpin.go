package shuangpin

import (
	"fmt"
	"strings"

	"github.com/11ximi/lite-ime/internal/pinyin"
)

// SchemeName identifies a supported Pinyin input scheme.
type SchemeName string

const (
	SchemeFull   SchemeName = "full"   // 全拼
	SchemeXiaohe SchemeName = "xiaohe" // 小鹤双拼
	SchemeZRM    SchemeName = "zrm"    // 自然码
	SchemeMS     SchemeName = "ms"     // 微软双拼
)

// Scheme defines key mappings for a Shuangpin layout.
type Scheme struct {
	Name        SchemeName
	DisplayName string
	// initialKey maps 1-byte key -> consonant initial ("zh", "ch", "sh", or single letter).
	initials map[byte]string
	// finals maps 1-byte key -> candidate Mandarin finals (e.g. 'k' -> ["ing", "uai"]).
	finals map[byte][]string
	// zeroInitial maps 2-char zero-initial sequence (e.g. "aa"->"a", "ah"->"ang", "ee"->"e") -> canonical syllable.
	zeroInitial map[string]string
	// pairCache maps 2-char code (e.g. "jt") -> valid canonical syllables (e.g. ["jin"]).
	pairCache map[string][]string
}

var registry map[SchemeName]*Scheme

func init() {
	registry = map[SchemeName]*Scheme{
		SchemeXiaohe: buildXiaohe(),
		SchemeZRM:    buildZRM(),
		SchemeMS:     buildMS(),
	}
}

// Get returns a Shuangpin scheme by name (nil if SchemeFull or unknown).
func Get(name SchemeName) (*Scheme, error) {
	if name == "" || name == SchemeFull {
		return nil, nil
	}
	s, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("unknown shuangpin scheme %q (valid: full, xiaohe, zrm, ms)", name)
	}
	return s, nil
}

// DecodePair converts a 2-key Shuangpin code (e.g. "jt" in Xiaohe) to all valid canonical Mandarin syllables.
func (s *Scheme) DecodePair(pair string) []string {
	if s == nil || len(pair) != 2 {
		return nil
	}
	return s.pairCache[pair]
}

// InitialForKey returns the Mandarin initial string mapped to a key (e.g. 'v'->"zh" in Xiaohe).
func (s *Scheme) InitialForKey(k byte) string {
	if s == nil {
		return ""
	}
	return s.initials[k]
}

// BuildLattice converts a cleaned Shuangpin input string into a pinyin.Edge lattice
// directly consumable by engine.Engine!
func (s *Scheme) BuildLattice(clean string) [][]pinyin.Edge {
	n := len(clean)
	edges := make([][]pinyin.Edge, n)
	if s == nil {
		return pinyin.BuildSyllableLattice(clean)
	}
	for i := 0; i < n; i++ {
		if clean[i] == '\'' {
			continue
		}
		// Try 2-char Shuangpin code [i, i+2)
		if i+2 <= n && clean[i+1] != '\'' {
			pair := clean[i : i+2]
			if syls := s.pairCache[pair]; len(syls) > 0 {
				nextPos := i + 2
				if nextPos < n && clean[nextPos] == '\'' {
					nextPos++
				}
				for _, syl := range syls {
					edges[i] = append(edges[i], pinyin.Edge{
						Start:    i,
						End:      nextPos,
						Syllable: syl,
					})
				}
			}
		}
		// If at trailing single key (odd length mid-typing, e.g. user typed "jti" where "i" is initial "ch")
		if i == n-1 || (i+1 < n && clean[i+1] == '\'') {
			if initStr, ok := s.initials[clean[i]]; ok && initStr != "" {
				nextPos := i + 1
				if nextPos < n && clean[nextPos] == '\'' {
					nextPos++
				}
				edges[i] = append(edges[i], pinyin.Edge{
					Start:    i,
					End:      nextPos,
					Syllable: initStr,
					IsPrefix: true,
					Penalty:  -0.3,
				})
			}
		}
	}
	return edges
}

// SplitDisplay formats Shuangpin input into readable 2-char syllable groups for UI display.
func (s *Scheme) SplitDisplay(clean string) []string {
	if s == nil {
		return pinyin.BestSyllableSplit(clean)
	}
	var out []string
	i := 0
	for i < len(clean) {
		if clean[i] == '\'' {
			i++
			continue
		}
		if i+2 <= len(clean) && clean[i+1] != '\'' {
			pair := clean[i : i+2]
			if syls := s.pairCache[pair]; len(syls) > 0 {
				out = append(out, syls[0])
			} else {
				out = append(out, pair)
			}
			i += 2
		} else {
			ch := clean[i]
			if initStr, ok := s.initials[ch]; ok {
				out = append(out, initStr)
			} else {
				out = append(out, string(ch))
			}
			i++
		}
	}
	return out
}

func standardInitials(zhKey, chKey, shKey byte) map[byte]string {
	m := map[byte]string{
		'b': "b", 'p': "p", 'm': "m", 'f': "f",
		'd': "d", 't': "t", 'n': "n", 'l': "l",
		'g': "g", 'k': "k", 'h': "h",
		'j': "j", 'q': "q", 'x': "x",
		'r': "r", 'z': "z", 'c': "c", 's': "s",
		'y': "y", 'w': "w",
	}
	m[zhKey] = "zh"
	m[chKey] = "ch"
	m[shKey] = "sh"
	return m
}

func compilePairCache(s *Scheme) {
	s.pairCache = make(map[string][]string, 700)
	add := func(pair, syl string) {
		if !pinyin.IsValidSyllable(syl) {
			return
		}
		for _, ex := range s.pairCache[pair] {
			if ex == syl {
				return
			}
		}
		s.pairCache[pair] = append(s.pairCache[pair], syl)
	}
	// 1. Zero-initial syllables
	for pair, syl := range s.zeroInitial {
		add(pair, syl)
	}
	// 2. Initial + Final combinations
	for ik, initStr := range s.initials {
		for fk, finList := range s.finals {
			pair := string([]byte{ik, fk})
			for _, fin := range finList {
				cand := initStr + fin
				// Normalize j/q/x/y + v -> u
				if (initStr == "j" || initStr == "q" || initStr == "x" || initStr == "y") && strings.ContainsRune(fin, 'v') {
					cand = initStr + strings.ReplaceAll(fin, "v", "u")
				}
				if pinyin.IsValidSyllable(cand) {
					add(pair, cand)
				}
			}
		}
	}
}

// buildXiaohe builds 小鹤双拼 (Xiaohe Shuangpin).
func buildXiaohe() *Scheme {
	s := &Scheme{
		Name:        SchemeXiaohe,
		DisplayName: "小鹤双拼",
		initials:    standardInitials('v', 'i', 'u'),
		finals: map[byte][]string{
			'q': {"iu"},
			'w': {"ei"},
			'e': {"e"},
			'r': {"uan", "er"},
			't': {"ue", "ve"},
			'y': {"un"},
			'u': {"u"},
			'i': {"i"},
			'o': {"o", "uo"},
			'p': {"ie"},
			'a': {"a"},
			's': {"ong", "iong"},
			'd': {"ai"},
			'f': {"en"},
			'g': {"eng"},
			'h': {"ang"},
			'j': {"an"},
			'k': {"ing", "uai"},
			'l': {"iang", "uang"},
			'z': {"ou"},
			'x': {"ia", "ua"},
			'c': {"ao"},
			'v': {"ui", "v"},
			'b': {"in"},
			'n': {"iao"},
			'm': {"ian"},
		},
		zeroInitial: map[string]string{
			"aa": "a", "ai": "ai", "an": "an", "ah": "ang", "ao": "ao",
			"ee": "e", "ei": "ei", "en": "en", "eg": "eng", "er": "er",
			"oo": "o", "ou": "ou",
		},
	}
	compilePairCache(s)
	return s
}

// buildZRM builds 自然码双拼 (Ziranma Shuangpin).
func buildZRM() *Scheme {
	s := &Scheme{
		Name:        SchemeZRM,
		DisplayName: "自然码双拼",
		initials:    standardInitials('v', 'i', 'u'),
		finals: map[byte][]string{
			'q': {"iu"},
			'w': {"ia", "ua"},
			'e': {"e"},
			'r': {"uan", "er"},
			't': {"ue", "ve"},
			'y': {"uai", "ing"},
			'u': {"u"},
			'i': {"i"},
			'o': {"o", "uo"},
			'p': {"un"},
			'a': {"a"},
			's': {"ong", "iong"},
			'd': {"iang", "uang"},
			'f': {"en"},
			'g': {"eng"},
			'h': {"ang"},
			'j': {"an"},
			'k': {"ao"},
			'l': {"ai"},
			'z': {"ei"},
			'x': {"ie"},
			'c': {"iao"},
			'v': {"ui", "v"},
			'b': {"ou"},
			'n': {"in"},
			'm': {"ian"},
		},
		zeroInitial: map[string]string{
			"aa": "a", "ai": "ai", "an": "an", "ah": "ang", "ao": "ao",
			"ee": "e", "ei": "ei", "en": "en", "eg": "eng", "er": "er",
			"oo": "o", "ou": "ou",
		},
	}
	compilePairCache(s)
	return s
}

// buildMS builds 微软双拼 (Microsoft Shuangpin).
func buildMS() *Scheme {
	s := &Scheme{
		Name:        SchemeMS,
		DisplayName: "微软双拼",
		initials:    standardInitials('v', 'i', 'u'),
		finals: map[byte][]string{
			'q': {"iu"},
			'w': {"ia", "ua"},
			'e': {"e"},
			'r': {"uan", "er"},
			't': {"ue", "ve"},
			'y': {"uai", "v"},
			'u': {"u"},
			'i': {"i"},
			'o': {"o", "uo"},
			'p': {"un"},
			'a': {"a"},
			's': {"ong", "iong"},
			'd': {"iang", "uang"},
			'f': {"en"},
			'g': {"eng"},
			'h': {"ang"},
			'j': {"an"},
			'k': {"ao"},
			'l': {"ai"},
			'z': {"ei"},
			'x': {"ie"},
			'c': {"iao"},
			'v': {"ui", "ue", "ve"},
			'b': {"ou"},
			'n': {"in"},
			'm': {"ian"},
			';': {"ing"},
		},
		zeroInitial: map[string]string{
			"oa": "a", "ol": "ai", "oj": "an", "oh": "ang", "ok": "ao",
			"oe": "e", "oz": "ei", "of": "en", "og": "eng", "or": "er",
			"oo": "o", "ob": "ou",
		},
	}
	// Note: Microsoft Shuangpin uses ';' for "ing", which we also allow in zeroInitial/CleanInput when MS scheme is used
	// Also map 'y' -> "ing" fallback? No, keep ';' canonical and allow 'o'+final zero-initial!
	compilePairCache(s)
	return s
}

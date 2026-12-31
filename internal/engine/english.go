package engine

import (
	"strings"

	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
)

// Common short English function words that collide with core Mandarin syllables.
// When typed in Chinese mode, these should NOT displace Chinese candidates at #1 or #2.
var englishPinyinStopwords = map[string]bool{
	"a": true, "an": true, "am": true, "as": true, "at": true,
	"be": true, "by": true, "de": true, "do": true, "en": true,
	"er": true, "ha": true, "he": true, "hi": true, "in": true,
	"is": true, "it": true, "la": true, "le": true, "lo": true,
	"ma": true, "me": true, "mi": true, "mo": true, "mu": true,
	"na": true, "ne": true, "ni": true, "no": true, "nu": true,
	"of": true, "oh": true, "on": true, "or": true, "pa": true,
	"pi": true, "po": true, "re": true, "sa": true, "se": true,
	"si": true, "so": true, "ta": true, "te": true, "ti": true,
	"to": true, "tu": true, "un": true, "up": true, "us": true,
	"wa": true, "we": true, "wo": true, "ya": true, "ye": true,
	"yi": true, "yo": true, "yu": true,
}

func lookupEnglish(m *model.Model, clean string) Candidate {
	n := len(clean)
	var enMatch string
	var enScore float64
	if !strings.ContainsRune(clean, '\'') && !strings.ContainsRune(clean, ';') && n >= 2 && n <= 24 {
		enPosts := m.LookupPinyin("$"+clean, 1, nil)
		if len(enPosts) > 0 {
			enMatch = m.Word(enPosts[0].WordID)
			enScore, _ = m.Unigram(enPosts[0].WordID)
		}
	}
	return Candidate{Text: enMatch, Score: enScore, ConsumedLen: n, IsFull: true}
}

func englishFirst(clean, enMatch string, canFullZh bool, fullList []Candidate) bool {
	// Explicitly selected Chinese words must be able to beat an English
	// fallback even when the keystrokes have no full syllable parse.
	if len(fullList) > 0 && fullList[0].FromUser {
		return false
	}
	isProperEnOverStitchedZh := enMatch != "" && canFullZh && !pinyin.IsFullSyllable(clean) &&
		!englishPinyinStopwords[clean] && hasUppercase(enMatch) &&
		(len(fullList) == 0 || len(fullList[0].Words) >= 2)
	return enMatch != "" && (!canFullZh || isProperEnOverStitchedZh)
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func hasUppercase(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

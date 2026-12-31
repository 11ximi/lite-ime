package userdict

import (
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/11ximi/lite-ime/internal/pinyin"
)

const (
	maxUserEntries   = 10000
	maxUserBigrams   = 20000
	maxUserDictBytes = 64 << 20
)

// Entry represents a learned user phrase or custom phrase.
type Entry struct {
	PinyinKey string `json:"py"`                 // canonical syllables e.g. "xi'tong'shu'ru'fa", or initials when unknown
	InitKey   string `json:"init"`               // e.g. "x't's'r'f"
	Text      string `json:"text"`               // e.g. "系统输入法"
	Count     int    `json:"count"`              // explicit choices (includes legacy counts)
	Accepted  int    `json:"accepted,omitempty"` // passive use never feeds back into preference
	LastUsed  int64  `json:"last"`               // unix timestamp
	Pinned    bool   `json:"pinned,omitempty"`
}

// BigramEntry tracks user-committed adjacent word transitions (e.g. "系统" -> "输入法").
type BigramEntry struct {
	Count    int   `json:"count"`
	LastUsed int64 `json:"last"`
}

// Store is a thread-safe, zero-cgo local user dictionary with time-decayed learning,
// binary-searched prefix lookup, lock-free decode snapshots, and demotion.
type Store struct {
	saveMu      sync.Mutex // serialize snapshots and atomic renames, including exit Flush
	mu          sync.RWMutex
	path        string
	byPy        map[string][]*Entry // canonical full-pinyin key -> entries
	byInit      map[string][]*Entry // initials key -> entries
	byPair      map[string]*Entry   // py+"\t"+text -> entry
	pyKeys      []string            // sorted keys of byPy for O(log N) prefix lookup
	pyKeysDirty bool
	bigrams     map[string]BigramEntry
	demoted     map[string]int64
	dirty       bool
	version     atomic.Uint64
	snap        atomic.Pointer[DecodeSnapshot]
}

func isCanonicalPinyinKey(py string) bool {
	if py == "" {
		return false
	}
	start := 0
	for i := 0; i <= len(py); i++ {
		if i == len(py) || py[i] == '\'' {
			seg := py[start:i]
			if !pinyin.IsFullSyllable(seg) {
				return false
			}
			start = i + 1
		}
	}
	return true
}

func (s *Store) indexEntryLocked(e *Entry) {
	if e.InitKey == "" && e.PinyinKey != "" {
		e.InitKey = pinyin.InitialKey(strings.Split(e.PinyinKey, "'"))
	}
	pk := e.PinyinKey + "\t" + e.Text
	s.byPair[pk] = e
	// Only index canonical full-syllable keys in byPy (never pollute byPy with partial/abbrev keys like "w'ji'de")
	if isCanonicalPinyinKey(e.PinyinKey) {
		if _, exists := s.byPy[e.PinyinKey]; !exists {
			s.pyKeysDirty = true
		}
		s.byPy[e.PinyinKey] = append(s.byPy[e.PinyinKey], e)
	}
	if e.InitKey != "" {
		s.byInit[e.InitKey] = append(s.byInit[e.InitKey], e)
	}
}

func (s *Store) ensureSortedPyKeysLocked() {
	if !s.pyKeysDirty {
		return
	}
	keys := make([]string, 0, len(s.byPy))
	for k, list := range s.byPy {
		if len(list) > 0 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	s.pyKeys = keys
	s.pyKeysDirty = false
}

func removeEntry(list []*Entry, target *Entry) []*Entry {
	out := list[:0]
	for _, e := range list {
		if e != target {
			out = append(out, e)
		}
	}
	return out
}

// Match is a user-dictionary candidate with its computed time-decayed boost (in log10 units).
type Match struct {
	Text       string
	PinyinKey  string
	Boost      float64
	Confidence float64
	Count      int
	Pinned     bool
}

// LookupByPinyin returns learned user phrases matching an exact canonical pinyin key.
func (s *Store) LookupByPinyin(pyKey string) []Match {
	if s == nil || pyKey == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.scoreEntriesLocked(s.byPy[pyKey])
}

// LookupByInitials returns learned user phrases matching an initials key (e.g. "x't's'r'f").
func (s *Store) LookupByInitials(initKey string) []Match {
	if s == nil || initKey == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.scoreEntriesLocked(s.byInit[initKey])
}

// LookupByPrefix returns learned user phrases whose canonical pinyin key starts with prefix
// (matching the last syllable as a prefix, e.g. "ce's" -> "ce'shi") in O(log N + K) time.
func (s *Store) LookupByPrefix(pyPrefix string) []Match {
	if s == nil || pyPrefix == "" {
		return nil
	}
	s.mu.RLock()
	if s.pyKeysDirty {
		s.mu.RUnlock()
		s.mu.Lock()
		s.ensureSortedPyKeysLocked()
		s.mu.Unlock()
		s.mu.RLock()
	}
	keys := s.pyKeys
	idx := sort.SearchStrings(keys, pyPrefix)
	var matched []*Entry
	for i := idx; i < len(keys); i++ {
		k := keys[i]
		if !strings.HasPrefix(k, pyPrefix) {
			break
		}
		if len(k) == len(pyPrefix) {
			continue // exact match handled by LookupByPinyin
		}
		if strings.ContainsRune(k[len(pyPrefix):], '\'') {
			continue
		}
		matched = append(matched, s.byPy[k]...)
		if len(matched) >= 24 {
			break
		}
	}
	out := s.scoreEntriesLocked(matched)
	s.mu.RUnlock()
	return out
}

// Size returns the number of learned user entries.
func (s *Store) Size() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.byPair)
}

// Clear removes all learned user entries, bigrams, and demotions, and marks the store dirty.
func (s *Store) Clear() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	clear(s.byPy)
	clear(s.byInit)
	clear(s.byPair)
	s.pyKeys = nil
	s.pyKeysDirty = false
	clear(s.bigrams)
	clear(s.demoted)
	s.dirty = true
	s.rebuildSnapshotLocked()
	s.mu.Unlock()
	return s.Save()
}

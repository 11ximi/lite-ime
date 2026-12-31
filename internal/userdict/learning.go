package userdict

import (
	"sort"
	"strings"
	"time"

	"github.com/11ximi/lite-ime/internal/pinyin"
)

func (s *Store) evictIfNeededLocked(now int64) {
	if len(s.byPair) > maxUserEntries {
		type cand struct {
			pk    string
			e     *Entry
			score float64
		}
		cands := make([]cand, 0, len(s.byPair))
		for pk, e := range s.byPair {
			if e.Pinned {
				continue
			}
			cands = append(cands, cand{pk: pk, e: e, score: entryBoost(e, now)})
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].score != cands[j].score {
				return cands[i].score < cands[j].score
			}
			return cands[i].e.LastUsed < cands[j].e.LastUsed
		})
		toDrop := len(s.byPair) - (maxUserEntries * 9 / 10)
		if toDrop > len(cands) {
			toDrop = len(cands)
		}
		for i := 0; i < toDrop; i++ {
			e := cands[i].e
			delete(s.byPair, cands[i].pk)
			if list, ok := s.byPy[e.PinyinKey]; ok {
				nl := removeEntry(list, e)
				if len(nl) == 0 {
					delete(s.byPy, e.PinyinKey)
					s.pyKeysDirty = true
				} else {
					s.byPy[e.PinyinKey] = nl
				}
			}
			if e.InitKey != "" {
				if list, ok := s.byInit[e.InitKey]; ok {
					nl := removeEntry(list, e)
					if len(nl) == 0 {
						delete(s.byInit, e.InitKey)
					} else {
						s.byInit[e.InitKey] = nl
					}
				}
			}
		}
	}

	if len(s.bigrams) > maxUserBigrams {
		type biItem struct {
			k     string
			score float64
			last  int64
		}
		items := make([]biItem, 0, len(s.bigrams))
		for k, be := range s.bigrams {
			items = append(items, biItem{k: k, score: bigramBoostValue(be, now), last: be.LastUsed})
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].score != items[j].score {
				return items[i].score < items[j].score
			}
			return items[i].last < items[j].last
		})
		toDrop := len(s.bigrams) - (maxUserBigrams * 9 / 10)
		for i := 0; i < toDrop && i < len(items); i++ {
			delete(s.bigrams, items[i].k)
		}
	}
}

// Accept records reuse of a learned phrase, without inventing an explicit
// preference, refreshing the preference clock or adding adjacent-word evidence.
func (s *Store) Accept(key, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.byPair[key+"\t"+text]; e != nil {
		e.Accepted++
		s.dirty = true
	}
}

// RecordCommit learns an explicit phrase selection and its internal word pairs.
// Single-character commits un-demote the character and record contextual bigrams if provided,
// but NEVER insert into byPy/byInit so a single homophone pick cannot hijack #1 globally.
func (s *Store) RecordCommit(pinyinKey, text string, words []string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	now := time.Now().Unix()

	s.mu.Lock()
	defer s.mu.Unlock()

	changed, snapshotChanged := false, false
	// Un-demote if the user intentionally picked this text again
	if _, wasDemoted := s.demoted[text]; wasDemoted {
		delete(s.demoted, text)
		changed, snapshotChanged = true, true
	}

	runes := []rune(text)
	// Store phrase entry ONLY for multi-char phrases (2..10 chars)
	if pinyinKey != "" && len(runes) >= 2 && len(runes) <= 10 {
		syls := strings.Split(pinyinKey, "'")
		initKey := pinyin.InitialKey(syls)
		storeKey := pinyinKey
		if !isCanonicalPinyinKey(storeKey) {
			// Normalize abbreviated keys cleanly to their InitialKey so byPair stays deduplicated
			storeKey = initKey
		}
		if storeKey != "" {
			pk := storeKey + "\t" + text
			if e, ok := s.byPair[pk]; ok {
				e.Count++
				e.LastUsed = now
			} else {
				e := &Entry{
					PinyinKey: storeKey,
					InitKey:   initKey,
					Text:      text,
					Count:     1,
					LastUsed:  now,
				}
				s.indexEntryLocked(e)
			}
			changed = true
		}
	}

	// Internal word pairs are one update to the immutable model snapshot.
	var pairs []string
	for i := 0; i+1 < len(words); i++ {
		if words[i] == "" || words[i+1] == "" {
			continue
		}
		bk := words[i] + "\t" + words[i+1]
		be := s.bigrams[bk]
		be.Count++
		be.LastUsed = now
		s.bigrams[bk] = be
		pairs = append(pairs, bk)
		changed = true
	}

	if changed {
		evicted := len(s.bigrams) > maxUserBigrams
		s.evictIfNeededLocked(now)
		s.dirty = true
		if snapshotChanged || evicted {
			s.rebuildSnapshotLocked()
		} else if len(pairs) > 0 {
			s.updatePairsLocked(pairs, now)
		} else {
			// The phrase indexes are queried directly. Keep the immutable LM snapshot.
			s.version.Add(1)
		}
	}
}

// AddCustomPhrase pins a user-defined phrase so it always surfaces strongly.
func (s *Store) AddCustomPhrase(pinyinKey, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	pk := pinyinKey + "\t" + text
	if e, ok := s.byPair[pk]; ok {
		e.Pinned = true
		e.LastUsed = now
		if e.Count < 5 {
			e.Count = 5
		}
	} else {
		e := &Entry{
			PinyinKey: pinyinKey,
			InitKey:   pinyin.InitialKey(strings.Split(pinyinKey, "'")),
			Text:      text,
			Count:     5,
			LastUsed:  now,
			Pinned:    true,
		}
		s.indexEntryLocked(e)
	}
	delete(s.demoted, text)
	s.dirty = true
	s.rebuildSnapshotLocked()
}

// DeleteOrDemote forgets any learned entries matching text AND records a demotion penalty
// so static model mistakes can be permanently pushed down (like Ctrl+Delete in WeChat/Sogou).
func (s *Store) DeleteOrDemote(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	for pk, e := range s.byPair {
		if e.Text == text {
			delete(s.byPair, pk)
			if list, ok := s.byPy[e.PinyinKey]; ok {
				nl := removeEntry(list, e)
				if len(nl) == 0 {
					delete(s.byPy, e.PinyinKey)
					s.pyKeysDirty = true
				} else {
					s.byPy[e.PinyinKey] = nl
				}
			}
			if e.InitKey != "" {
				if list, ok := s.byInit[e.InitKey]; ok {
					nl := removeEntry(list, e)
					if len(nl) == 0 {
						delete(s.byInit, e.InitKey)
					} else {
						s.byInit[e.InitKey] = nl
					}
				}
			}
		}
	}
	s.demoted[text] = time.Now().Unix()
	s.dirty = true
	s.rebuildSnapshotLocked()
}

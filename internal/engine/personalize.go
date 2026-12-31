package engine

import (
	"maps"
	"sort"
	"strings"

	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/userdict"
)

type compiledUD struct {
	owner      *userdict.Store
	snapshot   *userdict.DecodeSnapshot
	biByID     map[uint64]float64 // (prev1<<32)|wordID -> positive boost
	demoteByID map[uint32]float64 // single-word vocab ID -> negative penalty
	demoteText map[string]float64 // surface text -> negative penalty (for multi-word phrases)
}

// SetUserDict attaches a local user learning dictionary to the engine.
func (e *Engine) SetUserDict(ud *userdict.Store) {
	e.udMu.Lock()
	e.ud = ud
	e.udCompiled = nil
	e.udMu.Unlock()
}

func (e *Engine) userDict() *userdict.Store {
	e.udMu.RLock()
	defer e.udMu.RUnlock()
	return e.ud
}

// Weight of learned adjacent words within the current composition.
const userBigramWeight = 0.50

// Commit records a user-selected candidate into the attached user dictionary (phrase + internal bigrams).
func (e *Engine) Commit(c Candidate) {
	ud := e.userDict()
	if ud == nil || c.Text == "" {
		return
	}
	if isPureASCII(c.Text) {
		return
	}
	if len(c.Words) > 0 && len(c.Words) == len(c.WordIDs) {
		e.udMu.Lock()
		for i, w := range c.Words {
			if c.WordIDs[i] >= 2 && w != "" {
				e.wordIDCache[w] = c.WordIDs[i]
			}
		}
		e.udMu.Unlock()
	}
	ud.RecordCommit(c.PinyinKey, c.Text, c.Words)
}

// DeleteCandidate forgets a learned candidate and demotes it so it won't hijack #1 again (Ctrl+Del).
func (e *Engine) DeleteCandidate(c Candidate) {
	ud := e.userDict()
	if ud == nil || c.Text == "" {
		return
	}
	if len(c.Words) == 1 && len(c.WordIDs) == 1 && c.WordIDs[0] >= 2 {
		e.udMu.Lock()
		e.wordIDCache[c.Text] = c.WordIDs[0]
		e.udMu.Unlock()
	}
	ud.DeleteOrDemote(c.Text)
}

// getCompiledUD compiles the latest immutable userdict snapshot into integer wordID tables
// so the inner beam loop does zero string allocations and takes zero locks.
func (e *Engine) getCompiledUD(ud *userdict.Store) *compiledUD {
	if ud == nil {
		return nil
	}
	snap := ud.Snapshot()
	if snap == nil || (len(snap.Bigrams) == 0 && len(snap.Demoted) == 0) {
		return nil
	}

	e.udMu.RLock()
	if e.udCompiled != nil && e.udCompiled.snapshot == snap {
		c := e.udCompiled
		e.udMu.RUnlock()
		return c
	}
	e.udMu.RUnlock()

	e.udMu.Lock()
	defer e.udMu.Unlock()
	if e.udCompiled != nil && e.udCompiled.snapshot == snap {
		return e.udCompiled
	}

	pairs := snap.Bigrams
	var previous *compiledUD
	if c := e.udCompiled; c != nil && c.owner == ud && c.snapshot.Version == snap.ParentVersion && len(snap.ChangedPairs) > 0 {
		previous = c
		pairs = make(map[string]float64, len(snap.ChangedPairs))
		for _, k := range snap.ChangedPairs {
			pairs[k] = snap.Bigrams[k]
		}
	}
	missing := make(map[string]struct{})
	for bk := range pairs {
		if w1, w2, ok := strings.Cut(bk, "\t"); ok {
			if _, exists := e.wordIDCache[w1]; !exists {
				missing[w1] = struct{}{}
			}
			if _, exists := e.wordIDCache[w2]; !exists {
				missing[w2] = struct{}{}
			}
		}
	}
	for dt := range snap.Demoted {
		if _, exists := e.wordIDCache[dt]; !exists {
			missing[dt] = struct{}{}
		}
	}

	if len(missing) > 0 {
		m := e.m
		for id := uint32(2); id < m.VocabCount && len(missing) > 0; id++ {
			wb := m.WordBytes(id)
			if len(wb) == 0 {
				continue
			}
			if _, want := missing[string(wb)]; want {
				s := string(wb)
				e.wordIDCache[s] = id
				delete(missing, s)
			}
		}
		for s := range missing {
			e.wordIDCache[s] = ^uint32(0)
		}
	}

	compiled := &compiledUD{
		snapshot: snap,
		owner:    ud,
	}
	if len(snap.Bigrams) > 0 {
		if previous != nil {
			compiled.biByID = maps.Clone(previous.biByID)
		} else {
			compiled.biByID = make(map[uint64]float64, len(snap.Bigrams))
		}
		for bk, boost := range pairs {
			w1, w2, ok := strings.Cut(bk, "\t")
			if !ok {
				continue
			}
			id1 := e.wordIDCache[w1]
			id2 := e.wordIDCache[w2]
			if id1 >= 2 && id1 != ^uint32(0) && id2 >= 2 && id2 != ^uint32(0) {
				compiled.biByID[(uint64(id1)<<32)|uint64(id2)] = boost
			}
		}
	}
	if len(snap.Demoted) > 0 {
		compiled.demoteByID = make(map[uint32]float64, len(snap.Demoted))
		compiled.demoteText = snap.Demoted
		for dt, pen := range snap.Demoted {
			id := e.wordIDCache[dt]
			if id >= 2 && id != ^uint32(0) {
				compiled.demoteByID[id] = pen
			}
		}
	}

	e.udCompiled = compiled
	return compiled
}

func (e *Engine) personalize(set *candidateSet, ud *userdict.Store, clean string, splitSyls []string, cfg *engineConfig) []userdict.Match {
	n, sp, m, trie := len(clean), cfg.sp, e.m, e.getTrie()
	baseTopScore := -5.0
	if len(set.list) > 0 {
		baseTopScore = set.list[0].Score
	}

	// 4b. Apply user dictionary exact pinyin & initials boosts (NEVER inject LookupByPrefix as IsFull hijack!)
	var userPrefixMatches []userdict.Match
	if ud != nil {
		displayKey := strings.Join(splitSyls, "'")
		initKey := pinyin.InitialKey(splitSyls)

		var uMatches []userdict.Match
		if displayKey != "" {
			uMatches = append(uMatches, ud.LookupByPinyin(displayKey)...)
			userPrefixMatches = ud.LookupByPrefix(displayKey)
		}
		// With fuzzy pinyin enabled, an entry learned under its canonical reading
		// (e.g. da'zi -> 打字) must still apply when the user types a fuzzy spelling
		// (e.g. dazhi). Look up all bounded fuzzy rewrites of the typed syllables,
		// keeping exact matches first for tie-breaking.
		if sp == nil && cfg.opts.Fuzzy.Enabled() && len(splitSyls) > 0 {
			for _, pyKey := range fuzzyUserPinyinKeys(splitSyls, cfg.opts.Fuzzy, 32) {
				if pyKey == displayKey {
					continue
				}
				uMatches = append(uMatches, ud.LookupByPinyin(pyKey)...)
			}
		}
		if initKey != "" {
			for _, um := range ud.LookupByInitials(initKey) {
				if sp == nil && len(splitSyls) > 0 && !trie.wordMatchesSegments(m, um.Text, splitSyls) {
					continue
				}
				uMatches = append(uMatches, um)
			}
		}
		if sp == nil && !strings.ContainsRune(clean, '\'') && n >= 2 && n <= 8 {
			rawInit := formatInitialKey([]byte(clean))
			if rawInit != initKey {
				uMatches = append(uMatches, ud.LookupByInitials(rawInit)...)
			}
		}
		// Indexes provide alternative routes to the same surface form. Keep the
		// strongest matching record once, preserving lookup order for ties.
		best := make(map[string]int, len(uMatches))
		unique := uMatches[:0]
		for _, um := range uMatches {
			if idx, found := best[um.Text]; found {
				if um.Boost > unique[idx].Boost {
					unique[idx] = um
				}
				continue
			}
			best[um.Text] = len(unique)
			unique = append(unique, um)
		}
		for _, um := range unique {
			if idx, exists := set.index[um.Text]; exists {
				c := &set.list[idx]
				c.UserDelta = um.Confidence*(baseTopScore-c.Score) + um.Boost
				c.Score += c.UserDelta
				c.FromUser = true
			} else {
				// Preserve the user-only prior for a previously unseen phrase.
				sc := baseTopScore - 0.50*(1-um.Confidence) + um.Boost
				set.add(Candidate{Text: um.Text, Score: sc, UserDelta: um.Boost, ConsumedLen: n, IsFull: true, FromUser: true, PinyinKey: um.PinyinKey, Words: []string{um.Text}}, true)
			}
		}
	}
	return userPrefixMatches
}

type fuzzyUserKey struct {
	key     string
	penalty float64
}

// fuzzyUserPinyinKeys returns bounded canonical pinyin keys reachable from the
// typed syllables via fuzzy rewrites, ordered by rewrite penalty then key.
func fuzzyUserPinyinKeys(syls []string, cfg pinyin.FuzzyConfig, limit int) []string {
	keys := []fuzzyUserKey{{}}
	for _, syl := range syls {
		vars := pinyin.ExpandFuzzy(syl, cfg)
		next := make([]fuzzyUserKey, 0, len(keys)*len(vars))
		for _, base := range keys {
			for _, v := range vars {
				key := v.Syllable
				if base.key != "" {
					key = base.key + "'" + key
				}
				next = append(next, fuzzyUserKey{key: key, penalty: base.penalty + v.Penalty})
			}
		}
		sort.SliceStable(next, func(i, j int) bool {
			if next[i].penalty != next[j].penalty {
				return next[i].penalty > next[j].penalty
			}
			return next[i].key < next[j].key
		})
		if limit > 0 && len(next) > limit {
			next = next[:limit]
		}
		keys = next
	}
	out := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if k.key == "" {
			continue
		}
		if _, ok := seen[k.key]; ok {
			continue
		}
		seen[k.key] = struct{}{}
		out = append(out, k.key)
	}
	return out
}

func formatInitialKey(b []byte) string {
	buf := make([]byte, len(b)*2-1)
	for i, c := range b {
		if i > 0 {
			buf[i*2-1] = '\''
		}
		buf[i*2] = c
	}
	return string(buf)
}

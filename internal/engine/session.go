package engine

import (
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/shuangpin"
	"github.com/11ximi/lite-ime/internal/userdict"
)

type ctxCacheKey struct {
	prev2  uint32
	prev1  uint32
	cprev2 uint32
	cprev1 uint32
	clean  string
}

// Session caches incremental decoding results across consecutive keystrokes.
type Session struct {
	eng     *Engine
	cache   map[ctxCacheKey][]Candidate
	scheme  shuangpin.SchemeName
	fuzzy   pinyin.FuzzyConfig
	ud      *userdict.Store
	version uint64
}

// NewSession creates a stateful incremental typing session backed by Engine.
func (e *Engine) NewSession() *Session {
	return &Session{
		eng:    e,
		cache:  make(map[ctxCacheKey][]Candidate, 32),
		scheme: e.Options().Scheme,
		fuzzy:  e.Options().Fuzzy,
	}
}

// Reset clears the composition cache (call on Esc, commit, scheme/fuzzy change, or userdict update).
func (s *Session) Reset() {
	clear(s.cache)
	opts := s.eng.Options()
	s.scheme = opts.Scheme
	s.fuzzy = opts.Fuzzy
}

// Update decodes raw input with no selected prefix.
func (s *Session) Update(raw string) []Candidate {
	return s.UpdateWithPrefix(raw, nil)
}

// UpdateWithPrefix uses only the partial selections still in the current preedit.
func (s *Session) UpdateWithPrefix(raw string, prefix [][]uint32) []Candidate {
	return s.UpdateWithContext(raw, prefix, nil)
}

// UpdateWithContext additionally accepts the last committed word IDs from the
// current typing stream. Context is applied only as a bounded residual rerank
// when there is no in-composition partial prefix; explicit user preferences are
// never demoted by it.
func (s *Session) UpdateWithContext(raw string, prefix [][]uint32, context []uint32) []Candidate {
	cfg := s.eng.config()
	ud := s.eng.userDict()
	version := ud.Version()
	if s.scheme != cfg.opts.Scheme || s.fuzzy != cfg.opts.Fuzzy || s.ud != ud || s.version != version {
		s.ud, s.version = ud, version
		clear(s.cache)
		s.scheme, s.fuzzy = cfg.opts.Scheme, cfg.opts.Fuzzy
	}
	clean := cleanInput(cfg.sp, raw)
	if clean == "" {
		return nil
	}
	key := ctxCacheKey{prev2: ^uint32(0), prev1: model.BOSWordID, clean: clean}
	var ctx2, ctx1 uint32
	for _, id := range context {
		if id >= 2 {
			if ctx1 >= 2 {
				ctx2 = ctx1
			}
			ctx1 = id
		}
	}
	hasPrefix := false
	for _, ids := range prefix {
		for _, id := range ids {
			if id >= 2 {
				if !hasPrefix && ctx1 >= 2 {
					// Chain committed context before in-composition partial
					// selections so trigram scoring can see the previous word.
					if ctx2 >= 2 {
						key.prev2 = ctx2
					}
					key.prev1 = ctx1
				}
				key.prev2, key.prev1 = key.prev1, id
				hasPrefix = true
			}
		}
	}
	if !hasPrefix && ctx1 >= 2 {
		key.cprev2, key.cprev1 = ctx2, ctx1
	}
	if cached, ok := s.cache[key]; ok {
		return cached
	}
	cands := s.eng.decodeCore(clean, cfg, key.prev2, key.prev1, key.cprev2, key.cprev1, true)
	// Bound cache size per composition to avoid unbounded memory
	if len(s.cache) > 64 {
		clear(s.cache)
	}
	s.cache[key] = cands
	return cands
}

// CommitSource distinguishes active selection from implicit acceptance.
type CommitSource uint8

const (
	ExplicitChoice CommitSource = iota
	DefaultSpace
	AutoCommit
)

// Finish records one completed choice. Only explicit selection changes rank.
// The result reports whether the caller should schedule persistence.
func (s *Session) Finish(c Candidate, source CommitSource) bool {
	ud := s.eng.userDict()
	if ud == nil || c.Text == "" || isPureASCII(c.Text) {
		return false
	}
	switch source {
	case ExplicitChoice:
		s.Commit(c)
		return true
	case DefaultSpace:
		if c.FromUser {
			ud.Accept(c.PinyinKey, c.Text)
			return true
		}
	}
	return false
}

// Commit delegates to Engine.Commit and invalidates cached candidates since userdict changed.
func (s *Session) Commit(c Candidate) {
	s.eng.Commit(c)
	s.Reset()
}

// DeleteCandidate delegates to Engine.DeleteCandidate and invalidates cached candidates since userdict changed.
func (s *Session) DeleteCandidate(c Candidate) {
	s.eng.DeleteCandidate(c)
	s.Reset()
}

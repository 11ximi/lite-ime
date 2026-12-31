package engine

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/shuangpin"
	"github.com/11ximi/lite-ime/internal/userdict"
)

// Options tunes decoder behavior.
// Decoder parameters are centralized here so every value can be validated via Dev-set ablations.
type Options struct {
	BeamWidth         int
	MaxWordSyls       int
	MaxPostPerKey     int
	EOSWeight         float64
	AbbrevPenalty     float64 // unified per-initial penalty across ALL single-char, mixed, and pure-initial paths
	VowelSplitPenalty float64 // penalty when splitting unseparated vowel-initial syllable (e.g. "xi"+"an" inside "xian")
	MaxCandidates     int
	Fuzzy             pinyin.FuzzyConfig
	Scheme            shuangpin.SchemeName
	Rerank            RerankWeights
	InitialsFallback  bool    // complete the candidate tail from the model's initials index
	ContextWeight     float64 // blend weight for previous committed words
	ContextMaxDelta   float64 // cap on absolute context log10 score shift
	ContextMinGain    float64 // minimum score margin before context may replace rank 1
}

func DefaultOptions() Options {
	return Options{
		BeamWidth:         48,
		MaxWordSyls:       4,
		MaxPostPerKey:     24,
		EOSWeight:         0.85,
		AbbrevPenalty:     -1.15,
		VowelSplitPenalty: -0.55,
		MaxCandidates:     45, // default page size 5 x 9 pages for full pagination
		Scheme:            shuangpin.SchemeFull,
		Rerank:            DefaultRerankWeights(),
		InitialsFallback:  true,
		ContextWeight:     0.5,
		ContextMaxDelta:   1.5,
		ContextMinGain:    0.5,
	}
}

type engineConfig struct {
	opts Options
	sp   *shuangpin.Scheme
}

// Engine is a thread-safe Pinyin/Shuangpin -> Chinese sentence decoder backed by a unified
// zero-pointer Syllable Trie and optional user learning dictionary.
type Engine struct {
	m   *model.Model
	cfg atomic.Pointer[engineConfig]
	ud  *userdict.Store

	trieOnce sync.Once
	trie     *syllableTrie

	udMu        sync.RWMutex
	udCompiled  *compiledUD
	wordIDCache map[string]uint32
}

func New(m *model.Model, opts Options) *Engine {
	sp, _ := shuangpin.Get(opts.Scheme)
	e := &Engine{
		m:           m,
		wordIDCache: make(map[string]uint32, 256),
	}
	e.cfg.Store(&engineConfig{opts: opts, sp: sp})
	return e
}

func (e *Engine) config() *engineConfig {
	return e.cfg.Load()
}

func (e *Engine) getTrie() *syllableTrie {
	e.trieOnce.Do(func() {
		e.trie = buildSyllableTrie(e.m)
	})
	return e.trie
}

// WarmUp pre-builds the in-memory SyllableTrie at startup so the very first keystroke has zero cold-start delay.
func (e *Engine) WarmUp() {
	_ = e.getTrie()
}

// SetScheme switches between full pinyin and shuangpin schemes ("full", "xiaohe", "zrm", "ms").
// Configuration updates are published atomically so concurrent decoding never races with settings UI.
func (e *Engine) SetScheme(name shuangpin.SchemeName) error {
	sp, err := shuangpin.Get(name)
	if err != nil {
		return err
	}
	for {
		old := e.config()
		next := *old
		next.opts.Scheme = name
		next.sp = sp
		if e.cfg.CompareAndSwap(old, &next) {
			break
		}
	}
	return nil
}

// SetFuzzy updates fuzzy pinyin settings.
func (e *Engine) SetFuzzy(cfg pinyin.FuzzyConfig) {
	for {
		old := e.config()
		next := *old
		next.opts.Fuzzy = cfg
		if e.cfg.CompareAndSwap(old, &next) {
			break
		}
	}
}

// Options returns a copy of current decoder options.
func (e *Engine) Options() Options {
	return e.config().opts
}

// CleanInput normalizes raw user input respecting the active scheme (MS Shuangpin allows ';').
func (e *Engine) CleanInput(raw string) string {
	return cleanInput(e.config().sp, raw)
}

func cleanInput(sp *shuangpin.Scheme, raw string) string {
	if sp != nil && sp.Name == shuangpin.SchemeMS {
		raw = strings.ToLower(strings.TrimSpace(raw))
		var b strings.Builder
		b.Grow(len(raw))
		prevSep := true
		for i := 0; i < len(raw); i++ {
			c := raw[i]
			if (c >= 'a' && c <= 'z') || c == ';' {
				b.WriteByte(c)
				prevSep = false
			} else if (c == '\'' || c == ' ') && !prevSep {
				b.WriteByte('\'')
				prevSep = true
			}
		}
		return strings.TrimRight(b.String(), "'")
	}
	return pinyin.CleanInput(raw)
}

// SplitDisplay formats raw input into readable syllables for the composition UI.
func (e *Engine) SplitDisplay(raw string) []string {
	sp := e.config().sp
	return splitDisplayWith(sp, cleanInput(sp, raw))
}

func splitDisplayWith(sp *shuangpin.Scheme, clean string) []string {
	if sp != nil {
		return sp.SplitDisplay(clean)
	}
	return pinyin.BestSyllableSplit(clean)
}

// Decode starts an independent composition. All stages use the same configuration.
func (e *Engine) Decode(raw string) []Candidate {
	cfg := e.config()
	return e.decodeCore(cleanInput(cfg.sp, raw), cfg, ^uint32(0), model.BOSWordID, 0, 0, true)
}

func (e *Engine) decodeCore(clean string, cfg *engineConfig, prev2, prev1, cprev2, cprev1 uint32, allowTypo bool) []Candidate {
	if clean == "" {
		return nil
	}
	m, opts := e.m, cfg.opts
	ud := e.userDict()
	cud := e.getCompiledUD(ud)
	if cud == nil {
		cud = &compiledUD{}
	}
	if prev1 == ^uint32(0) || prev1 >= m.VocabCount {
		prev1 = model.BOSWordID
		prev2 = ^uint32(0)
	} else if prev2 != ^uint32(0) && prev2 >= m.VocabCount {
		prev2 = ^uint32(0)
	}
	if cprev1 < 2 || cprev1 >= m.VocabCount {
		cprev2, cprev1 = 0, 0
	} else if cprev2 >= m.VocabCount || cprev2 < 2 {
		cprev2 = 0
	}

	english := lookupEnglish(m, clean)
	edges, spans := e.buildLattice(clean, cfg)
	split := splitDisplayWith(cfg.sp, clean)
	beams := search(m, cfg, clean, split, spans, cud, prev2, prev1)
	set := reconstructCandidates(m, spans, beams, cud)
	rank := m.Meta.Rank
	canFullZh := canFullySegmentSyllables(clean, edges)
	// The short-query choice model leaves fully segmented multi-word sentences
	// to the trigram decoder, where it was not trained on long context.
	sentenceLike := canFullZh && len(set.list) > 0 && len(set.list[0].WordIDs) > 1
	learned := cfg.sp == nil && prev1 == model.BOSWordID && rank != nil && rank.Schema == ChoiceSchema && len(rank.Weights) == len(ChoiceVector{}) && rank.Scale > 0 && !sentenceLike
	if learned {
		rerankFullCandidates(m, set.list, opts.Rerank)
		rankChoices(m, set, rank)
	}
	prefixes := e.personalize(set, ud, clean, split, cfg)
	if ud != nil || len(cud.demoteText) > 0 {
		set.sort()
	}
	// Unparseable inputs get typo recovery at any supported length. For
	// parseable inputs, try it only on short word-sized queries where an
	// accidental adjacent swap is both common and cheap to correct.
	tryTypo := len(clean) >= 4 && len(clean) <= 24 &&
		(!canSegmentWithCorrections(clean, edges) || len(clean) <= 16)
	if allowTypo && cfg.sp == nil && english.Text == "" && tryTypo {
		if corrections := e.decodeSingleTypoTransposition(clean, cfg, prev2, prev1); len(corrections) > 0 {
			for _, c := range corrections {
				set.add(c, false)
			}
			set.sort()
		}
	}
	weights := opts.Rerank
	standaloneLexical := standaloneLexicalInput(clean, cfg.sp == nil)
	// Only adjust a sentence-start score when the beam actually used one.
	if prev1 != model.BOSWordID || standaloneLexical {
		weights.LexicalPrior = 0
	}
	if !learned {
		rerankFullCandidates(m, set.list, weights)
		if opts.InitialsFallback && cfg.sp == nil && !canFullZh {
			for i, c := range set.list[:min(len(set.list), RerankLimit)] {
				set.index[c.Text] = i
			}
		}
	}
	if prev1 == model.BOSWordID && cprev1 >= 2 {
		rerankWithContext(m, set, cprev2, cprev1, opts.ContextWeight, opts.ContextMaxDelta, opts.ContextMinGain, standaloneLexical)
	}
	out := assembleCandidates(m, opts, clean, split, set, english, canFullZh, spans[0], prefixes)
	if opts.InitialsFallback && cfg.sp == nil && !canFullZh {
		out = supplementInitials(m, clean, out, set, opts.MaxCandidates)
	}
	if cfg.sp == nil && !canFullZh {
		out = supplementAbbreviations(m, clean, out, opts.MaxCandidates)
	}
	return out
}

// standaloneLexicalInput reports whether raw is a standalone single-syllable query
// (full pinyin, or a single-letter initial in full-pinyin mode) rather than a
// sentence-like multi-syllable composition. Those queries are usually one word or
// particle, so ranking them by unigram frequency is more meaningful than
// P(word | <BOS>) or using a sentence-start baseline for context reranking.
func standaloneLexicalInput(clean string, fullPinyin bool) bool {
	if !fullPinyin || strings.ContainsRune(clean, '\'') {
		return false
	}
	if pinyin.IsFullSyllable(clean) {
		return true
	}
	return len(clean) == 1 && clean[0] >= 'a' && clean[0] <= 'z'
}

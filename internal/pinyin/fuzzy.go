package pinyin

// FuzzyConfig toggles common Mandarin fuzzy pinyin equivalences (matching WeChat/Sogou options).
type FuzzyConfig struct {
	ZZh     bool // z  <-> zh
	CCh     bool // c  <-> ch
	SSh     bool // s  <-> sh
	LN      bool // l  <-> n
	FH      bool // f  <-> h
	RL      bool // r  <-> l
	AnAng   bool // an <-> ang
	EnEng   bool // en <-> eng
	InIng   bool // in <-> ing
	IanIang bool // ian <-> iang
	UanUang bool // uan <-> uang
}

// CommonFuzzyConfig enables the most frequently requested Mandarin fuzzy pairs.
func CommonFuzzyConfig() FuzzyConfig {
	return FuzzyConfig{
		ZZh:   true,
		CCh:   true,
		SSh:   true,
		AnAng: true,
		EnEng: true,
		InIng: true,
	}
}

// Enabled reports whether any fuzzy rule is active.
func (c FuzzyConfig) Enabled() bool {
	return c.ZZh || c.CCh || c.SSh || c.LN || c.FH || c.RL ||
		c.AnAng || c.EnEng || c.InIng || c.IanIang || c.UanUang
}

// FuzzyVariant is a canonical syllable produced from fuzzy expansion with an associated log10 penalty.
type FuzzyVariant struct {
	Syllable string
	Penalty  float64
}

// ExpandFuzzy returns the original canonical syllable plus any valid fuzzy variants.
// Exact match always comes first with Penalty 0.0; fuzzy rewrites carry a mild negative penalty
// so exact matches win when equally plausible while fuzzy corrections win when exact is nonsensical.
func ExpandFuzzy(syl string, cfg FuzzyConfig) []FuzzyVariant {
	if !cfg.Enabled() || syl == "" {
		return []FuzzyVariant{{Syllable: syl, Penalty: 0}}
	}

	const fuzzyPen = -0.65
	seen := make(map[string]float64, 4)
	seen[syl] = 0

	// 1. Initial consonant rewrites
	var initVariants []FuzzyVariant
	initVariants = append(initVariants, FuzzyVariant{Syllable: syl, Penalty: 0})

	addInit := func(alt string) {
		if IsValidSyllable(alt) {
			initVariants = append(initVariants, FuzzyVariant{Syllable: alt, Penalty: fuzzyPen})
		}
	}

	if cfg.ZZh {
		if len(syl) >= 2 && syl[:2] == "zh" {
			addInit("z" + syl[2:])
		} else if syl[0] == 'z' && (len(syl) == 1 || syl[1] != 'h') {
			addInit("zh" + syl[1:])
		}
	}
	if cfg.CCh {
		if len(syl) >= 2 && syl[:2] == "ch" {
			addInit("c" + syl[2:])
		} else if syl[0] == 'c' && (len(syl) == 1 || syl[1] != 'h') {
			addInit("ch" + syl[1:])
		}
	}
	if cfg.SSh {
		if len(syl) >= 2 && syl[:2] == "sh" {
			addInit("s" + syl[2:])
		} else if syl[0] == 's' && (len(syl) == 1 || syl[1] != 'h') {
			addInit("sh" + syl[1:])
		}
	}
	if cfg.LN {
		if syl[0] == 'l' {
			addInit("n" + syl[1:])
		} else if syl[0] == 'n' {
			addInit("l" + syl[1:])
		}
	}
	if cfg.FH {
		if syl[0] == 'f' {
			addInit("h" + syl[1:])
		} else if syl[0] == 'h' {
			addInit("f" + syl[1:])
		}
	}
	if cfg.RL {
		if syl[0] == 'r' {
			addInit("l" + syl[1:])
		} else if syl[0] == 'l' {
			addInit("r" + syl[1:])
		}
	}

	for _, iv := range initVariants {
		if prev, ok := seen[iv.Syllable]; !ok || iv.Penalty > prev {
			seen[iv.Syllable] = iv.Penalty
		}
	}

	// 2. Final (rhyme) rewrites applied to all initial variants
	addFinal := func(base FuzzyVariant, suffix, repl string) {
		if len(base.Syllable) >= len(suffix) && base.Syllable[len(base.Syllable)-len(suffix):] == suffix {
			alt := base.Syllable[:len(base.Syllable)-len(suffix)] + repl
			if IsValidSyllable(alt) {
				pen := base.Penalty + fuzzyPen
				if prev, ok := seen[alt]; !ok || pen > prev {
					seen[alt] = pen
				}
			}
		}
	}

	for _, iv := range initVariants {
		if cfg.IanIang {
			addFinal(iv, "iang", "ian")
			addFinal(iv, "ian", "iang")
		}
		if cfg.UanUang {
			addFinal(iv, "uang", "uan")
			addFinal(iv, "uan", "uang")
		}
		if cfg.AnAng {
			// Avoid double-rewriting ian/uan unless AnAng is also active
			addFinal(iv, "ang", "an")
			addFinal(iv, "an", "ang")
		}
		if cfg.EnEng {
			addFinal(iv, "eng", "en")
			addFinal(iv, "en", "eng")
		}
		if cfg.InIng {
			addFinal(iv, "ing", "in")
			addFinal(iv, "in", "ing")
		}
	}

	out := make([]FuzzyVariant, 0, len(seen))
	out = append(out, FuzzyVariant{Syllable: syl, Penalty: 0})
	for s, pen := range seen {
		if s == syl {
			continue
		}
		out = append(out, FuzzyVariant{Syllable: s, Penalty: pen})
	}
	return out
}

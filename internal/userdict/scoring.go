package userdict

import (
	"math"
	"sort"
	"time"
)

func (s *Store) scoreEntriesLocked(list []*Entry) []Match {
	if len(list) == 0 {
		return nil
	}
	now := time.Now().Unix()
	out := make([]Match, 0, len(list))
	for _, e := range list {
		out = append(out, Match{
			Text:       e.Text,
			PinyinKey:  e.PinyinKey,
			Boost:      entryBoost(e, now),
			Confidence: confidence(e, now),
			Count:      e.Count,
			Pinned:     e.Pinned,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Boost == out[j].Boost {
			return out[i].Text < out[j].Text
		}
		return out[i].Boost > out[j].Boost
	})
	return out
}

// One unit of prior evidence represents the system ranking. Time decay
// applies to the count before smoothing, including old imported entries.
func effectiveCount(e *Entry, now int64) float64 {
	days := float64(max(0, now-e.LastUsed)) / 86400
	return float64(max(0, e.Count)) * math.Exp(-days/60)
}

func confidence(e *Entry, now int64) float64 {
	if e.Pinned {
		return 1
	}
	n := effectiveCount(e, now)
	return n / (1 + n)
}

func entryBoost(e *Entry, now int64) float64 {
	if e.Pinned {
		return 3.5
	}
	n := effectiveCount(e, now)
	return min(2.6, n/(1+n)*math.Log10(1+n))
}

func bigramBoostValue(be BigramEntry, now int64) float64 {
	days := float64(now-be.LastUsed) / 86400.0
	if days < 0 {
		days = 0
	}
	boost := (0.75 + 0.40*math.Log2(1.0+float64(be.Count))) * math.Exp(-days/60.0)
	if boost > 2.0 {
		boost = 2.0
	}
	return boost
}

// BigramBoost returns a smooth log10 probability boost if the user previously committed (w1, w2).
func (s *Store) BigramBoost(w1, w2 string) float64 {
	if s == nil || w1 == "" || w2 == "" {
		return 0
	}
	snap := s.snap.Load()
	if snap == nil || len(snap.Bigrams) == 0 {
		return 0
	}
	return snap.Bigrams[w1+"\t"+w2]
}

// DemotePenalty returns a negative log10 penalty if the user explicitly deleted/demoted text.
func (s *Store) DemotePenalty(text string) float64 {
	if s == nil || text == "" {
		return 0
	}
	snap := s.snap.Load()
	if snap == nil || len(snap.Demoted) == 0 {
		return 0
	}
	return snap.Demoted[text]
}

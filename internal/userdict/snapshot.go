package userdict

import (
	"maps"
	"time"
)

// DecodeSnapshot is an immutable, lock-free snapshot of user bigram boosts and demotions
// for zero-lock beam decoding.
type DecodeSnapshot struct {
	Version       uint64
	ParentVersion uint64 // previous snapshot when the only edits were pair updates
	ChangedPairs  []string
	refreshed     int64
	Bigrams       map[string]float64 // "w1\tw2" -> positive log10 boost
	Demoted       map[string]float64 // surface text -> negative log10 penalty
}

// Version returns a monotonically increasing mutation counter.
func (s *Store) Version() uint64 {
	if s == nil {
		return 0
	}
	return s.version.Load()
}

// Snapshot returns an immutable decode snapshot with zero locking.
func (s *Store) Snapshot() *DecodeSnapshot {
	if s == nil {
		return nil
	}
	return s.snap.Load()
}

// Snapshot readers may still hold the previous maps. Clone the pair table
// without recalculating all decay values. Refresh at least daily on updates.
func (s *Store) updatePairsLocked(keys []string, now int64) {
	prev := s.snap.Load()
	if prev == nil || len(prev.Bigrams) == 0 || now-prev.refreshed >= 86400 {
		s.rebuildSnapshotLocked()
		return
	}
	next := *prev
	next.Bigrams = maps.Clone(prev.Bigrams)
	for _, k := range keys {
		next.Bigrams[k] = bigramBoostValue(s.bigrams[k], now)
	}
	next.Version = s.version.Add(1)
	next.ParentVersion = prev.Version
	next.ChangedPairs = keys
	s.snap.Store(&next)
}

func (s *Store) rebuildSnapshotLocked() {
	ver := s.version.Add(1)
	now := time.Now().Unix()

	var biMap map[string]float64
	if len(s.bigrams) > 0 {
		biMap = make(map[string]float64, len(s.bigrams))
		for k, be := range s.bigrams {
			biMap[k] = bigramBoostValue(be, now)
		}
	}
	var demMap map[string]float64
	if len(s.demoted) > 0 {
		demMap = make(map[string]float64, len(s.demoted))
		for k := range s.demoted {
			demMap[k] = -4.5
		}
	}
	s.snap.Store(&DecodeSnapshot{
		Version:   ver,
		refreshed: now,
		Bigrams:   biMap,
		Demoted:   demMap,
	})
}

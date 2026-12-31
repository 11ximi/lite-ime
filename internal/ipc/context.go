package ipc

import "time"

const (
	// contextTTL bounds how long a committed word may help the next composition.
	contextTTL = 10 * time.Second
	// Only the previous two words are kept, matching the LM trigram context.
	contextMaxWords = 2
)

// clearContextLocked drops the cross-commit context at a hard boundary (focus
// change, punctuation, Enter/Esc, mode change, mouse selection, caret jump).
func (m *Manager) clearContextLocked() {
	m.contextWords = m.contextWords[:0]
	m.contextStamp = time.Time{}
}

// recordContextLocked keeps the last two model word IDs from one committed
// composition. Empty/unknown IDs clear the context rather than leaving stale
// words behind.
func (m *Manager) recordContextLocked(ids []uint32) {
	var keep []uint32
	for _, id := range ids {
		if id >= 2 {
			keep = append(keep, id)
		}
	}
	if len(keep) == 0 {
		m.clearContextLocked()
		return
	}
	if len(keep) > contextMaxWords {
		keep = keep[len(keep)-contextMaxWords:]
	}
	m.contextWords = append(m.contextWords[:0], keep...)
	m.contextStamp = time.Now()
}

// currentContextLocked returns a copy of the valid context, expiring it after
// a pause. A copy avoids exposing the manager slice to the decoder.
func (m *Manager) currentContextLocked() []uint32 {
	if len(m.contextWords) == 0 {
		return nil
	}
	if time.Since(m.contextStamp) > contextTTL {
		m.clearContextLocked()
		return nil
	}
	return append([]uint32(nil), m.contextWords...)
}

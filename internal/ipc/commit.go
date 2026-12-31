package ipc

import (
	"strings"
	"unicode/utf8"

	"github.com/11ximi/lite-ime/internal/engine"
)

func (m *Manager) isComposingLocked() bool {
	return m.preedit != "" || len(m.partialTexts) > 0
}

func (m *Manager) rawCommitTextLocked() string {
	if len(m.partialTexts) == 0 {
		return m.preedit
	}
	return strings.Join(m.partialTexts, "") + m.preedit
}

func (m *Manager) flushPartialOnlyLocked() string {
	commit := strings.Join(m.partialTexts, "")
	var ids []uint32
	for _, part := range m.partialWordIDs {
		ids = append(ids, part...)
	}
	m.recordContextLocked(ids)
	if len(m.partialTexts) >= 2 {
		m.flushCompoundLocked()
		m.sess.Reset()
	}
	m.clearCompositionLocked()
	m.lastRune, _ = utf8.DecodeLastRuneInString(commit)
	return commit
}

func (m *Manager) commitIndexLocked(idx int, source engine.CommitSource) string {
	if idx != 0 {
		source = engine.ExplicitChoice
	}
	c := m.cands[idx]
	clean := m.eng.CleanInput(m.preedit)

	if c.ConsumedLen < len(clean) {
		// In-composition partial selection: keep selected prefix inside preedit so user can
		// continue typing conditioned on it OR press Backspace to undo it cleanly!
		m.partialTexts = append(m.partialTexts, c.Text)
		m.partialRawPinyins = append(m.partialRawPinyins, clean[:c.ConsumedLen])
		m.partialPinyins = append(m.partialPinyins, c.PinyinKey)
		m.partialWords = append(m.partialWords, append([]string(nil), c.Words...))
		m.partialWordIDs = append(m.partialWordIDs, append([]uint32(nil), c.WordIDs...))
		m.preedit = strings.TrimLeft(clean[c.ConsumedLen:], "'")
		m.recomputeLocked()
		return ""
	}

	// A compound is one choice. Learning the tail separately would double
	// count its word pairs and promote it even when it was only auto-filled.
	finalText := c.Text
	var committedIDs []uint32
	if len(m.partialTexts) > 0 {
		for _, part := range m.partialWordIDs {
			committedIDs = append(committedIDs, part...)
		}
		committedIDs = append(committedIDs, c.WordIDs...)
		m.partialTexts = append(m.partialTexts, c.Text)
		m.partialPinyins = append(m.partialPinyins, c.PinyinKey)
		m.partialWords = append(m.partialWords, append([]string(nil), c.Words...))
		finalText = strings.Join(m.partialTexts, "")
		m.flushCompoundLocked()
		m.sess.Reset()
	} else {
		committedIDs = append(committedIDs, c.WordIDs...)
		if m.sess.Finish(c, source) {
			m.scheduleUserDictSaveLocked()
		}
	}
	// Keep only model-word context. Raw/English commits clear it instead of
	// carrying a stale Chinese phrase across a language switch.
	m.recordContextLocked(committedIDs)
	m.lastRune, _ = utf8.DecodeLastRuneInString(finalText)
	m.clearCompositionLocked()
	return finalText
}

func (m *Manager) flushCompoundLocked() {
	if len(m.partialTexts) >= 2 && m.ud != nil {
		fullText := strings.Join(m.partialTexts, "")
		var nonEmptyPys []string
		for _, py := range m.partialPinyins {
			if py != "" {
				nonEmptyPys = append(nonEmptyPys, py)
			}
		}
		var flatWords []string
		for _, ws := range m.partialWords {
			flatWords = append(flatWords, ws...)
		}
		fullPy := strings.Join(nonEmptyPys, "'")
		if len([]rune(fullText)) <= 8 {
			m.ud.RecordCommit(fullPy, fullText, flatWords)
			m.scheduleUserDictSaveLocked()
		}
	}
	m.partialTexts = m.partialTexts[:0]
	m.partialRawPinyins = m.partialRawPinyins[:0]
	m.partialPinyins = m.partialPinyins[:0]
	m.partialWords = m.partialWords[:0]
	m.partialWordIDs = m.partialWordIDs[:0]
}

func (m *Manager) clearCompositionLocked() {
	m.preedit = ""
	m.cands = nil
	m.page = 0
	m.highlight = 0
	m.partialTexts = m.partialTexts[:0]
	m.partialRawPinyins = m.partialRawPinyins[:0]
	m.partialPinyins = m.partialPinyins[:0]
	m.partialWords = m.partialWords[:0]
	m.partialWordIDs = m.partialWordIDs[:0]
}

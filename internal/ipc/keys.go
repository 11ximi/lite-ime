package ipc

import (
	"unicode/utf8"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/shuangpin"
)

func (m *Manager) handleKeyLocked(req Request, dryRun bool) Response {
	// Never interfere with password fields
	if m.passwordMode {
		return Response{OK: true, Eat: false, Mode: m.mode}
	}

	// Shift taps are tracked and handled locally by the TSF shim (it owns key timing and
	// mouse state) which calls the toggle_mode op; the daemon never toggles on Shift itself.

	// Only process KeyDown events for normal keys
	if !req.Down {
		return Response{OK: true, Eat: false, Mode: m.mode}
	}

	// Ctrl shortcuts handled by IME: Ctrl+Space (toggle zh/en), Ctrl+. (toggle punct), Ctrl+Del/K (demote candidate)
	if (req.Mods&ModCtrl) != 0 && (req.Mods&(ModAlt|ModWin)) == 0 {
		if m.ctrlSpaceToggle && req.VK == VKSpace {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			commit, badge := m.toggleModeLocked()
			return m.buildResponseLocked(true, commit, badge)
		}
		if req.VK == VKOemPeriod {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			m.englishPunct = !m.englishPunct
			badge := "。，"
			if m.englishPunct {
				badge = ".,"
			}
			m.emitSnapshotLocked(badge)
			return m.buildResponseLocked(true, "", badge)
		}
		if m.isComposingLocked() && (req.VK == VKDelete || req.VK == 'K') {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			idx := m.page*m.pageSize + m.highlight
			if idx >= 0 && idx < len(m.cands) {
				m.sess.DeleteCandidate(m.cands[idx])
				m.scheduleUserDictSaveLocked()
				m.recomputeLocked()
				m.emitSnapshotLocked("")
			}
			return m.buildResponseLocked(true, "", "")
		}
		if m.isComposingLocked() {
			// Never leak Ctrl+C/X/V/Z/A to the host while a composition is active: that would
			// leave the host inline preedit and daemon state out of sync. Swallow until composition ends.
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			return m.buildResponseLocked(true, "", "")
		}
		// Idle: never swallow Ctrl+C / Ctrl+V / Ctrl+Z / etc.
		return Response{OK: true, Eat: false, Mode: m.mode}
	}

	// English mode: pass everything straight through, but still track the last char so switching
	// back to Chinese keeps digit/letter punctuation rules (3.14, a.b) accurate.
	if m.mode == "en" {
		m.clearContextLocked()
		if len(req.Char) > 0 {
			m.lastRune, _ = utf8.DecodeLastRuneInString(req.Char)
		}
		return Response{OK: true, Eat: false, Mode: m.mode}
	}

	// Never swallow Alt or Win shortcuts
	if (req.Mods & (ModAlt | ModWin)) != 0 {
		return Response{OK: true, Eat: false, Mode: m.mode}
	}

	// Printable ASCII char from TSF
	var ch byte
	if len(req.Char) == 1 && req.Char[0] >= 32 && req.Char[0] < 127 {
		ch = req.Char[0]
	}

	// 1. Uppercase letter outside composition: one-shot English passthrough (e.g. Shift+N, CapsLock).
	// It must NOT create a sticky English state: the next lowercase letter immediately resumes
	// Chinese composition (matching mainstream IMEs / wechat-ime mixed input). English words are typed
	// in lowercase and picked from the candidate list (e.g. "github" -> "GitHub").
	// Note: lastRune is updated even on dryRun so a client that sends
	// "test_key" followed by "key" (simulators/e2e) observes the same state after both calls.
	if !m.isComposingLocked() && ch >= 'A' && ch <= 'Z' {
		m.clearContextLocked()
		m.lastRune = rune(ch)
		return Response{OK: true, Eat: false, Mode: m.mode}
	}

	// 1b. Lowercase a-z starts or extends composition (uppercase while composing also extends raw English mix)
	if m.eng == nil {
		return Response{OK: true, Eat: false, Mode: m.mode}
	}
	isMS := m.eng.Options().Scheme == shuangpin.SchemeMS
	if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z' && m.isComposingLocked()) || (ch == '\'' && m.preedit != "") || (ch == ';' && isMS && m.preedit != "") {
		if dryRun {
			return Response{OK: true, Eat: true, Mode: m.mode}
		}
		m.preedit += string(ch)
		m.recomputeLocked()
		m.emitSnapshotLocked("")
		return m.buildResponseLocked(true, "", "")
	}

	// 2. Keys that only act while composing. Every key that can affect an active composition MUST
	// be fully handled here (either applied or explicitly consumed) so the daemon never returns
	// Eat=false with a still-active composition.
	if m.isComposingLocked() {
		if req.VK == VKBack {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			m.lastRune = 0
			if len(m.preedit) > 0 {
				m.preedit = m.preedit[:len(m.preedit)-1]
				if m.preedit == "" {
					if len(m.partialTexts) > 0 {
						// Stay in composition displaying committed partial prefix; next Backspace undoes it
						m.cands = nil
						m.page = 0
						m.highlight = 0
					} else {
						m.clearCompositionLocked()
					}
				} else {
					m.recomputeLocked()
				}
			} else if len(m.partialTexts) > 0 {
				// Pop the last partial selection back into editable raw pinyin (in-composition Backspace undo!)
				last := len(m.partialTexts) - 1
				restoredRaw := m.partialRawPinyins[last]
				m.partialTexts = m.partialTexts[:last]
				m.partialRawPinyins = m.partialRawPinyins[:last]
				m.partialPinyins = m.partialPinyins[:last]
				m.partialWords = m.partialWords[:last]
				m.partialWordIDs = m.partialWordIDs[:last]
				m.preedit = restoredRaw
				if m.preedit != "" {
					m.recomputeLocked()
				} else if !m.isComposingLocked() {
					m.clearCompositionLocked()
				}
			}
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, "", "")
		}

		if req.VK == VKEscape {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			m.clearCompositionLocked()
			m.clearContextLocked()
			m.lastRune = 0
			m.punct.Reset()
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, "", "")
		}

		if req.VK == VKReturn {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			commit := m.rawCommitTextLocked()
			m.clearCompositionLocked()
			m.clearContextLocked()
			m.lastRune = 0
			m.punct.Reset()
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, commit, "")
		}

		if req.VK == VKSpace {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			idx := m.page*m.pageSize + m.highlight
			var commit string
			if idx >= 0 && idx < len(m.cands) {
				commit = m.commitIndexLocked(idx, engine.DefaultSpace)
			} else if len(m.partialTexts) > 0 && m.preedit == "" {
				commit = m.flushPartialOnlyLocked()
			} else {
				commit = m.rawCommitTextLocked()
				m.clearCompositionLocked()
				m.clearContextLocked()
			}
			if commit != "" {
				m.lastRune, _ = utf8.DecodeLastRuneInString(commit)
			}
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, commit, "")
		}

		// Digits: select only if the target slot actually exists; otherwise fall through to the
		// out-of-range digit path (commit current highlight/raw + append digit) so no digit is lost.
		if ch >= '0' && ch <= '9' {
			if ch >= '1' && ch <= byte('0'+m.pageSize) {
				slot := int(ch - '1')
				idx := m.page*m.pageSize + slot
				if idx >= 0 && idx < len(m.cands) {
					if dryRun {
						return Response{OK: true, Eat: true, Mode: m.mode}
					}
					commit := m.commitIndexLocked(idx, engine.ExplicitChoice)
					m.emitSnapshotLocked("")
					return m.buildResponseLocked(true, commit, "")
				}
			}
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			idx := m.page*m.pageSize + m.highlight
			var commit string
			if idx >= 0 && idx < len(m.cands) {
				commit = m.commitIndexLocked(idx, engine.AutoCommit)
			}
			if m.isComposingLocked() {
				commit += m.rawCommitTextLocked()
				m.clearCompositionLocked()
			}
			m.clearContextLocked()
			commit += string(ch)
			m.lastRune = rune(ch)
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, commit, "")
		}

		// Paging: only consume the key when the target page exists. On the first/last page
		// ', . [ ]' must fall through to the composing punctuation/character handler below.
		isPageNext := ch == '=' || ch == ']' || req.VK == VKNext || (m.commaPeriodPage && ch == '.')
		isPagePrev := ch == '-' || ch == '[' || req.VK == VKPrior || (m.commaPeriodPage && ch == ',')
		if isPageNext {
			if m.page+1 < m.totalPagesLocked() {
				if dryRun {
					return Response{OK: true, Eat: true, Mode: m.mode}
				}
				m.page++
				m.highlight = 0
				m.emitSnapshotLocked("")
				return m.buildResponseLocked(true, "", "")
			}
			if ch == 0 { // pure PageDown at last page: consume as no-op while composing
				if dryRun {
					return Response{OK: true, Eat: true, Mode: m.mode}
				}
				return m.buildResponseLocked(true, "", "")
			}
		} else if isPagePrev {
			if m.page > 0 {
				if dryRun {
					return Response{OK: true, Eat: true, Mode: m.mode}
				}
				m.page--
				m.highlight = 0
				m.emitSnapshotLocked("")
				return m.buildResponseLocked(true, "", "")
			}
			if ch == 0 { // pure PageUp at first page: consume as no-op while composing
				if dryRun {
					return Response{OK: true, Eat: true, Mode: m.mode}
				}
				return m.buildResponseLocked(true, "", "")
			}
		}

		if req.VK == VKRight || req.VK == VKDown {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			curPageLen := m.pageLenLocked()
			if m.highlight+1 < curPageLen {
				m.highlight++
			} else if m.page+1 < m.totalPagesLocked() {
				m.page++
				m.highlight = 0
			}
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, "", "")
		}

		if req.VK == VKLeft || req.VK == VKUp {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			if m.highlight > 0 {
				m.highlight--
			} else if m.page > 0 {
				m.page--
				m.highlight = m.pageLenLocked() - 1
			}
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, "", "")
		}

		if req.VK == VKTab {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			if n := m.pageLenLocked(); n > 0 {
				m.highlight = (m.highlight + 1) % n
			}
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, "", "")
		}
		if req.VK == VKHome || req.VK == VKEnd {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			n := m.pageLenLocked()
			if n > 0 {
				if req.VK == VKHome {
					m.highlight = 0
				} else {
					m.highlight = n - 1
				}
			}
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, "", "")
		}
		if req.VK == VKDelete || req.VK == VKInsert {
			// Consume editing keys that would otherwise invalidate the host composition.
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			return m.buildResponseLocked(true, "", "")
		}

		// Any remaining printable ASCII while composing: commit the highlighted candidate (if any)
		// plus the converted smart punctuation (or raw character). This guarantees that keys such
		// as '/', '@', '#', '%', '&', '+' never fall through to the host ahead of the composition.
		if ch != 0 {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			idx := m.page*m.pageSize + m.highlight
			var commit string
			if idx >= 0 && idx < len(m.cands) {
				commit = m.commitIndexLocked(idx, engine.AutoCommit)
			}
			if m.isComposingLocked() {
				commit += m.rawCommitTextLocked()
				m.clearCompositionLocked()
			}
			m.clearContextLocked()
			var piece string
			if isSmartPunctByte(ch) {
				piece = m.punct.ConvertPunct(ch, m.lastRune, !m.englishPunct)
			} else {
				piece = string(ch)
			}
			commit += piece
			m.lastRune, _ = utf8.DecodeLastRuneInString(commit)
			m.emitSnapshotLocked("")
			return m.buildResponseLocked(true, commit, "")
		}

		// Any other non-character key while composing passes through without touching composition.
		if dryRun {
			return Response{OK: true, Eat: false, Mode: m.mode}
		}
		return m.buildResponseLocked(false, "", "")
	}

	// 3. Idle Chinese mode: anything typed outside composition is a boundary
	// for cross-commit context (punctuation, Enter, arrows, Backspace, etc.).
	if !m.isComposingLocked() {
		m.clearContextLocked()
	}
	if ch != 0 && isSmartPunctByte(ch) && !m.englishPunct {
		mapped := m.punct.ConvertPunct(ch, m.lastRune, true)
		if mapped != string(ch) {
			if dryRun {
				return Response{OK: true, Eat: true, Mode: m.mode}
			}
			m.lastRune, _ = utf8.DecodeLastRuneInString(mapped)
			return m.buildResponseLocked(true, mapped, "")
		}
	}

	// Idle edits invalidate the preceding character used for smart punctuation.
	// Note: TSF never calls OnKeyDown after OnTestKeyDown returns Eat=false, so update directly here.
	if !m.isComposingLocked() {
		switch {
		case req.VK == VKBack:
			m.lastRune = 0
		case req.VK == VKDelete || req.VK == VKReturn ||
			req.VK == VKLeft || req.VK == VKRight || req.VK == VKUp || req.VK == VKDown ||
			req.VK == VKHome || req.VK == VKEnd || req.VK == VKPrior || req.VK == VKNext:
			m.lastRune = 0
			m.punct.Reset()
		}
	}

	if ch != 0 {
		m.lastRune = rune(ch)
	}
	return Response{OK: true, Eat: false, Mode: m.mode}
}

func isSmartPunctByte(b byte) bool {
	switch b {
	case ',', '.', '?', '!', ':', ';', '(', ')', '[', ']', '<', '>', '\\', '^', '_', '$', '~', '"', '\'':
		return true
	}
	return false
}

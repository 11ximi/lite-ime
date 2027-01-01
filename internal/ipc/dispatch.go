package ipc

import (
	"strings"

	"github.com/11ximi/lite-ime/internal/engine"
)

// Handle processes a single IPC request from the TSF shim or test client.
func (m *Manager) Handle(req Request) Response {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Replay only the most recent synchronous pipe request. A lost response
	// must not cause a second edit after reconnect, focus change or restart.
	if req.RequestID != "" && req.RequestID == m.lastRequestID {
		if req.Op == m.lastOp && req.Hwnd == m.lastHwnd {
			return m.lastReply
		}
		return Response{Error: "request identity mismatch"}
	}
	if req.Retry {
		return Response{Error: "stale retry"}
	}
	resp := m.handleLocked(req)
	m.lastRequestID, m.lastOp, m.lastHwnd = req.RequestID, req.Op, req.Hwnd
	m.lastReply = Response{}
	if req.RequestID != "" {
		m.lastReply = resp
	}
	return resp
}

func (m *Manager) handleLocked(req Request) Response {
	// Shift can be the first input after restarting the daemon or switching
	// windows. Only the actual foreground TSF thread can reclaim focus.
	if req.Op == "toggle_mode" && req.Active {
		if req.Password || req.Hwnd == 0 || m.isForeground == nil || !m.isForeground(req.Hwnd) {
			return Response{Error: "inactive host"}
		}
		if req.Hwnd != m.activeHwnd {
			focus := req
			focus.Op = "focus"
			m.handleLocked(focus)
		}
	}
	switch req.Op {
	case "state", "select", "page", "toggle_mode", "poll_commit":
		if m.passwordMode || (req.Hwnd != 0 && req.Hwnd != m.activeHwnd) ||
			(req.Op == "poll_commit" && req.Hwnd != m.activeHwnd) {
			return Response{Error: "inactive host"}
		}
	}
	switch req.Op {
	case "ping":
		return Response{OK: true, Mode: m.mode}

	case "focus":
		// Prevent cross-process focus race: a delayed blur (active=false) from a previous host app
		// MUST NEVER clobber the newly focused app's state or hide its candidate popup.
		if !req.Active {
			if req.Hwnd != 0 && m.activeHwnd != 0 && req.Hwnd != m.activeHwnd {
				return Response{OK: true, Mode: m.mode}
			}
			hadComp := m.isComposingLocked()
			m.pendingCommit = ""
			m.activeHwnd, m.activeApp = 0, ""
			m.hasCaret = false
			m.passwordMode = false
			m.inProcUI = false
			m.clearCompositionLocked()
			m.clearContextLocked()
			m.lastRune = 0
			m.punct.Reset()
			if hadComp {
				m.emitSnapshotLocked("")
			}
			return Response{OK: true, Mode: m.mode}
		}

		// Even the same TSF helper window can now be editing a different document.
		m.pendingCommit = ""
		m.clearContextLocked()
		switchedHost := req.Hwnd != 0 && req.Hwnd != m.activeHwnd
		if req.Hwnd != 0 {
			m.activeHwnd = req.Hwnd
		}
		if req.App != "" {
			m.activeApp = req.App
		}
		prevMode := m.mode
		prevInProc := m.inProcUI
		hadComp := m.isComposingLocked()
		m.passwordMode = req.Password
		m.inProcUI = req.InProcUI
		if switchedHost {
			m.hasCaret = false
			m.clearCompositionLocked()
			m.lastRune = 0
			m.punct.Reset()
		}
		if m.appAwareMode && req.App != "" {
			if saved, ok := m.appModes[strings.ToLower(req.App)]; ok && (saved == "zh" || saved == "en") {
				m.mode = saved
			}
		}
		if m.mode != prevMode {
			m.lastRune = 0
			m.punct.Reset()
		}
		if req.Password {
			m.clearCompositionLocked()
			m.clearContextLocked()
			m.lastRune = 0
			m.punct.Reset()
		}
		if hadComp || m.mode != prevMode || m.inProcUI != prevInProc {
			m.emitSnapshotLocked("")
		}
		return Response{OK: true, Mode: m.mode}

	case "caret":
		// Ignore stale caret updates from non-active host windows
		if req.Hwnd != 0 && m.activeHwnd != 0 && req.Hwnd != m.activeHwnd {
			return Response{OK: true, Mode: m.mode, ShowPopup: false}
		}
		moved := false
		if req.Rect != nil && (req.Rect.X != 0 || req.Rect.Y != 0 || req.Rect.H != 0) {
			if m.hasCaret && !m.isComposingLocked() &&
				(absDelta(req.Rect.X, m.caret.X) > 40 || absDelta(req.Rect.Y, m.caret.Y) > 10) {
				// Reset smart punctuation and cross-commit context after an idle caret move.
				m.lastRune = 0
				m.punct.Reset()
				m.clearContextLocked()
			}
			if !m.hasCaret ||
				absDelta(req.Rect.X, m.caret.X) > 2 ||
				absDelta(req.Rect.Y, m.caret.Y) > 2 ||
				absDelta(req.Rect.H, m.caret.H) > 2 {
				moved = true
			}
			m.caret = *req.Rect
			m.hasCaret = true
		}
		if moved && m.isComposingLocked() {
			m.emitSnapshotLocked("")
		}
		return Response{OK: true, Mode: m.mode, ShowPopup: m.isComposingLocked()}

	case "reset":
		// Ignore stale reset requests from background/deactivating host windows
		if req.Hwnd != 0 && m.activeHwnd != 0 && req.Hwnd != m.activeHwnd {
			return Response{OK: true, Mode: m.mode}
		}
		hadComp := m.isComposingLocked()
		m.pendingCommit = ""
		m.clearCompositionLocked()
		m.clearContextLocked()
		m.lastRune = 0
		m.punct.Reset()
		if hadComp {
			m.emitSnapshotLocked("")
		}
		return Response{OK: true, Mode: m.mode}

	case "set_mode":
		if req.Mode == "zh" || req.Mode == "en" {
			m.mode = req.Mode
			if m.appAwareMode && m.activeApp != "" {
				m.appModes[strings.ToLower(m.activeApp)] = m.mode
			}
			m.clearCompositionLocked()
			m.clearContextLocked()
			m.lastRune = 0
			m.punct.Reset()
			badge := "中"
			if m.mode == "en" {
				badge = "En"
			}
			m.emitSnapshotLocked(badge)
		}
		return Response{OK: true, Mode: m.mode}

	case "state":
		return m.buildResponseLocked(false, "", "")

	case "toggle_mode":
		commit, badge := m.toggleModeLocked()
		return m.buildResponseLocked(commit != "", commit, badge)

	case "poll_commit":
		commit := m.pendingCommit
		m.pendingCommit = ""
		return m.buildResponseLocked(true, commit, "")

	case "select":
		idx := m.page*m.pageSize + req.Slot
		var commit string
		if idx >= 0 && idx < len(m.cands) {
			commit = m.commitIndexLocked(idx, engine.ExplicitChoice)
		}
		// Host/UI slot clicks are a hard boundary for cross-commit context.
		m.clearContextLocked()
		m.emitSnapshotLocked("")
		return m.buildResponseLocked(true, commit, "")

	case "page":
		if req.Delta != 0 {
			step := 1
			if req.Delta < 0 {
				step = -1
			}
			n := req.Delta
			if n < 0 {
				n = -n
			}
			for i := 0; i < n; i++ {
				if step > 0 && m.page+1 < m.totalPagesLocked() {
					m.page++
					m.highlight = 0
				} else if step < 0 && m.page > 0 {
					m.page--
					m.highlight = 0
				} else {
					break
				}
			}
		}
		m.emitSnapshotLocked("")
		return m.buildResponseLocked(true, "", "")

	case "test_key", "key":
		// Implicitly claim focus if a host window starts typing before its OnSetFocus arrived
		if req.Hwnd != 0 && req.Hwnd != m.activeHwnd {
			m.pendingCommit = ""
			m.activeHwnd = req.Hwnd
			m.hasCaret = false
			m.passwordMode = false
			m.inProcUI = req.InProcUI
			m.clearCompositionLocked()
			m.clearContextLocked()
			if req.App != "" {
				m.activeApp = req.App
				if m.appAwareMode {
					if saved, ok := m.appModes[strings.ToLower(req.App)]; ok && (saved == "zh" || saved == "en") {
						m.mode = saved
					}
				}
			}
		} else {
			if req.App != "" {
				m.activeApp = req.App
			}
			if req.InProcUI != m.inProcUI && req.Hwnd != 0 {
				m.inProcUI = req.InProcUI
				if m.inProcUI {
					m.emitSnapshotLocked("")
				}
			}
		}
		if req.Rect != nil && (req.Rect.X != 0 || req.Rect.Y != 0 || req.Rect.H != 0) {
			m.caret = *req.Rect
			m.hasCaret = true
		}
		dryRun := req.Op == "test_key"
		resp := m.handleKeyLocked(req, dryRun)
		if !dryRun && !m.passwordMode && req.Hwnd == m.activeHwnd && m.pendingCommit != "" {
			// Synchronously deliver any mouse-click commit ahead of this keystroke so text order
			// can never invert under fast "click candidate -> keep typing" sequences.
			resp.Commit = m.pendingCommit + resp.Commit
			m.pendingCommit = ""
			// If the key itself would otherwise pass straight through to the host while idle
			// (e.g. English mode or uppercase one-shot), consume it and fold it into the same
			// synchronous commit so the edit ordering is guaranteed.
			if !resp.Eat && !m.isComposingLocked() && len(req.Char) == 1 &&
				req.Char[0] >= 32 && req.Char[0] < 127 {
				resp.Eat = true
				resp.Commit += req.Char
			}
		}
		return resp

	default:
		return Response{OK: false, Error: "unknown op: " + req.Op}
	}
}

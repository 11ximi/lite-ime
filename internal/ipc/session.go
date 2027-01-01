package ipc

import (
	"strings"
	"sync"
	"time"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/shuangpin"
	"github.com/11ximi/lite-ime/internal/userdict"
)

// Manager implements the complete stateful Windows IME composition state machine.
// It is driven by the C++ TSF shim over Named Pipe and pushes UI snapshots to the MyGo candidate window.
type Manager struct {
	mu    sync.Mutex
	eng   *engine.Engine
	sess  *engine.Session
	ud    *userdict.Store
	punct engine.PunctState

	mode            string // "zh" or "en"
	englishPunct    bool   // true -> half-width ASCII punct even in zh mode (toggled by Ctrl+.)
	commaPeriodPage bool   // true -> ',' and '.' page candidates while composing
	ctrlSpaceToggle bool   // true -> Ctrl+Space toggles zh/en
	appAwareMode    bool   // true -> remember zh/en per host app
	appModes        map[string]string
	passwordMode    bool
	inProcUI        bool
	pageSize        int
	vertical        bool
	fontPx          int
	theme           string

	preedit     string
	cands       []engine.Candidate
	page        int
	highlight   int // 0..pageSize-1 within current page
	lastRune    rune
	lastLatency float64

	// Limited cross-commit context: last two model words of the current typing
	// stream, cleared at every hard boundary and after contextTTL.
	contextWords []uint32
	contextStamp time.Time

	// Async debounced userdict persistence (never block Space-bar commit on disk I/O)
	udSaveTimer *time.Timer
	udRetries   int

	// Track multi-part commits within one composition for self-word learning (自造词) & Backspace undo
	partialTexts      []string
	partialRawPinyins []string
	partialPinyins    []string
	partialWords      [][]string
	partialWordIDs    [][]uint32

	// Active host window info for mouse-click commits
	activeHwnd    uint64
	activeApp     string
	caret         Rect
	hasCaret      bool
	pendingCommit string // owned by activeHwnd until focus changes
	lastRequestID string
	lastOp        string
	lastHwnd      uint64
	lastReply     Response

	// Windows verifies the keyboard's foreground thread before accepting
	// a focus change from a Shift tap or routing asynchronous dictation.
	isForeground func(uint64) bool

	// Hooks wired by the desktop shell
	OnSnapshot   func(UISnapshot)
	OnNotifyHost func(hwnd uint64)
}

func NewManager(eng *engine.Engine, ud *userdict.Store) *Manager {
	var sess *engine.Session
	if eng != nil {
		sess = eng.NewSession()
	}
	return &Manager{
		eng:             eng,
		sess:            sess,
		ud:              ud,
		mode:            "zh",
		commaPeriodPage: true,
		ctrlSpaceToggle: true,
		appAwareMode:    true,
		appModes:        make(map[string]string),
		pageSize:        5,
		fontPx:          15,
		theme:           "system",
	}
}

// SetBehaviorOptions updates typing ergonomics preferences at runtime.
func (m *Manager) SetBehaviorOptions(commaPeriodPage, englishPunct, ctrlSpaceToggle, appAwareMode bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.commaPeriodPage = commaPeriodPage
	m.englishPunct = englishPunct
	m.ctrlSpaceToggle = ctrlSpaceToggle
	m.appAwareMode = appAwareMode
}

// ToggleEnglishPunct flips half-width vs full-width punctuation in Chinese mode.
func (m *Manager) ToggleEnglishPunct() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.englishPunct = !m.englishPunct
	badge := "。，"
	if m.englishPunct {
		badge = ".,"
	}
	m.emitSnapshotLocked(badge)
	m.notifyHostLocked()
	return m.englishPunct
}

// notifyHostLocked wakes the active TSF helper window so it pulls the latest daemon state.
func (m *Manager) notifyHostLocked() {
	if m.activeHwnd != 0 && m.OnNotifyHost != nil {
		hwnd := m.activeHwnd
		go m.OnNotifyHost(hwnd)
	}
}

// SetEngine attaches or hot-swaps the decoding engine (safe when starting without a model).
func (m *Manager) SetEngine(eng *engine.Engine) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eng = eng
	if eng != nil {
		m.sess = eng.NewSession()
	} else {
		m.sess = nil
	}
	m.clearCompositionLocked()
	m.clearContextLocked()
	m.emitSnapshotLocked("")
}

// PreviewPinyin sets the full raw pinyin sequence in one atomic step and emits a single snapshot.
func (m *Manager) PreviewPinyin(raw string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearCompositionLocked()
	if m.eng == nil {
		m.emitSnapshotLocked("")
		return
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= 'A' && c <= 'Z' {
			c = c + ('a' - 'A')
		}
		if (c >= 'a' && c <= 'z') || c == '\'' || (c == ';' && m.eng.Options().Scheme == shuangpin.SchemeMS) {
			b.WriteByte(c)
		}
	}
	m.preedit = b.String()
	if m.preedit != "" {
		m.recomputeLocked()
	}
	m.emitSnapshotLocked("")
}

// SetPageSize updates candidates per page (clamped 5..9).
func (m *Manager) SetPageSize(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n < 5 {
		n = 5
	}
	if n > 9 {
		n = 9
	}
	m.pageSize = n
	m.page = 0
	m.highlight = 0
	m.emitSnapshotLocked("")
}

// SetVertical toggles vertical vs horizontal candidate bar layout (also affects Up/Down vs Left/Right navigation).
func (m *Manager) SetVertical(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vertical = v
}

// SetPopupAppearance updates font size and theme preferences mirrored to in-process high-ZBID candidate popups.
func (m *Manager) SetPopupAppearance(fontPx int, theme string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if fontPx > 0 {
		m.fontPx = fontPx
	}
	if theme != "" {
		m.theme = theme
	}
}

// SetMode explicitly sets "zh" or "en" (from tray/settings UI) and syncs the active host.
func (m *Manager) SetMode(mode string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mode != "zh" && mode != "en" {
		return
	}
	m.mode = mode
	m.clearContextLocked()
	if m.appAwareMode && m.activeApp != "" {
		m.appModes[strings.ToLower(m.activeApp)] = mode
	}
	m.clearCompositionLocked()
	m.lastRune = 0
	m.punct.Reset()
	badge := "中"
	if mode == "en" {
		badge = "En"
	}
	m.emitSnapshotLocked(badge)
	m.notifyHostLocked()
}

// SetEngineScheme updates the active engine's shuangpin scheme under the manager lock.
func (m *Manager) SetEngineScheme(name shuangpin.SchemeName) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.eng == nil {
		return nil
	}
	if err := m.eng.SetScheme(name); err != nil {
		return err
	}
	m.resetCacheLocked()
	return nil
}

// SetEngineFuzzy updates the active engine's fuzzy pinyin config under the manager lock.
func (m *Manager) SetEngineFuzzy(cfg pinyin.FuzzyConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.eng == nil {
		return
	}
	m.eng.SetFuzzy(cfg)
	m.resetCacheLocked()
}

func (m *Manager) resetCacheLocked() {
	m.clearContextLocked()
	if m.sess != nil {
		m.sess.Reset()
	}
	if m.preedit != "" && m.eng != nil {
		m.recomputeLocked()
		m.emitSnapshotLocked("")
	}
}

// ResetCache clears decoder caches after settings (scheme/fuzzy/userdict) change.
func (m *Manager) ResetCache() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetCacheLocked()
}

// SelectCandidate is called by the MyGo candidate window when the user clicks candidate slot (0..pageSize-1).
// Returns (committedText, routedToHost). When a TSF host is active, committedText is queued for poll_commit
// and the host HWND is woken; when testing in Sandbox (no host HWND), committedText is returned directly.
func (m *Manager) SelectCandidate(slot int) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := m.page*m.pageSize + slot
	if idx < 0 || idx >= len(m.cands) {
		return "", false
	}
	commit := m.commitIndexLocked(idx, engine.ExplicitChoice)
	// Candidate-window mouse selection is a deliberate break in the typing
	// stream; do not carry context across it.
	m.clearContextLocked()
	routed := false
	if m.activeHwnd != 0 {
		if commit != "" {
			m.pendingCommit += commit
			routed = true
		}
		// Notify even for partial selections (commit == "") so the host inline preedit refreshes.
		m.notifyHostLocked()
	}
	m.emitSnapshotLocked("")
	return commit, routed
}

// ActiveHost reports the TSF host window and app name currently tracked for commits.
func (m *Manager) ActiveHost() (hwnd uint64, app string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeHwnd, m.activeApp
}

// CommitExternal queues text produced outside the pinyin pipeline (e.g. a voice
// transcript) for the active TSF host and wakes it to pull the commit. It drops
// any in-progress composition and decodes context first, like a mouse selection.
// Returns false when nothing was queued (empty text, no focused host, or a
// password field where commits are suppressed).
func (m *Manager) CommitExternal(text string) bool {
	if text == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeHwnd == 0 || m.passwordMode || (m.isForeground != nil && !m.isForeground(m.activeHwnd)) {
		return false
	}
	m.clearCompositionLocked()
	m.clearContextLocked()
	m.pendingCommit += text
	m.notifyHostLocked()
	m.emitSnapshotLocked("")
	return true
}

// NextPage / PrevPage are called by mouse scroll or page buttons on the MyGo candidate window.
func (m *Manager) NextPage() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.page+1 < m.totalPagesLocked() {
		m.page++
		m.highlight = 0
		m.emitSnapshotLocked("")
	}
}

func (m *Manager) PrevPage() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.page > 0 {
		m.page--
		m.highlight = 0
		m.emitSnapshotLocked("")
	}
}

func absDelta(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

// toggleModeLocked flips zh/en mode (shared by the toggle_mode op and Ctrl+Space).
// It returns any raw composition text to commit and the new mode badge.
func (m *Manager) toggleModeLocked() (commit string, badge string) {
	commit = m.rawCommitTextLocked()
	m.clearCompositionLocked()
	m.clearContextLocked()
	m.lastRune = 0
	m.punct.Reset()
	if m.mode == "zh" {
		m.mode = "en"
		badge = "En"
	} else {
		m.mode = "zh"
		badge = "中"
	}
	if m.appAwareMode && m.activeApp != "" {
		m.appModes[strings.ToLower(m.activeApp)] = m.mode
	}
	m.emitSnapshotLocked(badge)
	return commit, badge
}

func (m *Manager) recomputeLocked() {
	if m.sess == nil {
		m.cands = nil
		m.page = 0
		m.highlight = 0
		return
	}
	ts := time.Now()
	m.cands = m.sess.UpdateWithContext(m.preedit, m.partialWordIDs, m.currentContextLocked())
	m.lastLatency = float64(time.Since(ts).Microseconds()) / 1000.0
	m.page = 0
	m.highlight = 0
}

func (m *Manager) totalPagesLocked() int {
	if len(m.cands) == 0 {
		return 0
	}
	return (len(m.cands) + m.pageSize - 1) / m.pageSize
}

func (m *Manager) pageLenLocked() int {
	start := m.page * m.pageSize
	if start >= len(m.cands) {
		return 0
	}
	end := start + m.pageSize
	if end > len(m.cands) {
		end = len(m.cands)
	}
	return end - start
}

func (m *Manager) displayPreeditLocked() string {
	prefix := strings.Join(m.partialTexts, "")
	if m.preedit == "" {
		return prefix
	}
	disp := m.preedit
	if m.eng != nil {
		disp = strings.Join(m.eng.SplitDisplay(m.preedit), " ")
	}
	if prefix == "" {
		return disp
	}
	return prefix + " " + disp
}

func (m *Manager) currentPageStringsLocked() ([]string, []bool) {
	start := m.page * m.pageSize
	if start >= len(m.cands) {
		return nil, nil
	}
	end := start + m.pageSize
	if end > len(m.cands) {
		end = len(m.cands)
	}
	out := make([]string, 0, end-start)
	fromUser := make([]bool, 0, end-start)
	for i := start; i < end; i++ {
		out = append(out, m.cands[i].Text)
		fromUser = append(fromUser, m.cands[i].FromUser)
	}
	return out, fromUser
}

func (m *Manager) allCandidateStringsLocked() []string {
	if len(m.cands) == 0 {
		return nil
	}
	out := make([]string, len(m.cands))
	for i := range m.cands {
		out[i] = m.cands[i].Text
	}
	return out
}

func (m *Manager) buildResponseLocked(eat bool, commit string, badge string) Response {
	cands, _ := m.currentPageStringsLocked()
	return Response{
		OK:            true,
		Eat:           eat,
		Preedit:       m.displayPreeditLocked(),
		Commit:        commit,
		Candidates:    cands,
		AllCandidates: m.allCandidateStringsLocked(),
		PageSize:      m.pageSize,
		Page:          m.page,
		TotalPages:    m.totalPagesLocked(),
		Highlight:     m.highlight,
		Mode:          m.mode,
		ShowPopup:     m.isComposingLocked(),
		ModeBadge:     badge,
		Vertical:      m.vertical,
		FontPx:        m.fontPx,
		Theme:         m.theme,
	}
}

func (m *Manager) emitSnapshotLocked(badge string) {
	if m.OnSnapshot == nil {
		return
	}
	cands, fromUser := m.currentPageStringsLocked()
	visible := m.isComposingLocked()
	outBadge := badge
	if m.inProcUI {
		// Suppress LiteIME.exe desktop-band popup while high-ZBID host (e.g. SearchHost.exe) renders in-process.
		visible = false
		outBadge = ""
	}
	snap := UISnapshot{
		Visible:      visible,
		Preedit:      m.displayPreeditLocked(),
		Candidates:   cands,
		FromUser:     fromUser,
		Page:         m.page,
		TotalPages:   m.totalPagesLocked(),
		Highlight:    m.highlight,
		Mode:         m.mode,
		EnglishPunct: m.englishPunct,
		ModeBadge:    outBadge,
		Caret:        m.caret,
		HasCaret:     m.hasCaret,
		HostApp:      m.activeApp,
		LatencyMs:    m.lastLatency,
	}
	m.OnSnapshot(snap)
}

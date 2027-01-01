package ipc

// Modifier bitmask shared between the C++ TSF shim and the Go engine daemon.
const (
	ModShift uint32 = 1 << 0
	ModCtrl  uint32 = 1 << 1
	ModAlt   uint32 = 1 << 2
	ModWin   uint32 = 1 << 3
)

// Common Windows Virtual-Key codes used across the IPC protocol (matches Win32 VK_*).
const (
	VKBack      uint32 = 0x08
	VKTab       uint32 = 0x09
	VKReturn    uint32 = 0x0D
	VKShift     uint32 = 0x10
	VKControl   uint32 = 0x11
	VKMenu      uint32 = 0x12
	VKEscape    uint32 = 0x1B
	VKSpace     uint32 = 0x20
	VKPrior     uint32 = 0x21 // PageUp
	VKNext      uint32 = 0x22 // PageDown
	VKEnd       uint32 = 0x23
	VKHome      uint32 = 0x24
	VKLeft      uint32 = 0x25
	VKUp        uint32 = 0x26
	VKRight     uint32 = 0x27
	VKDown      uint32 = 0x28
	VKInsert    uint32 = 0x2D
	VKDelete    uint32 = 0x2E
	VKLShift    uint32 = 0xA0
	VKRShift    uint32 = 0xA1
	VKOemPlus   uint32 = 0xBB // '=' / '+'
	VKOemComma  uint32 = 0xBC // ',' / '<'
	VKOemMinus  uint32 = 0xBD // '-' / '_'
	VKOemPeriod uint32 = 0xBE // '.' / '>'
)

// Rect is a screen-space rectangle [X, Y, Width, Height] in physical pixels along with its monitor DPI.
type Rect struct {
	X   int `json:"x"`
	Y   int `json:"y"`
	W   int `json:"w"`
	H   int `json:"h"`
	DPI int `json:"dpi,omitempty"`
}

// Request is one NDJSON line sent from the C++ TSF shim (or simulator) to the Go daemon.
type Request struct {
	RequestID string `json:"request_id,omitempty"` // unique per logical operation, including reconnects
	Retry     bool   `json:"retry,omitempty"`      // response lost after a completed write
	Op        string `json:"op"`                   // "ping" | "test_key" | "key" | "caret" | "focus" | "poll_commit" | "reset" | "set_mode" | "toggle_mode" | "select" | "page"
	VK        uint32 `json:"vk,omitempty"`         // Win32 virtual-key code
	Char      string `json:"ch,omitempty"`         // Translated printable ASCII char if any (e.g. "a", ".", "'", ",")
	Mods      uint32 `json:"mods,omitempty"`       // Modifier bitmask (ModShift|ModCtrl|ModAlt|ModWin)
	Down      bool   `json:"down,omitempty"`       // true for KeyDown, false for KeyUp
	Rect      *Rect  `json:"rect,omitempty"`       // Caret bounding rectangle from ITfContextView::GetTextExt
	Active    bool   `json:"active,omitempty"`     // Focus gained, or toggle_mode from a physical Shift tap
	Password  bool   `json:"password,omitempty"`   // For "focus": whether target control is a password/secure input
	InProcUI  bool   `json:"inproc_ui,omitempty"`  // True when TSF renders candidate bar in-process (high-ZBID hosts like SearchHost.exe)
	App       string `json:"app,omitempty"`        // Host process name (e.g. "notepad.exe", "Code.exe")
	Hwnd      uint64 `json:"hwnd,omitempty"`       // TSF helper message window HWND for mouse-click commit wakeup
	Mode      string `json:"mode,omitempty"`       // For "set_mode": "zh" or "en"
	Slot      int    `json:"slot,omitempty"`       // For "select": 0-based slot index on current page
	Delta     int    `json:"delta,omitempty"`      // For "page": -1 prev page, +1 next page
}

// Response is one NDJSON line returned synchronously from the Go daemon to the C++ TSF shim.
type Response struct {
	OK            bool     `json:"ok"`
	Eat           bool     `json:"eat"`                      // Whether TSF should swallow the keystroke
	Preedit       string   `json:"preedit,omitempty"`        // Inline composition text to render in host
	Commit        string   `json:"commit,omitempty"`         // Finalized text to commit into host document
	Candidates    []string `json:"candidates,omitempty"`     // Current page candidates (for diagnostics / in-proc UI)
	AllCandidates []string `json:"all_candidates,omitempty"` // Full candidate list for ITfCandidateListUIElement
	PageSize      int      `json:"page_size,omitempty"`      // Candidates per page
	Page          int      `json:"page,omitempty"`
	TotalPages    int      `json:"total_pages,omitempty"`
	Highlight     int      `json:"highlight,omitempty"`
	Mode          string   `json:"mode,omitempty"`       // "zh" or "en"
	ShowPopup     bool     `json:"show_popup,omitempty"` // Whether candidate window should be visible
	ModeBadge     string   `json:"mode_badge,omitempty"` // Transient badge ("中" or "En") on mode switch
	Vertical      bool     `json:"vertical,omitempty"`   // User preference: vertical candidate layout
	FontPx        int      `json:"font_px,omitempty"`    // User preference: candidate font size in logical px
	Theme         string   `json:"theme,omitempty"`      // User preference: "system" | "light" | "dark"
	Error         string   `json:"error,omitempty"`
}

// UISnapshot is pushed from the IPC Manager to the MyGo desktop UI on every state change.
type UISnapshot struct {
	Visible      bool
	Preedit      string
	Candidates   []string
	FromUser     []bool
	Page         int
	TotalPages   int
	Highlight    int
	Mode         string // "zh" or "en"
	EnglishPunct bool   // true when half-width punctuation is active in Chinese mode
	ModeBadge    string // transient "中" / "En" / "。，" / ".,"
	Caret        Rect
	HasCaret     bool
	HostApp      string
	LatencyMs    float64
}

package desktop

import "github.com/11ximi/lite-ui/icons"

// micIcon is the 24x24 stroke microphone glyph used by the voice-input entries.
const micIcon = `<rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5 11a7 7 0 0 0 14 0M12 18v3"/>`

func init() {
	icons.Register("mic", micIcon)
}

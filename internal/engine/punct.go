package engine

import "unicode"

// PunctState tracks paired quote toggles and smart half-width context (e.g. "3.14", "12:30", URLs).
type PunctState struct {
	doubleOpen bool
	singleOpen bool
}

// ConvertPunct maps an ASCII punctuation byte into smart Chinese/English punctuation
// based on the previously committed rune (prevRune) and whether Chinese mode is active.
func (p *PunctState) ConvertPunct(b byte, prevRune rune, chineseMode bool) string {
	if !chineseMode {
		return string(b)
	}

	// Smart half-width after digits: "3.14", "12:30", "1,000"
	if unicode.IsDigit(prevRune) {
		switch b {
		case '.', ':', ',':
			return string(b)
		}
	}
	// Smart half-width after ASCII letters (e.g., "www.google.com", "foo_bar", "a/b", "name@domain")
	if (prevRune >= 'a' && prevRune <= 'z') || (prevRune >= 'A' && prevRune <= 'Z') {
		switch b {
		case '.', ':', '/', '_', '@', '-':
			return string(b)
		}
	}

	switch b {
	case ',':
		return "，"
	case '.':
		return "。"
	case '?':
		return "？"
	case '!':
		return "！"
	case ':':
		return "："
	case ';':
		return "；"
	case '(':
		return "（"
	case ')':
		return "）"
	case '[':
		return "【"
	case ']':
		return "】"
	case '<':
		return "《"
	case '>':
		return "》"
	case '\\':
		return "、"
	case '^':
		return "……"
	case '_':
		return "——"
	case '$':
		return "￥"
	case '~':
		return "～"
	case '"':
		p.doubleOpen = !p.doubleOpen
		if p.doubleOpen {
			return "“"
		}
		return "”"
	case '\'':
		p.singleOpen = !p.singleOpen
		if p.singleOpen {
			return "‘"
		}
		return "’"
	default:
		return string(b)
	}
}

// Reset clears quote pairing state (e.g. on Esc / new context).
func (p *PunctState) Reset() {
	p.doubleOpen = false
	p.singleOpen = false
}

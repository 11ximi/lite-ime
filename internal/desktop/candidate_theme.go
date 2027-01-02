package desktop

import (
	s "github.com/egoist/mygo/style"

	"github.com/11ximi/lite-ime/internal/settings"
)

// candidateColor is a theme-independent RGBA colour shared by the native
// Windows popup renderer, the MyGo fallback view and the settings preview.
type candidateColor struct {
	R, G, B, A uint8
}

func (c candidateColor) styleColor() s.Color {
	return s.RGBA(c.R, c.G, c.B, float32(c.A)/255)
}

// candidatePalette is one resolved light/dark palette for a candidate theme.
type candidatePalette struct {
	CardBg     candidateColor
	Border     candidateColor
	Text       candidateColor
	TextActive candidateColor
	TextMuted  candidateColor
	ActiveBg   candidateColor
	HoverBg    candidateColor
	AccentBar  candidateColor
	BadgeText  candidateColor
}

// candidateThemeSpec is a complete candidate window style: colours for both
// appearances plus geometry shared by every renderer. Adding a new style means
// adding one entry to candidateThemes() and its id to settings normalization.
type candidateThemeSpec struct {
	ID          string
	Label       string // i18n source key
	Description string // i18n source key

	// Geometry in DIPs, consumed by popup_windows.go, CandidateView and the
	// settings preview so all three stay in sync.
	Margin       float64
	Radius       float64
	PillRadius   float64
	ShadowBlur   float64
	PadX         float64
	PadY         float64
	ItemPadL     float64
	ItemPadR     float64
	ItemPadY     float64
	ItemGap      float64
	NumGap       float64
	NumberSuffix string // text after the candidate number, e.g. "." for classic
	AccentBar    bool

	Light candidatePalette
	Dark  candidatePalette
}

func (t candidateThemeSpec) palette(dark bool) candidatePalette {
	if dark {
		return t.Dark
	}
	return t.Light
}

// candidateThemes is the ordered style list shown in Settings. Default first.
func candidateThemes() []candidateThemeSpec {
	return []candidateThemeSpec{
		{
			ID:           settings.CandidateThemeDefault,
			Label:        "Fresh",
			Description:  "Inspired by WeChat Input Method: a vivid green selection pill, compact spacing and crisp white text.",
			Margin:       7,
			Radius:       11,
			PillRadius:   6,
			ShadowBlur:   10,
			PadX:         6,
			PadY:         5,
			ItemPadL:     9,
			ItemPadR:     10,
			ItemPadY:     5,
			ItemGap:      2,
			NumGap:       4,
			NumberSuffix: "",
			Light: candidatePalette{
				CardBg:     candidateColor{255, 255, 255, 255},
				Border:     candidateColor{229, 230, 232, 255},
				Text:       candidateColor{31, 35, 40, 255},
				TextActive: candidateColor{255, 255, 255, 255},
				TextMuted:  candidateColor{138, 144, 153, 255},
				ActiveBg:   candidateColor{0, 157, 104, 255},
				HoverBg:    candidateColor{242, 244, 243, 255},
				AccentBar:  candidateColor{0, 168, 111, 255},
				BadgeText:  candidateColor{0, 135, 90, 255},
			},
			Dark: candidatePalette{
				CardBg:     candidateColor{31, 32, 34, 255},
				Border:     candidateColor{51, 53, 56, 255},
				Text:       candidateColor{231, 233, 236, 255},
				TextActive: candidateColor{255, 255, 255, 255},
				TextMuted:  candidateColor{155, 159, 166, 255},
				ActiveBg:   candidateColor{0, 168, 111, 255},
				HoverBg:    candidateColor{43, 45, 48, 255},
				AccentBar:  candidateColor{0, 168, 111, 255},
				BadgeText:  candidateColor{85, 214, 160, 255},
			},
		},
		{
			ID:           settings.CandidateThemeClassic,
			Label:        "Classic",
			Description:  "Lite IME's original blue-accent card with a slim indicator bar.",
			Margin:       7,
			Radius:       9,
			PillRadius:   6,
			ShadowBlur:   7,
			PadX:         6,
			PadY:         5,
			ItemPadL:     10,
			ItemPadR:     9,
			ItemPadY:     4,
			ItemGap:      2,
			NumGap:       4,
			NumberSuffix: ".",
			AccentBar:    true,
			Light: candidatePalette{
				CardBg:     candidateColor{255, 255, 255, 255},
				Border:     candidateColor{220, 225, 234, 255},
				Text:       candidateColor{28, 32, 38, 255},
				TextActive: candidateColor{16, 20, 26, 255},
				TextMuted:  candidateColor{122, 130, 144, 255},
				ActiveBg:   candidateColor{236, 242, 250, 255},
				HoverBg:    candidateColor{243, 246, 251, 255},
				AccentBar:  candidateColor{0, 114, 235, 255},
				BadgeText:  candidateColor{0, 114, 235, 255},
			},
			Dark: candidatePalette{
				CardBg:     candidateColor{34, 36, 40, 255},
				Border:     candidateColor{58, 62, 70, 255},
				Text:       candidateColor{232, 236, 242, 255},
				TextActive: candidateColor{255, 255, 255, 255},
				TextMuted:  candidateColor{164, 172, 184, 255},
				ActiveBg:   candidateColor{50, 54, 62, 255},
				HoverBg:    candidateColor{44, 48, 56, 255},
				AccentBar:  candidateColor{76, 194, 255, 255},
				BadgeText:  candidateColor{76, 194, 255, 255},
			},
		},
		{
			ID:           settings.CandidateThemeMono,
			Label:        "Mono",
			Description:  "A quiet, accent-free monochrome card that keeps attention on the words.",
			Margin:       7,
			Radius:       11,
			PillRadius:   7,
			ShadowBlur:   8,
			PadX:         6,
			PadY:         5,
			ItemPadL:     9,
			ItemPadR:     9,
			ItemPadY:     5,
			ItemGap:      2,
			NumGap:       4,
			NumberSuffix: ".",
			Light: candidatePalette{
				CardBg:     candidateColor{251, 251, 250, 255},
				Border:     candidateColor{224, 223, 219, 255},
				Text:       candidateColor{38, 37, 34, 255},
				TextActive: candidateColor{17, 17, 17, 255},
				TextMuted:  candidateColor{150, 148, 141, 255},
				ActiveBg:   candidateColor{239, 238, 234, 255},
				HoverBg:    candidateColor{244, 243, 240, 255},
				AccentBar:  candidateColor{38, 37, 34, 255},
				BadgeText:  candidateColor{38, 37, 34, 255},
			},
			Dark: candidatePalette{
				CardBg:     candidateColor{36, 36, 35, 255},
				Border:     candidateColor{69, 68, 63, 255},
				Text:       candidateColor{220, 218, 211, 255},
				TextActive: candidateColor{255, 255, 255, 255},
				TextMuted:  candidateColor{157, 154, 145, 255},
				ActiveBg:   candidateColor{55, 54, 50, 255},
				HoverBg:    candidateColor{47, 46, 44, 255},
				AccentBar:  candidateColor{220, 218, 211, 255},
				BadgeText:  candidateColor{220, 218, 211, 255},
			},
		},
	}
}

// candidateThemeFor normalizes an unknown id to the default theme.
func candidateThemeFor(id string) candidateThemeSpec {
	themes := candidateThemes()
	for _, th := range themes {
		if th.ID == id {
			return th
		}
	}
	return themes[0]
}

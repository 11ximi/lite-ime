package desktop

import (
	"github.com/11ximi/lite-ui/icons"
	"github.com/11ximi/lite-ui/tokens"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// VoiceToastView renders the floating voice input status pill shown at the
// bottom-center of the screen while dictating (listening / recognizing /
// done / error).
func VoiceToastView(st *State) {
	ui.Dynamic(func() {
		voiceToastBody(st)
	})
}

func voiceToastBody(st *State) {
	text := st.VoiceToastText.Get()
	if text == "" {
		return
	}
	dark := st.SystemDark != nil && st.SystemDark()
	d := st.Tokens(dark)

	kind := st.VoiceToastKind.Get()
	fg, iconName := d.Accent, "mic"
	border := tokens.Mix(d.Panel, d.Accent, 0.35)
	switch kind {
	case "busy":
		fg, iconName = d.Text2, "refresh"
		border = d.Line3
	case "done":
		fg, iconName = d.Success, "check"
		border = tokens.Mix(d.Panel, d.Success, 0.35)
	case "error":
		fg, iconName = d.Danger, "alert"
		border = tokens.Mix(d.Panel, d.Danger, 0.4)
	}

	ui.Box().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		ui.Row().Style(
			s.Gap(8), s.Padding(9, 16), s.Align(s.Center),
			s.Radius(tokens.PillRadius), s.Background(d.Panel),
			s.BorderWidth(1), s.BorderColor(border),
			s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: -4, Color: s.RGBA(0, 0, 0, 0.28)}),
			s.MaxWidth(tokens.Scaled(360)),
		).Children(func() {
			if svg := icons.Get(iconName); svg != nil {
				ui.Icon(svg).Style(s.FontSize(tokens.IconSm), s.TextColor(fg), s.NoShrink(true))
			}
			ui.Text(text).Style(
				s.FontSize(tokens.Scaled(tokens.BodySize)), s.FontWeight(500),
				s.TextColor(d.Text), s.SingleLine(true),
			)
		})
	})
}

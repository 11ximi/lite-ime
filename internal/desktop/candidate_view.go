package desktop

import (
	"fmt"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CandidateView mounts the frameless, non-focus-stealing IME candidate popup (horizontal or vertical)
// modeled after WeChat Input Method & Rime Weasel: crisp solid card on a fixed transparent canvas
// with pre-mounted static 9 slots (zero DOM rebuild, zero SwapChain resize flicker).
func CandidateView(st *State) {
	c := ui.Current()
	c.Root().Style(
		s.Background(s.Transparent),
		s.Align(s.Start),
		s.Justify(s.Start),
		s.Padding(4),
	)

	// Render nothing when completely idle so the transparent buffer stays blank (zero stale frame flash).
	ui.Show(func() bool {
		return st.Preedit.Get() != "" || st.ModeBadge.Get() != ""
	}, func() {
		ui.Show(func() bool {
			return st.Preedit.Get() == "" && st.ModeBadge.Get() != ""
		}, func() {
			// Compact floating "中" / "En" / "。，" / ".," indicator pill
			ui.Box().Key("mode-badge-box").Style(
				s.Width(s.Auto),
				s.Padding(6, 12),
				s.Radius(10),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Shadow(s.BoxShadow{X: 0, Y: 3, Blur: 10, Spread: -2, Color: s.RGBA(0, 0, 0, 0.22)}),
			).Children(func() {
				ui.Text(st.ModeBadge).Style(
					s.FontSize(14),
					s.FontWeight(s.Semibold),
					s.TextColor(s.Palette.Accent),
				)
			})
		}, func() {
			// Compact single-row Weasel/Win11-style candidate card (inline preedit lives in the host input box)
			ui.Column().Key("cand-card").Style(
				s.Width(s.Auto),
				s.Padding(5, 6),
				s.Gap(2),
				s.Radius(9),
				s.Background(s.Palette.Surface),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: -3, Color: s.RGBA(0, 0, 0, 0.24)}),
			).Children(func() {
				// Candidate items only: horizontal single row OR compact vertical column
				ui.Show(func() bool { return st.LayoutIdx.Get() == 1 }, func() {
					ui.Column().Key("cand-vert").Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						renderStaticCandidateSlots(st, true)
						renderMinimalPager(st, true)
					})
				}, func() {
					ui.Row().Key("cand-horiz").Style(s.Width(s.Auto), s.Gap(2), s.Align(s.Center)).Children(func() {
						renderStaticCandidateSlots(st, false)
						renderMinimalPager(st, false)
					})
				})
			})
		})
	}, nil)
}

func renderMinimalPager(st *State, vertical bool) {
	ui.Show(func() bool { return st.TotalPages.Get() > 1 }, func() {
		rowStyle := s.Of(s.Gap(2), s.Align(s.Center), s.NoShrink(true), s.Padding(0, 0, 0, 4))
		if vertical {
			rowStyle = s.Of(s.Gap(2), s.Align(s.Center), s.NoShrink(true), s.Width(s.Fill), s.Justify(s.End), s.Padding(2, 0, 0, 0))
		}
		ui.Row().Key("pager").Style(rowStyle).Children(func() {
			ui.Box().Key("page-prev").Style(
				s.Padding(2, 5),
				s.Radius(5),
				s.NoShrink(true),
				s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
			).OnClick(func() {
				if st.OnPrevPage != nil {
					st.OnPrevPage()
				}
			}).Children(func() {
				ui.Text("‹").Style(
					s.FontSize(13),
					s.TextColor(func() s.Color {
						if st.Page.Get() > 0 {
							return s.Palette.TextMuted
						}
						return s.Palette.TextMuted.Alpha(0.30)
					}),
				)
			})
			ui.Box().Key("page-next").Style(
				s.Padding(2, 5),
				s.Radius(5),
				s.NoShrink(true),
				s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
			).OnClick(func() {
				if st.OnNextPage != nil {
					st.OnNextPage()
				}
			}).Children(func() {
				ui.Text("›").Style(
					s.FontSize(13),
					s.TextColor(func() s.Color {
						if st.Page.Get()+1 < st.TotalPages.Get() {
							return s.Palette.TextMuted
						}
						return s.Palette.TextMuted.Alpha(0.30)
					}),
				)
			})
		})
	}, nil)
}

// renderStaticCandidateSlots mounts 9 reusable candidate slots once so keystrokes only mutate
// text signals in-place — eliminating DOM node teardown/recreation flicker.
func renderStaticCandidateSlots(st *State, vertical bool) {
	white := s.RGB(255, 255, 255)
	whiteMuted := s.RGBA(255, 255, 255, 0.78)

	for i := 0; i < 9; i++ {
		slot := i
		ui.Show(func() bool { return slot < st.SlotCount.Get() }, func() {
			rowStyle := s.Of(
				s.Padding(3, 8),
				s.Gap(5),
				s.Radius(6),
				s.Align(s.Center),
				s.NoShrink(true),
				s.Background(func() s.Color {
					if st.Highlight.Get() == slot {
						return s.Palette.Accent
					}
					return s.Transparent
				}),
				s.Hover(s.Background(s.Palette.Accent.Alpha(0.18))),
				s.Pressed(s.Background(s.Palette.Accent.Alpha(0.85))),
			)
			if vertical {
				rowStyle = s.Of(rowStyle, s.Width(s.Fill))
			}
			ui.Row().Key(fmt.Sprintf("slot-%d", slot)).Style(rowStyle).OnClick(func() {
				if st.OnSelectCandidate != nil {
					st.OnSelectCandidate(slot)
				}
			}).Children(func() {
				ui.Text(fmt.Sprintf("%d", slot+1)).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.NoShrink(true),
					s.TextColor(func() s.Color {
						if st.Highlight.Get() == slot {
							return whiteMuted
						}
						return s.Palette.TextMuted
					}),
				)
				ui.Text(st.SlotTexts[slot]).Style(
					s.FontSize(func() float32 { return CandidateFontPx(st.FontSizeIdx.Get()) }),
					s.FontWeight(func() s.Weight {
						if st.Highlight.Get() == slot {
							return s.Medium
						}
						return s.Regular
					}),
					s.TextColor(func() s.Color {
						if st.Highlight.Get() == slot {
							return white
						}
						return s.Palette.Text
					}),
					s.SingleLine(true),
					s.NoShrink(true),
				)
			})
		}, nil)
	}
}

func estimateTextWidthPx(text string, fontPx float64) int {
	w := 0.0
	for _, r := range text {
		switch {
		case r < 128:
			if unicode.IsUpper(r) {
				w += fontPx * 0.68
			} else {
				w += fontPx * 0.56
			}
		default:
			w += fontPx * 1.05
		}
	}
	return int(w + 0.99)
}

// EstimatePopupSize computes an accurate, clip-free candidate popup window size (in DIPs).
func EstimatePopupSize(snap struct {
	Preedit    string
	Candidates []string
	ModeBadge  string
}, vertical bool, fontIdx int, hasPager bool) (int, int) {
	if snap.Preedit == "" && snap.ModeBadge != "" {
		w := 30 + estimateTextWidthPx(snap.ModeBadge, 14)
		if w < 52 {
			w = 52
		}
		return w, 34
	}
	fontPx := float64(CandidateFontPx(fontIdx))
	preW := 28 + estimateTextWidthPx(snap.Preedit, 13.5)

	if vertical {
		maxItemW := preW
		for _, c := range snap.Candidates {
			iw := 46 + estimateTextWidthPx(c, fontPx)
			if iw > maxItemW {
				maxItemW = iw
			}
		}
		w := maxItemW + 16
		if w < 190 {
			w = 190
		}
		if w > 460 {
			w = 460
		}
		rowH := int(fontPx + 14)
		h := 36 + len(snap.Candidates)*rowH
		if hasPager {
			h += 24
		}
		if h < 76 {
			h = 76
		}
		return w, h
	}

	// Horizontal layout: sum exact per-candidate widths + padding + gaps + pager so items NEVER clip
	totalW := 24
	for i, c := range snap.Candidates {
		if i > 0 {
			totalW += 6 // row gap
		}
		// 16px horizontal padding + 10px number + 6px gap + text width
		totalW += 34 + estimateTextWidthPx(c, fontPx)
	}
	if hasPager {
		totalW += 48
	}
	if preW+16 > totalW {
		totalW = preW + 16
	}
	if totalW < 180 {
		totalW = 180
	}
	if totalW > 980 {
		totalW = 980
	}
	h := int(fontPx + 50)
	if h < 64 {
		h = 64
	}
	return totalW, h
}

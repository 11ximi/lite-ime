package desktop

import (
	"fmt"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CandidateView mounts the frameless, non-focus-stealing MyGo candidate popup
// (used on non-Windows hosts and in previews). Its palette, radii and spacing
// come from the same candidate theme registry as the native Windows popup.
func CandidateView(st *State) {
	c := ui.Current()
	c.Root().Style(
		s.Background(s.Transparent),
		s.Align(s.Start),
		s.Justify(s.Start),
		s.Padding(4),
	)

	type viewKey struct {
		mode  string
		dark  bool
		style string
	}
	ui.DynamicOn(func() viewKey {
		return viewKey{
			mode:  st.ThemeMode.Get(),
			dark:  c.Theme().Dark,
			style: st.CandidateTheme.Get(),
		}
	}, func(k viewKey) {
		spec := candidateThemeFor(k.style)
		pal := spec.palette(resolveCandidateDark(k.mode, k.dark))
		cardBg, border := pal.CardBg.styleColor(), pal.Border.styleColor()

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
					s.Padding(float32(spec.PadY+1), float32(spec.PadX+5)),
					s.Radius(float32(spec.Radius)),
					s.Background(cardBg),
					s.BorderWidth(1),
					s.BorderColor(border),
					s.Shadow(s.BoxShadow{X: 0, Y: 3, Blur: float32(spec.ShadowBlur + 3), Spread: -2, Color: s.RGBA(0, 0, 0, 0.20)}),
				).Children(func() {
					ui.Text(st.ModeBadge).Style(
						s.FontSize(14),
						s.FontWeight(s.Semibold),
						s.TextColor(pal.BadgeText.styleColor()),
					)
				})
			}, func() {
				// Candidate-only floating card (inline preedit lives in the host input box)
				ui.Column().Key("cand-card").Style(
					s.Width(s.Auto),
					s.Padding(float32(spec.PadY), float32(spec.PadX)),
					s.Gap(float32(spec.ItemGap)),
					s.Radius(float32(spec.Radius)),
					s.Background(cardBg),
					s.BorderWidth(1),
					s.BorderColor(border),
					s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: float32(spec.ShadowBlur + 4), Spread: -3, Color: s.RGBA(0, 0, 0, 0.22)}),
				).Children(func() {
					ui.Show(func() bool { return st.LayoutIdx.Get() == 1 }, func() {
						ui.Column().Key("cand-vert").Style(s.Width(s.Fill), s.Gap(float32(spec.ItemGap))).Children(func() {
							renderStaticCandidateSlots(st, true, spec, pal)
							renderMinimalPager(st, true, spec, pal)
						})
					}, func() {
						ui.Row().Key("cand-horiz").Style(s.Width(s.Auto), s.Gap(float32(spec.ItemGap)), s.Align(s.Center)).Children(func() {
							renderStaticCandidateSlots(st, false, spec, pal)
							renderMinimalPager(st, false, spec, pal)
						})
					})
				})
			})
		}, nil)
	})
}

func resolveCandidateDark(mode string, systemDark bool) bool {
	switch mode {
	case "dark":
		return true
	case "light":
		return false
	default:
		return systemDark
	}
}

func renderMinimalPager(st *State, vertical bool, spec candidateThemeSpec, pal candidatePalette) {
	muted := pal.TextMuted.styleColor()
	hover := pal.HoverBg.styleColor()
	ui.Show(func() bool { return st.TotalPages.Get() > 1 }, func() {
		rowStyle := s.Of(s.Gap(2), s.Align(s.Center), s.NoShrink(true), s.Padding(float32(spec.PadY), 0, 0, 4))
		if vertical {
			rowStyle = s.Of(s.Gap(2), s.Align(s.Center), s.NoShrink(true), s.Width(s.Fill), s.Justify(s.End), s.Padding(2, 0, 0, 0))
		}
		ui.Row().Key("pager").Style(rowStyle).Children(func() {
			ui.Box().Key("page-prev").Style(
				s.Padding(2, 5),
				s.Radius(float32(spec.PillRadius)),
				s.NoShrink(true),
				s.Hover(s.Background(hover)),
			).OnClick(func() {
				if st.OnPrevPage != nil {
					st.OnPrevPage()
				}
			}).Children(func() {
				ui.Text("‹").Style(
					s.FontSize(13),
					s.TextColor(func() s.Color {
						if st.Page.Get() > 0 {
							return muted
						}
						return muted.Alpha(0.30)
					}),
				)
			})
			ui.Box().Key("page-next").Style(
				s.Padding(2, 5),
				s.Radius(float32(spec.PillRadius)),
				s.NoShrink(true),
				s.Hover(s.Background(hover)),
			).OnClick(func() {
				if st.OnNextPage != nil {
					st.OnNextPage()
				}
			}).Children(func() {
				ui.Text("›").Style(
					s.FontSize(13),
					s.TextColor(func() s.Color {
						if st.Page.Get()+1 < st.TotalPages.Get() {
							return muted
						}
						return muted.Alpha(0.30)
					}),
				)
			})
		})
	}, nil)
}

// renderStaticCandidateSlots mounts 9 reusable candidate slots once so keystrokes only mutate
// text signals in-place — eliminating DOM node teardown/recreation flicker.
func renderStaticCandidateSlots(st *State, vertical bool, spec candidateThemeSpec, pal candidatePalette) {
	textCol, mutedCol, activeCol := pal.Text.styleColor(), pal.TextMuted.styleColor(), pal.TextActive.styleColor()
	activeBg, hoverBg := pal.ActiveBg.styleColor(), pal.HoverBg.styleColor()
	barCol := pal.AccentBar.styleColor()
	itemRadius := float32(spec.PillRadius)
	itemPadY, itemPadR, itemPadL := float32(spec.ItemPadY), float32(spec.ItemPadR), float32(spec.ItemPadL)
	numGap := float32(spec.NumGap)

	for i := 0; i < 9; i++ {
		slot := i
		ui.Show(func() bool { return slot < st.SlotCount.Get() }, func() {
			rowStyle := s.Of(
				s.Padding(itemPadY, itemPadR, itemPadY, itemPadL),
				s.Gap(numGap),
				s.Radius(itemRadius),
				s.Align(s.Center),
				s.NoShrink(true),
				s.Background(func() s.Color {
					if st.Highlight.Get() == slot {
						return activeBg
					}
					return s.Transparent
				}),
				s.Hover(s.Background(hoverBg)),
				s.Pressed(s.Background(activeCol.Alpha(0.12))),
			)
			if vertical {
				rowStyle = s.Of(rowStyle, s.Width(s.Fill))
			}
			ui.Row().Key(fmt.Sprintf("slot-%d", slot)).Style(rowStyle).OnClick(func() {
				if st.OnSelectCandidate != nil {
					st.OnSelectCandidate(slot)
				}
			}).Children(func() {
				if spec.AccentBar {
					ui.Box().Style(
						s.Width(3), s.Height(15), s.Radius(2), s.NoShrink(true),
						s.Background(func() s.Color {
							if st.Highlight.Get() == slot {
								return barCol
							}
							return s.Transparent
						}),
					)
				}
				ui.Text(fmt.Sprintf("%d%s", slot+1, spec.NumberSuffix)).Style(
					s.FontSize(func() float32 { return max(11, CandidateFontPx(st.FontSizeIdx.Get())-2.5) }),
					s.FontWeight(s.Medium),
					s.NoShrink(true),
					s.TextColor(func() s.Color {
						if st.Highlight.Get() == slot {
							return activeCol
						}
						return mutedCol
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
							return activeCol
						}
						return textCol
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

// EstimatePopupSize computes an accurate, clip-free candidate popup window size (in DIPs)
// for the selected candidate theme.
func EstimatePopupSize(snap struct {
	Preedit    string
	Candidates []string
	ModeBadge  string
}, vertical bool, fontIdx int, hasPager bool, style string) (int, int) {
	spec := candidateThemeFor(style)
	outer := int(spec.Margin * 2)
	if snap.Preedit == "" && snap.ModeBadge != "" {
		w := 30 + estimateTextWidthPx(snap.ModeBadge, 14)
		if w < 52 {
			w = 52
		}
		return w, 34
	}
	fontPx := float64(CandidateFontPx(fontIdx))
	preW := 28 + estimateTextWidthPx(snap.Preedit, 13.5)
	itemBase := spec.ItemPadL + spec.ItemPadR + spec.NumGap + 10

	if vertical {
		maxItemW := preW
		for _, c := range snap.Candidates {
			iw := int(itemBase) + estimateTextWidthPx(c, fontPx)
			if iw > maxItemW {
				maxItemW = iw
			}
		}
		w := maxItemW + int(spec.PadX*2) + outer
		if w < 190 {
			w = 190
		}
		if w > 460 {
			w = 460
		}
		rowH := int(fontPx + spec.ItemPadY*2)
		h := int(spec.PadY*2) + outer + len(snap.Candidates)*rowH
		if len(snap.Candidates) > 1 {
			h += (len(snap.Candidates) - 1) * int(spec.ItemGap)
		}
		if hasPager {
			h += 24
		}
		if h < 76 {
			h = 76
		}
		return w, h
	}

	// Horizontal layout: sum exact per-candidate widths + padding + gaps + pager so items NEVER clip
	totalW := int(spec.PadX*2) + outer
	for i, c := range snap.Candidates {
		if i > 0 {
			totalW += int(spec.ItemGap)
		}
		totalW += int(itemBase) + estimateTextWidthPx(c, fontPx)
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
	h := int(fontPx+spec.ItemPadY*2+spec.PadY*2) + outer
	if h < 64 {
		h = 64
	}
	return totalW, h
}

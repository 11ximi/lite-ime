package desktop

import (
	"fmt"
	"strings"

	kittheme "github.com/11ximi/lite-kit/theme"
	"github.com/11ximi/lite-ui/components"
	"github.com/11ximi/lite-ui/icons"
	"github.com/11ximi/lite-ui/motion"
	"github.com/11ximi/lite-ui/tokens"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/11ximi/lite-ime/internal/i18n"
)

// Tokens computes the Lite-family Arc design tokens for the current theme mode.
func (st *State) Tokens(sysDark bool) tokens.Tokens {
	return tokens.ForMode(st.ThemeMode.Peek(), sysDark, st.AccentColor.Peek())
}

// UIFontStack returns the standard Lite-family interface font stack.
func (st *State) UIFontStack() string {
	return kittheme.AlwaysFallbackUIFontStack(st.FontFamily.Peek())
}

// SettingsView mounts Lite IME's clean Lite-family Settings window:
// TitleBarHidden integrated chrome, 3 balanced tabs (General / Appearance / Dictionary & About),
// accessible ButtonBase/Switch controls, live candidate preview, startup integration,
// language switcher, software updates section, destructive clear confirmation modal,
// and floating top-layer Notice toast.
func SettingsView(st *State) {
	c := ui.Current()

	ui.Shortcut(0, ui.KeyEscape, func() {
		if st.ConfirmClearOpen.Peek() {
			st.ConfirmClearOpen.Set(false)
			return
		}
		if strings.TrimSpace(st.SettingsQuery.Peek()) != "" {
			st.SettingsQuery.Set("")
			return
		}
		if st.SettingsFocus.Peek() != "" {
			st.SettingsFocus.Set("")
			return
		}
		if st.OnCloseSettings != nil {
			st.OnCloseSettings()
		}
	})

	// Wire reactive setting watchers -> live engine/IPC & atomic settings persistence
	ui.Watch(func() int { return st.SchemeIdx.Get() }, func(idx, prev int) {
		if idx != prev && st.OnSchemeChange != nil {
			st.OnSchemeChange(SchemeFromIndex(idx))
		}
	})
	ui.Watch(func() int { return st.LayoutIdx.Get() }, func(idx, prev int) {
		if idx != prev && st.OnLayoutChange != nil {
			st.OnLayoutChange(idx == 1)
		}
	})
	ui.Watch(func() int { return st.PageSizeIdx.Get() }, func(idx, prev int) {
		if idx != prev && st.OnPageSizeChange != nil {
			st.OnPageSizeChange(PageSizeFromIndex(idx))
		}
	})
	ui.Watch(func() int { return st.FontSizeIdx.Get() }, func(idx, prev int) {
		if idx != prev && st.OnFontSizeChange != nil {
			st.OnFontSizeChange(idx)
		}
	})
	ui.Watch(func() string { return st.CandidateTheme.Get() }, func(theme, prev string) {
		if theme != prev && st.OnCandidateThemeChange != nil {
			st.OnCandidateThemeChange(theme)
		}
	})
	ui.Watch(func() string { return st.AccentColor.Get() }, func(v, prev string) {
		if v != prev && st.OnAppearanceChange != nil {
			st.OnAppearanceChange()
		}
	})
	ui.Watch(func() string { return st.FontFamily.Get() }, func(v, prev string) {
		if v != prev && st.OnAppearanceChange != nil {
			st.OnAppearanceChange()
		}
	})
	ui.Watch(func() bool { return st.FuzzyOn.Get() }, func(on, prev bool) {
		if on != prev && st.OnFuzzyChange != nil {
			st.OnFuzzyChange(on)
		}
	})
	ui.Watch(func() bool { return st.CommaPeriodPage.Get() }, func(v, prev bool) {
		if v != prev && st.OnBehaviorChange != nil {
			st.OnBehaviorChange()
		}
	})
	ui.Watch(func() bool { return st.EnglishPunct.Get() }, func(v, prev bool) {
		if v != prev && st.OnBehaviorChange != nil {
			st.OnBehaviorChange()
		}
	})
	ui.Watch(func() bool { return st.AppAwareMode.Get() }, func(v, prev bool) {
		if v != prev && st.OnBehaviorChange != nil {
			st.OnBehaviorChange()
		}
	})
	ui.Watch(func() bool { return st.VoiceEnabled.Get() }, func(on, prev bool) {
		if on == prev || st.OnVoiceToggle == nil {
			return
		}
		if err := st.OnVoiceToggle(on); err != nil {
			st.ShowToast(err.Error(), true)
			st.VoiceEnabled.Set(prev)
		}
	})
	ui.Watch(func() bool { return st.VoiceCopyToClipboard.Get() }, func(on, prev bool) {
		if on != prev && st.OnVoiceClipboardChange != nil {
			st.OnVoiceClipboardChange(on)
		}
	})

	type themeKey struct {
		mode   string
		dark   bool
		vib    bool
		lang   string
		accent string
		font   string
	}

	ui.DynamicOn(func() themeKey {
		sysDark := c.Theme().Dark
		if st.SystemDark != nil {
			sysDark = st.SystemDark()
		}
		return themeKey{
			mode:   st.ThemeMode.Get(),
			dark:   sysDark,
			vib:    c.Vibrancy().Get(),
			lang:   st.DisplayLang.Get(),
			accent: st.AccentColor.Get(),
			font:   st.FontFamily.Get(),
		}
	}, func(k themeKey) {
		d := tokens.ForMode(k.mode, k.dark, k.accent)
		tokens.ApplyTheme(c, d, st.UIFontStack())

		shellBg := func() s.Color {
			return tokens.ShellChromeWith(d, tokens.MaterialGlass, tokens.MaterialDefaultOpacity, k.vib, false)
		}
		c.Root().Style(s.Background(func() s.Color {
			if k.vib {
				return s.Transparent
			}
			return shellBg()
		}))

		ui.Row().Key("settings-window-root").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
			s.Background(shellBg), s.Overflow(s.Clip),
		).Children(func() {
			viewSettingsSidebar(st, d)

			ui.Column().Key("settings-main").Style(
				s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
				s.Background(tokens.WorkspacePaneBgWith(d, tokens.MaterialGlass, k.vib, false)),
			).Children(func() {
				viewSettingsDragBar()

				scroll := ui.NewScrollState()
				ui.Column().Key("settings-content-scroll").TrackScroll(scroll).KeepScrollbars(true).ScrollbarAxes(false, true).Style(
					s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Scroll),
					s.Padding(10, 24, 24, 22), s.Gap(16),
				).Children(func() {
					// Missing-model alert banner shown across tabs only if .lm is unavailable
					ui.Show(func() bool { return !st.ModelLoaded.Get() }, func() {
						ui.Column().Key("model-missing-card").Style(
							s.Width(s.Fill), s.Padding(12, 14), s.Gap(8),
							s.Radius(tokens.CardRadius), s.Background(d.DangerSoft),
							s.BorderWidth(1), s.BorderColor(d.Danger), s.NoShrink(true),
						).Children(func() {
							ui.Text(i18n.T("Language model (.lm) not loaded")).Style(
								s.FontSize(tokens.Scaled(tokens.BodySize)), s.FontWeight(600), s.TextColor(d.Danger),
							)
							ui.Text(st.ModelError).Style(
								s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text2), s.LineHeight(1.4),
							)
							ui.Row().Style(s.Gap(8)).Children(func() {
								components.ActionButton(d, components.ButtonPrimary, "settings-choose-model", i18n.T("Choose model file (.lm)"), "folder").
									OnClick(func() {
										if st.OnChooseModel != nil {
											st.OnChooseModel()
										}
									})
							})
						})
					}, nil)

					ui.Show(func() bool { return st.CanUndo.Get() }, func() {
						viewSettingsUndoBar(st, d)
					}, nil)
					ui.Show(func() bool { return st.SettingsFocus.Get() != "" }, func() {
						viewSettingsFocusNotice(st, d)
					}, nil)

					type contentKey struct{ tab, query string }
					ui.DynamicOn(func() contentKey {
						return contentKey{tab: st.ActiveTab.Get(), query: st.SettingsQuery.Get()}
					}, func(ck contentKey) {
						if strings.TrimSpace(ck.query) != "" {
							viewSettingsSearchResults(st, d, ck.query)
							return
						}
						switch ck.tab {
						case settingsPageCandidates:
							viewPageCandidates(st, d, k.lang)
						case settingsPageVoice:
							viewPageVoice(st, d, k.lang)
						case settingsPageDict:
							viewPageDict(st, d, k.lang)
						case settingsPageGeneral:
							viewPageGeneral(st, d, k.lang)
						case settingsPageAppearance:
							viewPageAppearance(st, d, k.lang)
						case settingsPageAbout:
							viewPageAbout(st, d, k.lang)
						default:
							viewPagePinyin(st, d, k.lang)
						}
					})
				})
			})
		})

		// Top-layer floating toast (never leaves empty text nodes when idle)
		ui.Show(func() bool { return st.Toast.Get() != "" }, func() {
			ui.Box().Key("settings-toast-layer").Style(
				s.Position(s.Absolute), s.Bottom(18), s.Right(22), s.MaxWidth(400),
			).Children(func() {
				ui.Dynamic(func() {
					if msg := st.Toast.Get(); msg != "" {
						components.Notice(d, msg, st.ToastErr.Get())
					}
				})
			})
		}, nil)

		viewConfirmClearUserDictModal(st, d)
	})
}

// viewSettingsTitleBar renders the compact brand header aligned with the hidden native titlebar height.
func viewSettingsTitleBar(d tokens.Tokens) {
	c := ui.Current()
	bar := c.TitleBar()
	layout := func() components.TitleBarMetrics {
		return components.TitleBarLayout(c.Size().Get().Width, bar.Get())
	}

	ui.Row().Key("settings-titlebar").Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(8),
		s.Height(func() s.Length { return s.Px(max(float32(38), layout().Height)) }),
		s.Padding(func() s.Edges {
			l := layout()
			return s.Pad(0, 4, 0, max(float32(4), l.LeftPadding))
		}),
	).DragWindow().Children(func() {
		if src := BrandIcon(); src != nil {
			ui.Image(func() ui.ImageSource { return src }).Style(
				s.Width(18), s.Height(18), s.Radius(4), s.Overflow(s.Clip), s.NoShrink(true),
			)
		}
		ui.Text(i18n.T("Lite IME Settings")).Style(
			s.FontSize(tokens.BodySize), s.FontWeight(600), s.TextColor(d.Text), s.SingleLine(true),
		)
	})
}

// viewSettingsDragBar reserves the native Windows caption buttons at top-right and keeps the strip draggable.
func viewSettingsDragBar() {
	c := ui.Current()
	bar := c.TitleBar()
	layout := func() components.TitleBarMetrics {
		return components.TitleBarLayout(c.Size().Get().Width, bar.Get())
	}
	ui.Row().Key("settings-content-titlebar").Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center),
		s.Height(func() s.Length { return s.Px(max(float32(38), layout().Height)) }),
		s.Padding(func() s.Edges {
			l := layout()
			return s.Pad(0, l.RightPadding+10, 0, 0)
		}),
	).Children(func() {
		ui.Box().Key("settings-content-drag").Style(s.Grow(1), s.Height(s.Fill)).DragWindow()
	})
}

func viewSettingsSidebar(st *State, d tokens.Tokens) {
	ui.Column().Key("settings-sidebar").Style(
		s.Width(192), s.NoShrink(true), s.Height(s.Fill),
		s.Padding(0, 10, 12, 10), s.Gap(4),
		s.Background(tokens.ModalSidebarBg(d)),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(d.Line1),
	).Children(func() {
		viewSettingsTitleBar(d)

		ui.SearchField(st.SettingsQuery).Key("settings-search").
			Label(i18n.T("Search settings")).
			Placeholder(i18n.T("Search settings…")).
			Style(s.Width(s.Fill), s.NoShrink(true), s.FontSize(tokens.Scaled(tokens.MetaSize)))

		tabs := settingsNavigation()
		inputTabs := tabs[:4]
		appTabs := tabs[4:]
		group := func(title string, items []settingsTab) {
			ui.Text(title).Style(
				s.FontSize(11), s.FontWeight(600), s.TextColor(d.Text3),
				s.Padding(10, 10, 3, 10), s.SingleLine(true),
			)
			for _, tab := range items {
				tb := tab
				active := func() bool { return st.ActiveTab.Get() == tb.id && strings.TrimSpace(st.SettingsQuery.Get()) == "" }
				btn := ui.ButtonBase().Key("settings-tab-"+tb.id).Label(tb.label).AccessSelected(active).Style(
					s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Gap(9),
					s.Radius(tokens.ControlRadius), s.Align(s.Center), s.Justify(s.Start),
					s.Background(func() s.Color {
						if active() {
							return d.AccentSoft
						}
						return s.Transparent
					}),
					s.TextColor(func() s.Color {
						if active() {
							return d.Accent
						}
						return d.Text2
					}),
					s.Hover(s.Background(d.HoverSidebar), s.TextColor(d.Text)),
					motion.HoverOutTransition(),
				).OnClick(func() {
					st.SettingsQuery.Set("")
					st.SettingsFocus.Set("")
					st.ClearUndo()
					st.ActiveTab.Set(tb.id)
				})
				btn.Children(func() {
					if svg := icons.Get(tb.icon); svg != nil {
						ui.Icon(svg).Style(s.FontSize(tokens.IconSm), s.NoShrink(true))
					}
					ui.Text(tb.label).Style(
						s.FontSize(tokens.Scaled(tokens.BodySize)), s.SingleLine(true),
						s.FontWeight(func() s.Weight {
							if active() {
								return 600
							}
							return 500
						}),
					)
				})
			}
		}
		group(i18n.T("Input experience"), inputTabs)
		group(i18n.T("App settings"), appTabs)

		ui.Spacer()

		// Clean Lite-family footer: Data folder shortcut + monospace version caption
		ui.Column().Style(s.Width(s.Fill), s.Padding(8, 6, 2, 6), s.Gap(6)).Children(func() {
			btn := ui.ButtonBase().Key("settings-open-datadir").Label(i18n.T("Open data folder")).Style(
				s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Gap(6),
				s.Radius(tokens.ControlRadius), s.Align(s.Center), s.Justify(s.Start),
				s.Background(s.Transparent), s.TextColor(d.Text3),
				s.Hover(s.Background(d.HoverSidebar), s.TextColor(d.Text)),
				motion.HoverOutTransition(),
			).OnClick(func() {
				if st.OnOpenDataDir != nil {
					st.OnOpenDataDir()
				}
			})
			btn.Children(func() {
				if svg := icons.Get("folder"); svg != nil {
					ui.Icon(svg).Style(s.FontSize(tokens.IconXs), s.NoShrink(true))
				}
				ui.Text(i18n.T("Data folder")).Style(s.FontSize(11.5), s.SingleLine(true))
			})
			ui.Text("Lite IME v"+st.VersionText()).Style(
				s.Font(tokens.DefaultMonoFont), s.FontSize(10.5), s.TextColor(d.Text4),
				s.Padding(0, 8), s.SingleLine(true),
			)
		})
	})
}

func settingsSection(d tokens.Tokens, heading string, content func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(7), s.NoShrink(true)).Children(func() {
		ui.Text(heading).Style(
			s.FontSize(tokens.Scaled(tokens.MetaSize)), s.FontWeight(600),
			s.TextColor(d.Text3), s.Padding(0, 4), s.SingleLine(true),
		)
		ui.Column().Style(
			s.Width(s.Fill), s.Radius(tokens.CardRadius), s.Overflow(s.Clip),
			s.Background(d.Surface), s.BorderWidth(1), s.BorderColor(d.Line2), s.NoShrink(true),
		).Children(content)
	})
}

func renderLiveCandidatePreview(st *State, d tokens.Tokens) {
	allSamples := []string{"你好", "泥嚎", "你号", "你豪", "你壕", "拟好", "尼浩", "逆号", "霓虹"}

	type previewKey struct {
		vert  bool
		count int
		style string
	}

	ui.DynamicOn(func() previewKey {
		return previewKey{
			vert:  st.LayoutIdx.Get() == 1,
			count: PageSizeFromIndex(st.PageSizeIdx.Get()),
			style: st.CandidateTheme.Get(),
		}
	}, func(pk previewKey) {
		n := pk.count
		if n > len(allSamples) {
			n = len(allSamples)
		}
		shown := allSamples[:n]
		spec := candidateThemeFor(pk.style)
		pal := spec.palette(d.Dark)
		cardBg, border := pal.CardBg.styleColor(), pal.Border.styleColor()
		textCol, mutedCol, activeCol := pal.Text.styleColor(), pal.TextMuted.styleColor(), pal.TextActive.styleColor()
		activeBg, hoverBg := pal.ActiveBg.styleColor(), pal.HoverBg.styleColor()
		barCol := pal.AccentBar.styleColor()
		itemRadius := float32(spec.PillRadius)
		itemPadY, itemPadR, itemPadL := float32(spec.ItemPadY), float32(spec.ItemPadR), float32(spec.ItemPadL)
		numGap := float32(spec.NumGap)

		ui.Column().Style(
			s.Padding(float32(spec.PadY), float32(spec.PadX)), s.Gap(float32(spec.ItemGap)), s.Radius(float32(spec.Radius)),
			s.Background(cardBg),
			s.BorderWidth(1), s.BorderColor(border),
			s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: float32(spec.ShadowBlur + 4), Spread: -2, Color: s.RGBA(0, 0, 0, 0.20)}),
		).Children(func() {
			renderItem := func(idx int, word string) {
				active := idx == 0
				rowStyle := s.Of(
					s.Padding(itemPadY, itemPadR, itemPadY, itemPadL), s.Gap(numGap), s.Radius(itemRadius),
					s.Background(s.Transparent), s.Align(s.Center), s.NoShrink(true),
				)
				if active {
					rowStyle = s.Of(rowStyle, s.Background(activeBg))
				} else {
					rowStyle = s.Of(rowStyle, s.Hover(s.Background(hoverBg)))
				}
				ui.Row().Style(rowStyle).Children(func() {
					if spec.AccentBar {
						ui.Box().Style(
							s.Width(3), s.Height(15), s.Radius(2), s.NoShrink(true),
							s.Background(func() s.Color {
								if active {
									return barCol
								}
								return s.Transparent
							}),
						)
					}
					ui.Text(fmt.Sprintf("%d%s", idx+1, spec.NumberSuffix)).Style(
						s.FontSize(func() float32 { return max(11, CandidateFontPx(st.FontSizeIdx.Get())-2.5) }),
						s.FontWeight(s.Medium), s.TextColor(func() s.Color {
							if active {
								return activeCol
							}
							return mutedCol
						}), s.NoShrink(true),
					)
					ui.Text(word).Style(
						s.FontSize(func() float32 { return CandidateFontPx(st.FontSizeIdx.Get()) }),
						s.FontWeight(func() s.Weight {
							if active {
								return s.Medium
							}
							return s.Regular
						}),
						s.TextColor(func() s.Color {
							if active {
								return activeCol
							}
							return textCol
						}),
						s.SingleLine(true), s.NoShrink(true),
					)
				})
			}

			if pk.vert {
				ui.Column().Style(s.MinWidth(148), s.Gap(float32(spec.ItemGap))).Children(func() {
					for i, w := range shown {
						renderItem(i, w)
					}
				})
			} else {
				ui.Row().Style(s.Gap(float32(spec.ItemGap)), s.Align(s.Center), s.Wrap(true)).Children(func() {
					for i, w := range shown {
						renderItem(i, w)
					}
				})
			}
		})
	})
}

func viewConfirmClearUserDictModal(st *State, d tokens.Tokens) {
	ui.Show(func() bool { return st.ConfirmClearOpen.Get() }, func() {
		ui.Box().Key("confirm-clear-ud-backdrop").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.Background(s.RGBA(0, 0, 0, 0.45)),
			s.Align(s.Center), s.Justify(s.Center),
		).OnClick(func() {
			st.ConfirmClearOpen.Set(false)
		}).Children(func() {
			ui.Column().Key("confirm-clear-ud-dialog").Style(
				s.Width(360), s.Padding(20), s.Gap(14),
				s.Radius(tokens.CardRadius), s.Background(d.Surface),
				s.BorderWidth(1), s.BorderColor(d.Line2),
				s.Shadow(s.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: -4, Color: s.RGBA(0, 0, 0, 0.36)}),
			).OnClick(func() {
				// Absorb clicks inside the dialog so backdrop click does not dismiss it
			}).Children(func() {
				ui.Text(i18n.T("Clear user dictionary?")).Style(
					s.FontSize(15), s.FontWeight(600), s.TextColor(d.Text),
				)
				ui.Text(i18n.T("This deletes all learned phrases, custom entries, and demotions. This cannot be undone — consider exporting TSV first.")).Style(
					s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text2), s.LineHeight(1.45),
				)
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					components.ActionButton(d, components.ButtonSecondary, "confirm-clear-cancel", i18n.T("Cancel"), "").
						OnClick(func() {
							st.ConfirmClearOpen.Set(false)
						})
					components.ActionButton(d, components.ButtonDangerSolid, "confirm-clear-ok", i18n.T("Confirm clear"), "trash").
						OnClick(func() {
							st.ConfirmClearOpen.Set(false)
							if st.OnClearUserDict != nil {
								st.OnClearUserDict()
							}
						})
				})
			})
		})
	}, nil)
}

package desktop

import (
	"fmt"

	kittheme "github.com/11ximi/lite-kit/theme"
	"github.com/11ximi/lite-ui/appearanceui"
	"github.com/11ximi/lite-ui/components"
	"github.com/11ximi/lite-ui/icons"
	"github.com/11ximi/lite-ui/languageui"
	"github.com/11ximi/lite-ui/motion"
	"github.com/11ximi/lite-ui/startupui"
	"github.com/11ximi/lite-ui/tokens"
	"github.com/11ximi/lite-ui/updateui"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/11ximi/lite-ime/internal/i18n"
)

// Tokens computes the Lite-family Arc design tokens for the current theme mode.
func (st *State) Tokens(sysDark bool) tokens.Tokens {
	return tokens.ForMode(st.ThemeMode.Peek(), sysDark, "")
}

// UIFontStack returns the standard Lite-family interface font stack.
func (st *State) UIFontStack() string {
	return kittheme.AlwaysFallbackUIFontStack("")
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

	type themeKey struct {
		mode string
		dark bool
		vib  bool
		lang string
	}

	ui.DynamicOn(func() themeKey {
		sysDark := c.Theme().Dark
		if st.SystemDark != nil {
			sysDark = st.SystemDark()
		}
		return themeKey{
			mode: st.ThemeMode.Get(),
			dark: sysDark,
			vib:  c.Vibrancy().Get(),
			lang: st.DisplayLang.Get(),
		}
	}, func(k themeKey) {
		d := tokens.ForMode(k.mode, k.dark, "")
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

					ui.DynamicOn(func() string { return st.ActiveTab.Get() }, func(tab string) {
						switch tab {
						case "appearance":
							viewTabAppearance(st, d, k.lang)
						case "dict":
							viewTabDict(st, d, k.lang)
						default:
							viewTabGeneral(st, d, k.lang)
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

		tabs := []struct {
			id, icon, label string
		}{
			{"general", "sliders", i18n.T("General")},
			{"appearance", "palette", i18n.T("Appearance")},
			{"dict", "disk", i18n.T("Dictionary & About")},
		}
		for _, tab := range tabs {
			tb := tab
			active := func() bool { return st.ActiveTab.Get() == tb.id }
			btn := ui.ButtonBase().Key("settings-tab-"+tb.id).Label(tb.label).AccessSelected(active).Style(
				s.Width(s.Fill), s.Height(34), s.Padding(0, 10), s.Gap(9),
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

func viewTabGeneral(st *State, d tokens.Tokens, lang string) {
	// Concise usage hint (accurate to Win11 behavior: Win+Space / Shift / Ctrl+.)
	ui.Row().Key("general-hint").Style(
		s.Width(s.Fill), s.Padding(9, 12), s.Gap(8), s.Align(s.Center),
		s.Radius(tokens.CardRadius), s.Background(d.AccentSoft),
		s.BorderWidth(1), s.BorderColor(d.Accent.Alpha(0.22)), s.NoShrink(true),
	).Children(func() {
		if svg := icons.Get("info"); svg != nil {
			ui.Icon(svg).Style(s.FontSize(tokens.IconSm), s.TextColor(d.Accent), s.NoShrink(true))
		}
		ui.Text(i18n.T("Press Win + Space to switch to Lite IME, tap Shift to toggle Chinese/English, and Ctrl + . to toggle punctuation.")).Style(
			s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text), s.LineHeight(1.35),
		)
	})

	// Section 1: Pinyin & Input
	settingsSection(d, i18n.T("Pinyin & Input"), func() {
		components.SettingRow(d, i18n.T("Pinyin scheme"), i18n.T("Supports Full Pinyin and popular Shuangpin layouts."), func() {
			ui.Segmented(st.SchemeIdx, i18n.T("Full Pinyin"), i18n.T("Xiaohe"), i18n.T("ZRM"), i18n.T("Microsoft")).
				Key("settings-scheme").Label(i18n.T("Pinyin scheme")).
				Style(s.FontSize(tokens.Scaled(tokens.MetaSize)), s.NoShrink(true))
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Fuzzy Pinyin"), i18n.T("Match z/zh, c/ch, s/sh, an/ang, en/eng, and in/ing automatically."), func() {
			ui.Switch(st.FuzzyOn, "").Key("settings-fuzzy").Label(i18n.T("Fuzzy Pinyin")).Style(s.NoShrink(true))
		})
	})

	// Section 2: Keys & Behavior
	settingsSection(d, i18n.T("Keys & Behavior"), func() {
		components.SettingRow(d, i18n.T("Comma / Period paging"), i18n.T("Use , / . to flip candidate pages while composing (alongside - / =)."), func() {
			ui.Switch(st.CommaPeriodPage, "").Key("settings-comma-page").Label(i18n.T("Comma / Period paging")).Style(s.NoShrink(true))
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("English punctuation in Chinese mode"), i18n.T("Type half-width ASCII punctuation; toggle anytime with Ctrl + ."), func() {
			ui.Switch(st.EnglishPunct, "").Key("settings-en-punct").Label(i18n.T("English punctuation in Chinese mode")).Style(s.NoShrink(true))
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Remember mode per app"), i18n.T("Keep English in terminals or editors while restoring Chinese in chat apps."), func() {
			ui.Switch(st.AppAwareMode, "").Key("settings-app-aware").Label(i18n.T("Remember mode per app")).Style(s.NoShrink(true))
		})
	})

	// Section 3: Startup (shared lite-ui/startupui)
	settingsSection(d, i18n.T("Startup"), func() {
		startupui.Rows(startupui.Config{
			Tokens:  d,
			Lang:    lang,
			Enabled: func() bool { return st.LaunchAtStartup.Peek() },
			Silent:  func() bool { return st.StartMinimized.Peek() },
			Watch:   func() uint64 { return st.SettingsRev.Get() },
			OnChange: func(enabled, silent bool) error {
				if st.OnStartupChange != nil {
					if err := st.OnStartupChange(enabled, silent); err != nil {
						return err
					}
				}
				st.LaunchAtStartup.Set(enabled)
				st.StartMinimized.Set(enabled && silent)
				return nil
			},
			OnError: func(err error) {
				st.ShowToast(i18n.Tf("Failed to update startup setting: %s", err.Error()), true)
			},
		})
	})

	// Section 4: Voice Input (optional offline speech model + ASR engine)
	settingsSection(d, i18n.T("Voice Input"), func() {
		components.SettingRow(d, i18n.T("Voice input"), i18n.T("Toggle recording from the tray or with the hotkey below; recognized text is typed straight into the active app."), func() {
			ui.Switch(st.VoiceEnabled, "").Key("settings-voice-enabled").Label(i18n.T("Voice input")).Style(s.NoShrink(true))
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Voice hotkey"), i18n.T("Press once to start, press again to stop."), func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Dynamic(func() {
					if st.VoiceHotkeyCapturing.Get() {
						ui.Text(i18n.T("Press keys… Esc to cancel")).Style(
							s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text2),
						)
						return
					}
					for _, key := range voiceHotkeyKeycaps(st.VoiceHotkey.Get()) {
						ui.Text(key).Style(
							s.FontSize(tokens.Scaled(tokens.MetaSize)), s.FontWeight(600), s.TextColor(d.Text),
							s.Background(d.ControlBg), s.BorderWidth(1), s.BorderColor(d.Line3),
							s.Radius(6), s.Padding(3, 8), s.NoShrink(true),
						)
					}
				})
				components.ActionButton(d, components.ButtonSecondary, "settings-voice-hotkey", i18n.T("Change"), "edit").
					OnClick(func() {
						if st.OnVoiceHotkeyCapture != nil {
							st.OnVoiceHotkeyCapture()
						}
					})
			})
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Offline speech model"), i18n.T("Download the offline speech model (~113 MB) once; recognition runs fully offline."), func() {
			ui.Dynamic(func() {
				if st.VoiceDownloading.Get() {
					ui.Text(st.VoiceStatus).Style(
						s.FontSize(tokens.Scaled(tokens.MetaSize)), s.FontFeatures("tnum"), s.TextColor(d.Text2),
					)
					return
				}
				if st.VoiceReady.Get() {
					ui.Text(st.VoiceStatus.Get()).Style(
						s.FontSize(tokens.Scaled(tokens.MetaSize)), s.FontFeatures("tnum"), s.TextColor(d.Text2),
					)
					return
				}
				components.ActionButton(d, components.ButtonPrimary, "settings-voice-download", i18n.T("Download voice model"), "download").
					OnClick(func() {
						if st.OnVoiceDownload != nil {
							st.OnVoiceDownload()
						}
					})
			})
		})
	})
}

func viewTabAppearance(st *State, d tokens.Tokens, lang string) {
	// Live Candidate Preview Card synced with Direction + PageSize + FontSize + Theme
	settingsSection(d, i18n.T("Candidate Preview"), func() {
		ui.Column().Key("appearance-preview").Style(
			s.Width(s.Fill), s.Padding(16, 14), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			renderLiveCandidatePreview(st, d)
		})
	})

	// Section 1: Candidate Window
	settingsSection(d, i18n.T("Candidate Window"), func() {
		components.SettingRow(d, i18n.T("Layout"), i18n.T("Horizontal is compact; vertical fits more candidates cleanly."), func() {
			ui.Segmented(st.LayoutIdx, i18n.T("Horizontal"), i18n.T("Vertical")).
				Key("settings-layout").Label(i18n.T("Layout")).
				Style(s.FontSize(tokens.Scaled(tokens.MetaSize)), s.NoShrink(true))
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Candidates per page"), i18n.T("5 works best horizontally; 7 or 9 fits vertical layout."), func() {
			ui.Segmented(st.PageSizeIdx, "5", "7", "9").
				Key("settings-pagesize").Label(i18n.T("Candidates per page")).
				Style(s.FontSize(tokens.Scaled(tokens.MetaSize)), s.NoShrink(true))
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Font size"), i18n.T("Adjust candidate reading size."), func() {
			ui.Segmented(st.FontSizeIdx, i18n.T("Small"), i18n.T("Medium"), i18n.T("Large")).
				Key("settings-fontsize").Label(i18n.T("Font size")).
				Style(s.FontSize(tokens.Scaled(tokens.MetaSize)), s.NoShrink(true))
		})
	})

	// Section 2: Theme & Language (shared lite-ui/appearanceui + lite-ui/languageui)
	settingsSection(d, i18n.T("Theme & Language"), func() {
		appearanceui.ThemeModeRow(appearanceui.ThemeModeConfig{
			Tokens:  d,
			Lang:    lang,
			Current: func() string { return st.ThemeMode.Peek() },
			Watch:   func() uint64 { return st.SettingsRev.Get() },
			OnChange: func(mode string) {
				st.ThemeMode.Set(mode)
				if st.OnThemeChange != nil {
					st.OnThemeChange(mode)
				}
			},
		})
		components.InsetDivider(d)
		languageui.Row(languageui.Config{
			Tokens:        d,
			Lang:          lang,
			IncludeSystem: true,
			Current:       func() string { return st.Language.Peek() },
			Watch:         func() uint64 { return st.SettingsRev.Get() },
			OnChange: func(code string) {
				st.Language.Set(code)
				resolved := i18n.Resolve(code, st.SystemLanguages)
				i18n.SetLanguage(resolved)
				st.DisplayLang.Set(resolved)
				if st.OnLanguageChange != nil {
					st.OnLanguageChange(code)
				}
			},
		})
	})
}

func renderLiveCandidatePreview(st *State, d tokens.Tokens) {
	allSamples := []string{"你好", "泥嚎", "你号", "你豪", "你壕", "拟好", "尼浩", "逆号", "霓虹"}

	type previewKey struct {
		vert  bool
		count int
	}

	ui.DynamicOn(func() previewKey {
		return previewKey{
			vert:  st.LayoutIdx.Get() == 1,
			count: PageSizeFromIndex(st.PageSizeIdx.Get()),
		}
	}, func(pk previewKey) {
		n := pk.count
		if n > len(allSamples) {
			n = len(allSamples)
		}
		shown := allSamples[:n]

		ui.Column().Style(
			s.Padding(5, 6), s.Gap(2), s.Radius(9),
			s.Background(d.Canvas),
			s.BorderWidth(1), s.BorderColor(d.Line2),
			s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: -2, Color: s.RGBA(0, 0, 0, 0.22)}),
		).Children(func() {
			renderItem := func(idx int, word string) {
				bg := s.Transparent
				tc := d.Text
				nc := d.Text3
				if idx == 0 {
					bg = d.HoverSidebar
					nc = d.Text
				}
				ui.Row().Style(
					s.Padding(4, 9, 4, 6), s.Gap(5), s.Radius(6),
					s.Background(bg), s.Align(s.Center), s.NoShrink(true),
				).Children(func() {
					if idx == 0 {
						ui.Box().Style(s.Width(3), s.Height(15), s.Radius(2), s.Background(d.Accent), s.NoShrink(true))
					}
					ui.Text(fmt.Sprintf("%d.", idx+1)).Style(s.FontSize(13), s.TextColor(nc), s.NoShrink(true))
					ui.Text(word).Style(
						s.FontSize(func() float32 { return CandidateFontPx(st.FontSizeIdx.Get()) }),
						s.TextColor(tc), s.SingleLine(true), s.NoShrink(true),
					)
				})
			}

			if pk.vert {
				ui.Column().Style(s.MinWidth(148), s.Gap(2)).Children(func() {
					for i, w := range shown {
						renderItem(i, w)
					}
				})
			} else {
				ui.Row().Style(s.Gap(2), s.Align(s.Center), s.Wrap(true)).Children(func() {
					for i, w := range shown {
						renderItem(i, w)
					}
				})
			}
		})
	})
}

func viewTabDict(st *State, d tokens.Tokens, lang string) {
	// Section 1: Local Dictionary
	settingsSection(d, i18n.T("Local Dictionary"), func() {
		components.SettingRow(d, i18n.T("Offline language model"), i18n.T("Offline statistical model with millisecond response and zero cloud dependency."), func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Text(st.ModelSummary).Style(
					s.FontSize(tokens.Scaled(tokens.MetaSize)), s.FontFeatures("tnum"), s.TextColor(d.Text2),
				)
				ui.Show(func() bool { return !st.ModelLoaded.Get() }, func() {
					components.ActionButton(d, components.ButtonPrimary, "settings-dict-choose-model", i18n.T("Choose model"), "folder").
						OnClick(func() {
							if st.OnChooseModel != nil {
								st.OnChooseModel()
							}
						})
				}, nil)
			})
		})
		components.InsetDivider(d)

		components.SettingRow(d, i18n.T("Learned user dictionary"), i18n.T("Automatically remembers frequent words and phrases; export as TSV to back up."), func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				ui.Text(func() string {
					return i18n.Tf("%d entries", st.UserWords.Get())
				}).Style(
					s.FontSize(tokens.Scaled(tokens.MetaSize)), s.FontFeatures("tnum"), s.TextColor(d.Text2),
				)
				components.ActionButton(d, components.ButtonSecondary, "settings-export-ud", i18n.T("Export TSV"), "download").
					OnClick(func() {
						if st.OnExportUserDict != nil {
							st.OnExportUserDict()
						}
					})
				components.ActionButton(d, components.ButtonSecondary, "settings-import-ud", i18n.T("Import TSV"), "folder").
					OnClick(func() {
						if st.OnImportUserDict != nil {
							st.OnImportUserDict()
						}
					})
			})
		})
		components.InsetDivider(d)

		components.SettingRow(d, i18n.T("Clear user dictionary"), i18n.T("Remove all learned words and reset frequency without touching the base model."), func() {
			components.ActionButton(d, components.ButtonDestructive, "settings-clear-ud", i18n.T("Clear"), "trash").
				OnClick(func() {
					st.ConfirmClearOpen.Set(true)
				})
		})
	})

	// Section 2: Software Updates (shared lite-ui/updateui + lite-kit/updater)
	settingsSection(d, i18n.T("Software Updates"), func() {
		ui.Dynamic(func() {
			var progSig *ui.Signal[float64]
			var stageSig *ui.Signal[string]
			if st.Updater != nil {
				progSig = st.Updater.ProgressSig()
				stageSig = st.Updater.StageSig()
			}
			updateui.Section(updateui.Config{
				Tokens:      d,
				Lang:        lang,
				State:       st.Updater.UIState(st),
				ProgressSig: progSig,
				StageSig:    stageSig,
				OnAutoCheck: func(enabled bool) error {
					st.AutoCheckUpdates.Set(enabled)
					if st.Updater != nil {
						st.Updater.SetAutoCheck(enabled)
					}
					if st.OnAutoCheckChange != nil {
						return st.OnAutoCheckChange(enabled)
					}
					return nil
				},
				OnAutoInstall: func(enabled bool) error {
					st.AutoInstallUpdates.Set(enabled)
					if st.Updater != nil {
						st.Updater.SetAutoInstall(enabled)
					}
					if st.OnAutoInstallChange != nil {
						return st.OnAutoInstallChange(enabled)
					}
					return nil
				},
				OnError: func(err error) {
					st.ShowToast(err.Error(), true)
				},
				OnCheck: func() {
					if st.Updater != nil {
						st.Updater.CheckManual()
					}
				},
				OnDownload: func() {
					if st.Updater != nil {
						st.Updater.Download()
					}
				},
				OnInstall: func(forceNow bool) {
					if st.Updater != nil {
						st.Updater.Install(forceNow)
					}
				},
				OnOpenPage: func(url string) {
					if st.OnOpenURL != nil {
						st.OnOpenURL(url)
					}
				},
			})
		})
	})

	// Section 3: Privacy & About
	settingsSection(d, i18n.T("Privacy & About"), func() {
		components.SettingRow(d, i18n.T("100% offline & zero telemetry"), i18n.T("All typing, user words, and preferences stay local. No cloud dictionary, no tracking, no ads."), nil)
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Version & logs"), "Lite IME v"+st.VersionText(), func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				components.ActionButton(d, components.ButtonSecondary, "settings-open-log", i18n.T("View log file"), "file-text").
					OnClick(func() {
						if st.OnOpenLogFile != nil {
							st.OnOpenLogFile()
						}
					})
			})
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

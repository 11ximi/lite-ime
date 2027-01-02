package desktop

import (
	"strings"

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
	"github.com/11ximi/lite-ime/internal/settings"
)

func settingsPageHeader(d tokens.Tokens, key, title, subtitle string, changed func() int, onReset func()) {
	ui.Column().Key("settings-page-header-"+key).Style(s.Width(s.Fill), s.Gap(4), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(title).Style(
					s.FontSize(tokens.Scaled(21)), s.FontWeight(600), s.TextColor(d.Text), s.SingleLine(true),
				)
				if subtitle != "" {
					ui.Text(subtitle).Style(
						s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text3), s.LineHeight(1.4),
					)
				}
			})
			if onReset != nil {
				ui.DynamicOn(func() int { return changed() }, func(n int) {
					if n <= 0 {
						return
					}
					components.ActionButton(d, components.ButtonSecondary, "settings-reset-"+key, i18n.Tf("Reset %d changes", n), "refresh").OnClick(onReset)
				})
			}
		})
	})
}

// settingsResetRow is the Lite-family setting row with an explicit "Modified"
// marker and a per-item "Reset to default" action.
func settingsResetRow(d tokens.Tokens, key, title, desc string, modified func() bool, onReset func(), control func()) {
	ui.Row().Key("settings-row-"+key).Style(
		s.Width(s.Fill), s.Padding(11, 14), s.Gap(16), s.Align(s.Center), s.Wrap(true),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(160), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(title).Style(
					s.FontSize(tokens.Scaled(tokens.BodySize)), s.FontWeight(500), s.TextColor(d.Text),
				)
				ui.Dynamic(func() {
					if !modified() {
						return
					}
					ui.Text(i18n.T("Modified")).Style(
						s.FontSize(10.5), s.FontWeight(600), s.TextColor(d.Accent),
						s.Background(d.AccentSoft), s.Padding(1, 6), s.Radius(tokens.PillRadius), s.NoShrink(true),
					)
					if onReset != nil {
						rb := ui.ButtonBase().Key("settings-reset-item-"+key).
							Label(i18n.T("Reset to default")+" "+title).
							Style(s.Height(20), s.Padding(0, 3), s.Radius(4), s.Background(s.Transparent),
								s.TextColor(d.Text3), s.Hover(s.TextColor(d.Accent))).OnClick(onReset)
						rb.Children(func() {
							ui.Text(i18n.T("Reset to default")).Style(s.FontSize(11), s.SingleLine(true))
						})
					}
				})
			})
			if desc != "" {
				ui.Text(desc).Style(
					s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text3), s.LineHeight(1.35),
				)
			}
		})
		if control != nil {
			control()
		}
	})
}

func viewSettingsUndoBar(st *State, d tokens.Tokens) {
	ui.Row().Key("settings-undo").Style(
		s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.NoShrink(true),
		s.Radius(tokens.ControlRadius), s.Background(d.AccentSoft),
		s.BorderWidth(1), s.BorderColor(d.Accent.Alpha(0.22)),
	).Children(func() {
		ui.Text(i18n.T("Page defaults restored")).Style(
			s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text), s.Grow(1),
		)
		components.ActionButton(d, components.ButtonSecondary, "settings-undo-action", i18n.T("Undo"), "refresh").
			OnClick(func() { st.UndoLastRestore() })
	})
}

func viewSettingsFocusNotice(st *State, d tokens.Tokens) {
	focus := st.SettingsFocus.Peek()
	title := focus
	for _, e := range settingsSearchIndex() {
		if e.Key == focus {
			title = e.Title
			break
		}
	}
	ui.Row().Key("settings-focus").Style(
		s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.NoShrink(true),
		s.Radius(tokens.ControlRadius), s.Background(d.AccentSoft),
		s.BorderWidth(1), s.BorderColor(d.Accent.Alpha(0.22)),
	).Children(func() {
		ui.Text(i18n.Tf("Located: %s", title)).Style(
			s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text), s.Grow(1),
		)
		components.ActionButton(d, components.ButtonSecondary, "settings-focus-clear", i18n.T("Clear search"), "close").
			OnClick(func() { st.SettingsFocus.Set("") })
	})
}

func viewSettingsSearchResults(st *State, d tokens.Tokens, query string) {
	results := searchSettings(query)
	ui.Column().Key("settings-search-results").Style(s.Width(s.Fill), s.Gap(10), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(i18n.T("Search Results")).Style(
					s.FontSize(tokens.Scaled(21)), s.FontWeight(600), s.TextColor(d.Text), s.SingleLine(true),
				)
				ui.Text(i18n.Tf("%d results for %s", len(results), "「"+strings.TrimSpace(query)+"」")).Style(
					s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text3),
				)
			})
			components.ActionButton(d, components.ButtonSecondary, "settings-search-clear", i18n.T("Clear search"), "close").
				OnClick(func() { st.SettingsQuery.Set("") })
		})
		if len(results) == 0 {
			ui.Text(i18n.T("No matching settings. Try another keyword.")).Style(
				s.FontSize(tokens.Scaled(tokens.BodySize)), s.TextColor(d.Text3), s.Padding(8, 4),
			)
			return
		}
		ui.Column().Style(
			s.Width(s.Fill), s.Radius(tokens.CardRadius), s.Overflow(s.Clip),
			s.Background(d.Surface), s.BorderWidth(1), s.BorderColor(d.Line2), s.NoShrink(true),
		).Children(func() {
			for i, res := range results {
				r := res
				if i > 0 {
					ui.Divider().Style(s.Height(1), s.Width(s.Fill), s.Background(d.Line1))
				}
				btn := ui.ButtonBase().Key("settings-search-hit-"+r.Key).Label(r.Title).Style(
					s.Width(s.Fill), s.Padding(10, 14), s.Gap(3), s.Align(s.Start),
					s.Background(s.Transparent), s.Hover(s.Background(d.HoverSurface)),
					motion.HoverOutTransition(),
				).OnClick(func() {
					st.SettingsQuery.Set("")
					st.SettingsFocus.Set(r.Key)
					st.ClearUndo()
					st.ActiveTab.Set(r.Page)
				})
				btn.Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(3), s.Align(s.Start)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(r.Title).Style(
								s.FontSize(tokens.Scaled(tokens.BodySize)), s.FontWeight(550), s.TextColor(d.Text), s.Grow(1),
							)
							where := settingsPageTitle(r.Page)
							if r.Section != where {
								where += " › " + r.Section
							}
							ui.Text(where).Style(
								s.FontSize(11.5), s.TextColor(d.Accent), s.NoShrink(true),
							)
						})
						ui.Text(r.Desc).Style(
							s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text3), s.LineHeight(1.35),
						)
					})
				})
			}
		})
	})
}

func viewPagePinyin(st *State, d tokens.Tokens, lang string) {
	def := settings.Default()
	changed := func() int {
		n := 0
		if st.SchemeIdx.Get() != IndexFromScheme(def.Scheme) {
			n++
		}
		if st.FuzzyOn.Get() != def.Fuzzy {
			n++
		}
		if st.CommaPeriodPage.Get() != def.CommaPeriodPage {
			n++
		}
		if st.EnglishPunct.Get() != def.EnglishPunctInZh {
			n++
		}
		if st.AppAwareMode.Get() != def.AppAwareMode {
			n++
		}
		return n
	}
	restore := func() {
		prev := struct {
			scheme, fuzzy, paging, punct, mode bool
			schemeIdx                          int
		}{scheme: st.SchemeIdx.Peek() == IndexFromScheme(def.Scheme), fuzzy: st.FuzzyOn.Peek(), paging: st.CommaPeriodPage.Peek(), punct: st.EnglishPunct.Peek(), mode: st.AppAwareMode.Peek(), schemeIdx: st.SchemeIdx.Peek()}
		st.SchemeIdx.Set(IndexFromScheme(def.Scheme))
		st.FuzzyOn.Set(def.Fuzzy)
		st.CommaPeriodPage.Set(def.CommaPeriodPage)
		st.EnglishPunct.Set(def.EnglishPunctInZh)
		st.AppAwareMode.Set(def.AppAwareMode)
		st.beginUndo(func() bool {
			return st.SchemeIdx.Peek() == IndexFromScheme(def.Scheme) && st.FuzzyOn.Peek() == def.Fuzzy &&
				st.CommaPeriodPage.Peek() == def.CommaPeriodPage && st.EnglishPunct.Peek() == def.EnglishPunctInZh &&
				st.AppAwareMode.Peek() == def.AppAwareMode
		}, func() {
			st.SchemeIdx.Set(prev.schemeIdx)
			st.FuzzyOn.Set(prev.fuzzy)
			st.CommaPeriodPage.Set(prev.paging)
			st.EnglishPunct.Set(prev.punct)
			st.AppAwareMode.Set(prev.mode)
		})
		st.ShowToast(i18n.T("Page defaults restored"), false)
	}
	settingsPageHeader(d, settingsPagePinyin, i18n.T("Pinyin & Keys"), i18n.T("Pinyin schemes, fuzzy matching and input habits."), changed, restore)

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

	settingsSection(d, i18n.T("Pinyin & Input"), func() {
		settingsResetRow(d, "scheme", i18n.T("Pinyin scheme"), i18n.T("Supports Full Pinyin and popular Shuangpin layouts."), func() bool { return st.SchemeIdx.Get() != IndexFromScheme(def.Scheme) }, func() {
			st.SchemeIdx.Set(IndexFromScheme(def.Scheme))
		}, func() {
			ui.Segmented(st.SchemeIdx, i18n.T("Full Pinyin"), i18n.T("Xiaohe"), i18n.T("ZRM"), i18n.T("Microsoft")).
				Key("settings-scheme").Label(i18n.T("Pinyin scheme")).
				Style(s.FontSize(tokens.Scaled(tokens.MetaSize)), s.NoShrink(true))
		})
		components.InsetDivider(d)
		settingsResetRow(d, "fuzzy", i18n.T("Fuzzy Pinyin"), i18n.T("Match z/zh, c/ch, s/sh, an/ang, en/eng, and in/ing automatically."), func() bool { return st.FuzzyOn.Get() != def.Fuzzy }, func() {
			st.FuzzyOn.Set(def.Fuzzy)
		}, func() {
			ui.Switch(st.FuzzyOn, "").Key("settings-fuzzy").Label(i18n.T("Fuzzy Pinyin")).Style(s.NoShrink(true))
		})
	})

	settingsSection(d, i18n.T("Keys & Behavior"), func() {
		settingsResetRow(d, "paging", i18n.T("Comma / Period paging"), i18n.T("Use , / . to flip candidate pages while composing (alongside - / =)."), func() bool { return st.CommaPeriodPage.Get() != def.CommaPeriodPage }, func() {
			st.CommaPeriodPage.Set(def.CommaPeriodPage)
		}, func() {
			ui.Switch(st.CommaPeriodPage, "").Key("settings-comma-page").Label(i18n.T("Comma / Period paging")).Style(s.NoShrink(true))
		})
		components.InsetDivider(d)
		settingsResetRow(d, "punct", i18n.T("English punctuation in Chinese mode"), i18n.T("Type half-width ASCII punctuation; toggle anytime with Ctrl + ."), func() bool { return st.EnglishPunct.Get() != def.EnglishPunctInZh }, func() {
			st.EnglishPunct.Set(def.EnglishPunctInZh)
		}, func() {
			ui.Switch(st.EnglishPunct, "").Key("settings-en-punct").Label(i18n.T("English punctuation in Chinese mode")).Style(s.NoShrink(true))
		})
		components.InsetDivider(d)
		settingsResetRow(d, "app-mode", i18n.T("Remember mode per app"), i18n.T("Keep English in terminals or editors while restoring Chinese in chat apps."), func() bool { return st.AppAwareMode.Get() != def.AppAwareMode }, func() {
			st.AppAwareMode.Set(def.AppAwareMode)
		}, func() {
			ui.Switch(st.AppAwareMode, "").Key("settings-app-aware").Label(i18n.T("Remember mode per app")).Style(s.NoShrink(true))
		})
	})
}

func viewPageCandidates(st *State, d tokens.Tokens, lang string) {
	def := settings.Default()
	changed := func() int {
		n := 0
		if st.LayoutIdx.Get() != 0 {
			n++
		}
		if st.PageSizeIdx.Get() != IndexFromPageSize(def.PageSize) {
			n++
		}
		if st.FontSizeIdx.Get() != IndexFromFontSize(def.FontSize) {
			n++
		}
		if st.CandidateTheme.Get() != settings.CandidateThemeDefault {
			n++
		}
		return n
	}
	restore := func() {
		prev := struct {
			layout, pageSize, fontSize int
			theme                      string
		}{st.LayoutIdx.Peek(), st.PageSizeIdx.Peek(), st.FontSizeIdx.Peek(), st.CandidateTheme.Peek()}
		st.LayoutIdx.Set(0)
		st.PageSizeIdx.Set(IndexFromPageSize(def.PageSize))
		st.FontSizeIdx.Set(IndexFromFontSize(def.FontSize))
		st.CandidateTheme.Set(settings.CandidateThemeDefault)
		st.beginUndo(func() bool {
			return st.LayoutIdx.Peek() == 0 && st.PageSizeIdx.Peek() == IndexFromPageSize(def.PageSize) &&
				st.FontSizeIdx.Peek() == IndexFromFontSize(def.FontSize) && st.CandidateTheme.Peek() == settings.CandidateThemeDefault
		}, func() {
			st.LayoutIdx.Set(prev.layout)
			st.PageSizeIdx.Set(prev.pageSize)
			st.FontSizeIdx.Set(prev.fontSize)
			st.CandidateTheme.Set(prev.theme)
		})
		st.ShowToast(i18n.T("Page defaults restored"), false)
	}
	settingsPageHeader(d, settingsPageCandidates, i18n.T("Candidates"), i18n.T("Candidate window preview, theme, layout and text size."), changed, restore)

	settingsSection(d, i18n.T("Candidate Preview"), func() {
		ui.Column().Key("appearance-preview").Style(
			s.Width(s.Fill), s.Padding(16, 14), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			renderLiveCandidatePreview(st, d)
		})
	})

	settingsSection(d, i18n.T("Candidate Theme"), func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 12), s.Gap(9)).Children(func() {
			ui.Text(i18n.T("Choose a candidate window theme. It only changes the candidate card; the app theme stays under Appearance mode.")).Style(
				s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text3), s.LineHeight(1.4),
			)
			ui.DynamicOn(func() string { return st.CandidateTheme.Get() }, func(selected string) {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Stretch)).Children(func() {
					for _, th := range candidateThemes() {
						theme := th
						active := selected == theme.ID
						btnStyle := s.Of(
							s.Grow(1), s.MinWidth(0), s.Padding(9), s.Gap(7), s.Align(s.Start),
							s.Radius(tokens.ControlRadius), s.Background(d.Canvas),
							s.BorderWidth(1), s.BorderColor(d.Line2),
							s.Hover(s.Background(d.HoverSurface)),
							motion.HoverOutTransition(),
						)
						if active {
							btnStyle = s.Of(btnStyle, s.Background(d.AccentSoft), s.BorderWidth(1), s.BorderColor(d.Accent))
						}
						btn := ui.ButtonBase().Key("settings-candidate-theme-" + theme.ID).
							Label(i18n.T("Candidate theme") + " " + i18n.T(theme.Label)).
							AccessSelected(active).Style(btnStyle).
							OnClick(func() { st.CandidateTheme.Set(theme.ID); st.ClearUndo() })
						btn.Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Start)).Children(func() {
								pal := theme.palette(d.Dark)
								ui.Column().Style(
									s.Width(s.Fill), s.Padding(7, 8), s.Radius(float32(min(theme.Radius, 12))),
									s.Background(pal.CardBg.styleColor()),
									s.BorderWidth(1), s.BorderColor(pal.Border.styleColor()),
									s.Align(s.Center), s.Justify(s.Center),
								).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Gap(3), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
										for i, word := range []string{"你好", "世界", "今天"} {
											wordStyle := s.Of(s.FontSize(11.5), s.TextColor(pal.Text.styleColor()), s.SingleLine(true), s.NoShrink(true))
											if i == 0 {
												wordStyle = s.Of(s.Padding(2, 5), s.Radius(float32(min(theme.PillRadius, 8))),
													s.Background(pal.ActiveBg.styleColor()),
													s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.TextActive.styleColor()),
													s.SingleLine(true), s.NoShrink(true))
											}
											ui.Text(word).Style(wordStyle)
										}
									})
								})
								ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
									if active {
										if svg := icons.Get("check"); svg != nil {
											ui.Icon(svg).Style(s.FontSize(tokens.IconSm), s.TextColor(d.Accent), s.NoShrink(true))
										}
									}
									ui.Text(i18n.T(theme.Label)).Style(
										s.FontSize(tokens.Scaled(tokens.BodySize)), s.FontWeight(600), s.TextColor(d.Text), s.SingleLine(true),
									)
								})
								ui.Text(i18n.T(theme.Description)).Style(
									s.FontSize(tokens.Scaled(11.5)), s.TextColor(d.Text3), s.LineHeight(1.35),
								)
							})
						})
					}
				})
			})
		})
	})

	settingsSection(d, i18n.T("Candidate Window"), func() {
		settingsResetRow(d, "layout", i18n.T("Layout"), i18n.T("Horizontal is compact; vertical fits more candidates cleanly."), func() bool { return st.LayoutIdx.Get() != 0 }, func() {
			st.LayoutIdx.Set(0)
		}, func() {
			ui.Segmented(st.LayoutIdx, i18n.T("Horizontal"), i18n.T("Vertical")).
				Key("settings-layout").Label(i18n.T("Layout")).
				Style(s.FontSize(tokens.Scaled(tokens.MetaSize)), s.NoShrink(true))
		})
		components.InsetDivider(d)
		settingsResetRow(d, "page-size", i18n.T("Candidates per page"), i18n.T("5 works best horizontally; 7 or 9 fits vertical layout."), func() bool { return st.PageSizeIdx.Get() != IndexFromPageSize(def.PageSize) }, func() {
			st.PageSizeIdx.Set(IndexFromPageSize(def.PageSize))
		}, func() {
			ui.Segmented(st.PageSizeIdx, "5", "7", "9").
				Key("settings-pagesize").Label(i18n.T("Candidates per page")).
				Style(s.FontSize(tokens.Scaled(tokens.MetaSize)), s.NoShrink(true))
		})
		components.InsetDivider(d)
		settingsResetRow(d, "font-size", i18n.T("Font size"), i18n.T("Adjust candidate reading size."), func() bool { return st.FontSizeIdx.Get() != IndexFromFontSize(def.FontSize) }, func() {
			st.FontSizeIdx.Set(IndexFromFontSize(def.FontSize))
		}, func() {
			ui.Segmented(st.FontSizeIdx, i18n.T("Small"), i18n.T("Medium"), i18n.T("Large")).
				Key("settings-fontsize").Label(i18n.T("Font size")).
				Style(s.FontSize(tokens.Scaled(tokens.MetaSize)), s.NoShrink(true))
		})
	})
}

func viewPageVoice(st *State, d tokens.Tokens, lang string) {
	settingsPageHeader(d, settingsPageVoice, i18n.T("Voice Input"), i18n.T("Offline speech model, dictation switch and hotkey."), func() int { return 0 }, nil)

	settingsSection(d, i18n.T("Voice Input"), func() {
		components.SettingRow(d, i18n.T("Offline speech model"), i18n.T("Download the offline speech model (~113 MB) once; recognition runs fully offline."), func() {
			type voiceModelKey struct{ downloading, ready, failed bool }
			ui.DynamicOn(func() voiceModelKey {
				return voiceModelKey{
					downloading: st.VoiceDownloading.Get(),
					ready:       st.VoiceReady.Get(),
					failed:      st.VoiceDownloadFailed.Get(),
				}
			}, func(k voiceModelKey) {
				if k.downloading {
					ui.Column().Style(s.Gap(5), s.Width(190), s.NoShrink(true)).Children(func() {
						ui.Text(st.VoiceStatus).Style(
							s.FontSize(tokens.Scaled(tokens.MetaSize)), s.FontFeatures("tnum"), s.TextColor(d.Text2), s.SingleLine(true),
						)
						components.ProgressBar(d, "settings-voice-progress", i18n.T("Downloading voice model"), st.VoiceProgress, d.Accent)
					})
					return
				}
				if k.ready {
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						if svg := icons.Get("check"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(tokens.IconSm), s.TextColor(d.Accent), s.NoShrink(true))
						}
						ui.Text(st.VoiceStatus).Style(
							s.FontSize(tokens.Scaled(tokens.MetaSize)), s.FontFeatures("tnum"), s.TextColor(d.Text2),
						)
					})
					return
				}
				ui.Column().Style(s.Gap(5), s.Align(s.End), s.NoShrink(true)).Children(func() {
					if k.failed {
						if msg := strings.TrimSpace(st.VoiceStatus.Peek()); msg != "" {
							ui.Text(msg).Style(
								s.FontSize(11.5), s.TextColor(d.Danger), s.LineHeight(1.35),
							)
						}
					}
					label := i18n.T("Download voice model")
					if k.failed {
						label = i18n.T("Retry download")
					}
					components.ActionButton(d, components.ButtonPrimary, "settings-voice-download", label, "download").
						OnClick(func() {
							if st.OnVoiceDownload != nil {
								st.OnVoiceDownload()
							}
						})
				})
			})
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Voice input"), i18n.T("Toggle recording from the tray or with the hotkey below; recognized text is typed straight into the active app."), func() {
			ui.Switch(st.VoiceEnabled, "").Key("settings-voice-enabled").Label(i18n.T("Voice input")).
				Disabled(func() bool { return !st.VoiceReady.Get() }).
				Style(s.NoShrink(true))
		})
		components.InsetDivider(d)
		components.SettingRow(d, i18n.T("Also copy transcripts"), i18n.T("Overwrite the system clipboard after typing the transcript, so clipboard managers such as Lite Clip can keep it. When off, text only goes to the active app."), func() {
			ui.Switch(st.VoiceCopyToClipboard, "").Key("settings-voice-copy").Label(i18n.T("Also copy transcripts")).
				Style(s.NoShrink(true))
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
	})
}

func viewPageDict(st *State, d tokens.Tokens, lang string) {
	settingsPageHeader(d, settingsPageDict, i18n.T("Personal Dictionary"), i18n.T("Learned words, TSV backup and the base language model."), func() int { return 0 }, nil)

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
}

func viewPageGeneral(st *State, d tokens.Tokens, lang string) {
	def := settings.Default()
	changed := func() int {
		if st.Language.Get() != def.Language {
			return 1
		}
		return 0
	}
	restore := func() {
		prev := st.Language.Peek()
		st.Language.Set(def.Language)
		resolved := i18n.Resolve(def.Language, st.SystemLanguages)
		i18n.SetLanguage(resolved)
		st.DisplayLang.Set(resolved)
		if st.OnLanguageChange != nil {
			st.OnLanguageChange(def.Language)
		}
		st.beginUndo(func() bool {
			return st.Language.Peek() == def.Language
		}, func() {
			st.Language.Set(prev)
			resolved := i18n.Resolve(prev, st.SystemLanguages)
			i18n.SetLanguage(resolved)
			st.DisplayLang.Set(resolved)
			if st.OnLanguageChange != nil {
				st.OnLanguageChange(prev)
			}
		})
		st.ShowToast(i18n.T("Page defaults restored"), false)
	}
	settingsPageHeader(d, settingsPageGeneral, i18n.T("General"), i18n.T("Language, startup and app behavior."), changed, restore)

	settingsSection(d, i18n.T("Language"), func() {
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
				st.ClearUndo()
			},
		})
	})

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
}

func viewPageAppearance(st *State, d tokens.Tokens, lang string) {
	def := settings.Default()
	changed := func() int {
		n := 0
		if st.ThemeMode.Get() != def.Theme {
			n++
		}
		if st.AccentColor.Get() != def.AccentColor {
			n++
		}
		if st.FontFamily.Get() != def.FontFamily {
			n++
		}
		return n
	}
	fontChoices := func() []string {
		var names []string
		for _, f := range ui.FontFamilies() {
			names = append(names, f.Name)
		}
		return kittheme.NormalizeFontChoices(st.FontFamily.Peek(), names)
	}
	restore := func() {
		prev := struct{ theme, accent, font string }{st.ThemeMode.Peek(), st.AccentColor.Peek(), st.FontFamily.Peek()}
		st.ThemeMode.Set(def.Theme)
		st.AccentColor.Set(def.AccentColor)
		st.FontFamily.Set(def.FontFamily)
		if st.OnThemeChange != nil {
			st.OnThemeChange(def.Theme)
		}
		st.beginUndo(func() bool {
			return st.ThemeMode.Peek() == def.Theme && st.AccentColor.Peek() == def.AccentColor && st.FontFamily.Peek() == def.FontFamily
		}, func() {
			st.ThemeMode.Set(prev.theme)
			st.AccentColor.Set(prev.accent)
			st.FontFamily.Set(prev.font)
			if st.OnThemeChange != nil {
				st.OnThemeChange(prev.theme)
			}
		})
		st.ShowToast(i18n.T("Page defaults restored"), false)
	}
	settingsPageHeader(d, settingsPageAppearance, i18n.T("Appearance"), i18n.T("App window theme. The candidate window theme is under Candidates."), changed, restore)

	settingsSection(d, i18n.T("Appearance mode"), func() {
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
				st.ClearUndo()
			},
		})
		components.InsetDivider(d)
		appearanceui.AccentPicker(appearanceui.AccentConfig{
			Tokens:  d,
			Lang:    lang,
			Current: func() string { return st.AccentColor.Peek() },
			Watch:   func() uint64 { return st.SettingsRev.Get() },
			OnApply: func(hex string) {
				st.AccentColor.Set(hex)
				st.ClearUndo()
			},
		})
		components.InsetDivider(d)
		appearanceui.FontPicker(appearanceui.FontConfig{
			Tokens:  d,
			Lang:    lang,
			Current: func() string { return st.FontFamily.Peek() },
			Choices: fontChoices(),
			Watch:   func() uint64 { return st.SettingsRev.Get() },
			OnApply: func(font string) {
				st.FontFamily.Set(font)
				st.ClearUndo()
			},
		})
	})

	settingsSection(d, i18n.T("Candidate Theme"), func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8)).Children(func() {
			ui.Text(i18n.T("Looking for candidate window colors? Change them under Candidates.")).Style(
				s.FontSize(tokens.Scaled(tokens.MetaSize)), s.TextColor(d.Text3), s.LineHeight(1.4),
			)
			components.ActionButton(d, components.ButtonSecondary, "settings-open-candidates", i18n.T("Candidates"), "sidebar").
				OnClick(func() {
					st.SettingsFocus.Set("")
					st.ClearUndo()
					st.ActiveTab.Set(settingsPageCandidates)
				})
		})
	})
}

func viewPageAbout(st *State, d tokens.Tokens, lang string) {
	settingsPageHeader(d, settingsPageAbout, i18n.T("About & Updates"), i18n.T("App updates, privacy and diagnostics."), func() int { return 0 }, nil)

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

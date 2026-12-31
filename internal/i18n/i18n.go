// Package i18n provides English-source-key bilingual localization backed by
// github.com/11ximi/lite-kit/i18n.
package i18n

import (
	"time"

	kiti18n "github.com/11ximi/lite-kit/i18n"
)

const (
	System  = kiti18n.System
	English = kiti18n.English
	Chinese = kiti18n.Chinese
)

var catalog = kiti18n.New(zhCN)

func SetLanguage(code string)                      { catalog.SetLanguage(code) }
func Language() string                             { return catalog.Language() }
func Resolve(setting string, pref []string) string { return kiti18n.Resolve(setting, pref) }
func NormalizeSetting(setting string) string       { return kiti18n.NormalizeSetting(setting) }
func T(text string) string                         { return catalog.T(text) }
func Tf(format string, args ...any) string         { return catalog.Tf(format, args...) }
func N(text string) string                         { return catalog.N(text) }
func Translate(lang, text string) string           { return catalog.Translate(lang, text) }
func Ago(t, now time.Time) string                  { return catalog.Ago(t, now) }
func Has(key string) bool                          { return catalog.Has(key) }

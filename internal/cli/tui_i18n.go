package cli

import (
	"fmt"
	"os"
	"strings"
)

// loc is the interactive screen's language. Its zero value is English, so
// a model built without one (as every test does) reads exactly as before.
//
// Copy is written in English at the call site and looked up in zhCatalog
// by that English text, gettext style, so the code still reads as the
// screen does and a change to the English copy shows up as a missing
// translation instead of a stale one. TestZHCatalogComplete parses this
// package and fails on any T, Tf or Tn call whose text is not a literal, any
// literal without a Chinese entry, any entry no call uses, and any entry
// whose format verbs differ from its English.
type loc struct{ lang string }

func newLoc(lang string) loc { return loc{lang: normalizeUILang(lang)} }

// zh reports whether the screen is in Simplified Chinese.
func (l loc) zh() bool { return l.lang == UILangZH }

// code is UILangEN or UILangZH, as withUILang takes.
func (l loc) code() string {
	if l.zh() {
		return UILangZH
	}
	return UILangEN
}

// other is the language L switches to.
func (l loc) other() loc {
	if l.zh() {
		return loc{lang: UILangEN}
	}
	return loc{lang: UILangZH}
}

// native is the language's own name, as a user who reads only it would
// look for it: "English", "中文".
func (l loc) native() string {
	if l.zh() {
		return "中文"
	}
	return "English"
}

// registerZH adds entries to zhCatalog. Screens that keep their Chinese in
// a file of their own (tui_i18n_zh_<stream>.go) call it from init, so
// parallel work never edits the one catalog file. An English key already
// there with a different translation is a programming error and panics;
// the same pair twice is harmless. TestZHCatalogComplete checks the merged
// map like any other entry.
func registerZH(entries map[string]string) {
	for en, zh := range entries {
		if old, ok := zhCatalog[en]; ok && old != zh {
			panic(fmt.Sprintf("registerZH: %q already translated as %q, not %q", en, old, zh))
		}
		zhCatalog[en] = zh
	}
}

// T is s in the screen's language; s must be a literal.
func (l loc) T(s string) string {
	if l.zh() {
		if z, ok := zhCatalog[s]; ok {
			return z
		}
	}
	return s
}

// Tf formats args into format in the screen's language. A translation may
// reorder them with explicit indexes (%[2]s).
func (l loc) Tf(format string, a ...any) string { return fmt.Sprintf(l.T(format), a...) }

// Tn is Tf with English's singular when n is 1. Chinese has one form, keyed
// by the plural: Tn(n, "%d chat", "%d chats", n).
func (l loc) Tn(n int, one, many string, a ...any) string {
	if l.zh() {
		if z, ok := zhCatalog[many]; ok {
			return fmt.Sprintf(z, a...)
		}
	}
	if n == 1 {
		return fmt.Sprintf(one, a...)
	}
	return fmt.Sprintf(many, a...)
}

// langSource says where the screen's language came from.
type langSource string

const (
	langFromFlag   langSource = "--lang"
	langFromEnv    langSource = "$CHATVAULT_LANG"
	langFromPref   langSource = "saved"
	langFromLocale langSource = "locale"
	langDefault    langSource = "default"
)

// resolveUILang picks the screen's language: --lang, then $CHATVAULT_LANG,
// then the choice saved in the vault (L saves it), then the system locale
// ($LC_ALL, $LC_MESSAGES, $LANG, in POSIX order), else English. Explicit
// overrides beat the saved choice so a script or a one-off run can force a
// language without changing it; the saved choice beats the locale because
// the user picked it on this vault. An unknown value at any step is
// skipped, not taken as English.
func resolveUILang(flag string, getenv func(string) string, saved string, hasSaved bool) (string, langSource) {
	if lang, ok := knownUILang(flag); ok {
		return lang, langFromFlag
	}
	if lang, ok := knownUILang(getenv("CHATVAULT_LANG")); ok {
		return lang, langFromEnv
	}
	if lang, ok := knownUILang(saved); ok && hasSaved {
		return lang, langFromPref
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := getenv(k); v != "" {
			// The first one set decides, as in POSIX: LC_ALL=C means C.
			if localeIsZH(v) {
				return UILangZH, langFromLocale
			}
			return UILangEN, langFromLocale
		}
	}
	return UILangEN, langDefault
}

// knownUILang reads an explicit language choice: en, zh, or a locale tag
// such as zh_CN.UTF-8 or en-US.
func knownUILang(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case s == "":
		return "", false
	case localeIsZH(s):
		return UILangZH, true
	case s == "en" || strings.HasPrefix(s, "en_") || strings.HasPrefix(s, "en-"):
		return UILangEN, true
	}
	return "", false
}

// localeIsZH reports a Chinese locale tag. Traditional-script locales
// (zh_TW, zh_HK, zh-Hant) get Simplified Chinese too, the closest the
// screen offers.
func localeIsZH(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "zh" || strings.HasPrefix(s, "zh_") || strings.HasPrefix(s, "zh-") || strings.HasPrefix(s, "zh.")
}

// getenv is os.Getenv unless the App was given another (tests).
func (app *App) getenv(k string) string {
	if app.Getenv != nil {
		return app.Getenv(k)
	}
	return os.Getenv(k)
}

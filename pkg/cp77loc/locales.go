package cp77loc

import (
	"fmt"
	"maps"
	"slices"
)

const defaultSourceLocale = "ru-ru"

// TextLocale describes an official text language. GameLocale is the stock
// localization directory; XLIFFLanguage is the language tag used in exports.
// Base and PhantomLiberty describe current Windows distribution support,
// independent of which archives an individual install or manifest contains.
type TextLocale struct {
	GameLocale, XLIFFLanguage, Name string
	Base, PhantomLiberty            bool
}

// Verified against the Windows Steam file lists for depots 1091501 and
// 2138330 and the REDmodding internal locale naming guide. Both depots
// currently ship all 19 text languages using the same archive suffixes.
var stockLocales = map[string]struct{ language, suffix, name string }{
	"ar-ar": {"ar", "ar", "Arabic"},
	"cz-cz": {"cs", "cs", "Czech"},
	"de-de": {"de", "de", "German"},
	"en-us": {"en", "en", "English"},
	"es-es": {"es-ES", "es-es", "Spanish (Spain)"},
	"es-mx": {"es-MX", "es-mx", "Spanish (Latin America)"},
	"fr-fr": {"fr", "fr", "French"},
	"hu-hu": {"hu", "hu", "Hungarian"},
	"it-it": {"it", "it", "Italian"},
	"jp-jp": {"ja", "ja", "Japanese"},
	"kr-kr": {"ko", "ko", "Korean"},
	"pl-pl": {"pl", "pl", "Polish"},
	"pt-br": {"pt-BR", "pt", "Portuguese (Brazil)"},
	"ru-ru": {"ru", "ru", "Russian"},
	"th-th": {"th", "th", "Thai"},
	"tr-tr": {"tr", "tr", "Turkish"},
	"ua-ua": {"uk", "ua", "Ukrainian"},
	"zh-cn": {"zh-CN", "zh-cn", "Chinese (Simplified)"},
	"zh-tw": {"zh-TW", "zh-tw", "Chinese (Traditional)"},
}

// TextLocaleCatalog lists stock text languages in game locale order. Each
// entry can be selected as the translation source.
func TextLocaleCatalog() []TextLocale {
	locales := make([]TextLocale, 0, len(stockLocales))
	for _, code := range slices.Sorted(maps.Keys(stockLocales)) {
		spec := stockLocales[code]
		locales = append(locales, TextLocale{
			GameLocale: code, XLIFFLanguage: spec.language, Name: spec.name,
			Base: true, PhantomLiberty: true,
		})
	}
	return locales
}

// ReferenceLanguages lists official reference choices other than sourceLocale.
// An empty sourceLocale defaults to Russian.
func ReferenceLanguages(sourceLocale string) ([]TextLocale, error) {
	source, err := sourceTextLocale(sourceLocale)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(TextLocaleCatalog(), func(locale TextLocale) bool { return locale.GameLocale == source }), nil
}

// ReplacementSlots lists official locales supported by the archive build path.
// Build can replace the source slot itself or port into any of the stock
// localization slots listed here; the required stock JSON must be available.
func ReplacementSlots() []TextLocale {
	return TextLocaleCatalog()
}

func sourceTextLocale(locale string) (string, error) {
	if locale == "" {
		locale = defaultSourceLocale
	}
	if _, ok := stockLocales[locale]; !ok {
		return "", fmt.Errorf("unsupported Cyberpunk source locale %q", locale)
	}
	return locale, nil
}

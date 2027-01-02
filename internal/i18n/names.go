// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package i18n

import "strings"

// Name is a language as people say it: in English and in itself.
type Name struct {
	Tag          Locale
	English, Own string
}

// names are the languages offered by name. It is a list to choose from and not
// a limit: every tag ParseLocale understands may be written instead.
var names = []Name{
	{"ar", "Arabic", "العربية"}, {"bn", "Bengali", "বাংলা"}, {"bg", "Bulgarian", "Български"},
	{"ca", "Catalan", "Català"}, {"zh-Hans", "Chinese, simplified", "简体中文"}, {"zh-Hant", "Chinese, traditional", "繁體中文"},
	{"hr", "Croatian", "Hrvatski"}, {"cs", "Czech", "Čeština"}, {"da", "Danish", "Dansk"}, {"nl", "Dutch", "Nederlands"},
	{"en", "English", "English"}, {"et", "Estonian", "Eesti"}, {"fi", "Finnish", "Suomi"}, {"fr", "French", "Français"},
	{"de", "German", "Deutsch"}, {"el", "Greek", "Ελληνικά"}, {"gu", "Gujarati", "ગુજરાતી"}, {"he", "Hebrew", "עברית"},
	{"hi", "Hindi", "हिन्दी"}, {"hu", "Hungarian", "Magyar"}, {"id", "Indonesian", "Bahasa Indonesia"}, {"ga", "Irish", "Gaeilge"},
	{"it", "Italian", "Italiano"}, {"ja", "Japanese", "日本語"}, {"ko", "Korean", "한국어"}, {"lv", "Latvian", "Latviešu"},
	{"lt", "Lithuanian", "Lietuvių"}, {"ms", "Malay", "Bahasa Melayu"}, {"mr", "Marathi", "मराठी"}, {"ne", "Nepali", "नेपाली"},
	{"nb", "Norwegian", "Norsk bokmål"}, {"fa", "Persian", "فارسی"}, {"pl", "Polish", "Polski"}, {"pt", "Portuguese", "Português"},
	{"pt-BR", "Portuguese, Brazil", "Português do Brasil"}, {"pa", "Punjabi", "ਪੰਜਾਬੀ"}, {"ro", "Romanian", "Română"},
	{"ru", "Russian", "Русский"}, {"sr", "Serbian", "Српски"}, {"sk", "Slovak", "Slovenčina"}, {"sl", "Slovenian", "Slovenščina"},
	{"es", "Spanish", "Español"}, {"sw", "Swahili", "Kiswahili"}, {"sv", "Swedish", "Svenska"}, {"ta", "Tamil", "தமிழ்"},
	{"te", "Telugu", "తెలుగు"}, {"th", "Thai", "ไทย"}, {"tr", "Turkish", "Türkçe"}, {"uk", "Ukrainian", "Українська"},
	{"ur", "Urdu", "اردو"}, {"vi", "Vietnamese", "Tiếng Việt"}, {"cy", "Welsh", "Cymraeg"},
}

// Names are the languages to offer, in the order of the English alphabet.
func Names() []Name { return names }

// named is the language somebody wrote by its name, in English or in itself.
func named(s string) (Locale, bool) {
	for _, n := range names {
		if strings.EqualFold(s, n.English) || strings.EqualFold(s, n.Own) {
			return n.Tag, true
		}
	}
	return "", false
}

// Called is what a language is called, or its tag where it has no name here.
func (l Locale) Called() string {
	for _, n := range names {
		if n.Tag == l {
			return n.English
		}
	}
	for _, n := range names {
		if base, region, cut := strings.Cut(string(l), "-"); cut && string(n.Tag) == base {
			return n.English + " (" + region + ")"
		}
	}
	return string(l)
}

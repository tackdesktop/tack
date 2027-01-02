package core

import "strings"

// Language is one a message can be translated into: its code, and its name in English.
type Language struct{ Code, Name string }

// Languages are those the services that translate have in common, by name.
var Languages = []Language{
	{"ar", "Arabic"}, {"bg", "Bulgarian"}, {"ca", "Catalan"}, {"zh-Hans", "Chinese (Simplified)"}, {"zh-Hant", "Chinese (Traditional)"}, {"hr", "Croatian"},
	{"cs", "Czech"}, {"da", "Danish"}, {"nl", "Dutch"}, {"en", "English"}, {"et", "Estonian"}, {"fi", "Finnish"}, {"fr", "French"}, {"de", "German"},
	{"el", "Greek"}, {"he", "Hebrew"}, {"hi", "Hindi"}, {"hu", "Hungarian"}, {"id", "Indonesian"}, {"it", "Italian"}, {"ja", "Japanese"}, {"ko", "Korean"},
	{"lv", "Latvian"}, {"lt", "Lithuanian"}, {"ms", "Malay"}, {"nb", "Norwegian"}, {"pl", "Polish"}, {"pt", "Portuguese"}, {"ro", "Romanian"}, {"ru", "Russian"},
	{"sr", "Serbian"}, {"sk", "Slovak"}, {"sl", "Slovenian"}, {"es", "Spanish"}, {"sv", "Swedish"}, {"th", "Thai"}, {"tr", "Turkish"}, {"uk", "Ukrainian"},
	{"ur", "Urdu"}, {"vi", "Vietnamese"},
}

// LanguageOf is the one of Languages that code is, as "pt" for "pt-BR".
func LanguageOf(code string) (Language, bool) {
	code = strings.ToLower(strings.ReplaceAll(code, "_", "-"))
	base, rest, _ := strings.Cut(code, "-")
	switch base {
	case "zh":
		base = "zh-hans"
		for _, p := range strings.Split(rest, "-") {
			if p == "hant" || p == "tw" || p == "hk" || p == "mo" || p == "cht" {
				base = "zh-hant"
			}
		}
	case "no", "nn":
		base = "nb"
	case "iw":
		base = "he"
	case "in":
		base = "id"
	}
	for _, l := range Languages {
		if strings.ToLower(l.Code) == base {
			return l, true
		}
	}
	return Language{}, false
}

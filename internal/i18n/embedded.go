package i18n

import (
	"embed"
	"encoding/json"
	"log"
	"sort"
	"strings"
	"sync"
)

// Tack's own translations: one flat file per language, the English text as it
// is in the source to its translation. A language with a file here needs no
// download, and a text it lacks shows in English. docs/TRANSLATING.md says how
// to add one.

//go:embed locales/*.json
var localeFiles embed.FS

var (
	ownMu   sync.Mutex
	ownText = map[string]map[string]string{}
)

// Embedded lists the languages that come with the app, English included.
func Embedded() []string {
	out := []string{EnUS}
	files, _ := localeFiles.ReadDir("locales")
	for _, f := range files {
		out = append(out, strings.TrimSuffix(f.Name(), ".json"))
	}
	sort.Strings(out)
	return out
}

// own is loc's translations, nil when the app has none.
func own(loc string) map[string]string {
	ownMu.Lock()
	defer ownMu.Unlock()
	if m, ok := ownText[loc]; ok {
		return m
	}
	var m map[string]string
	if b, err := localeFiles.ReadFile("locales/" + loc + ".json"); err == nil {
		if err := json.Unmarshal(b, &m); err != nil {
			log.Printf("i18n: %s: %v", loc, err)
			m = nil
		}
	}
	ownText[loc] = m
	return m
}

// Missing, when set, hears each text the active language lacks (tests).
var Missing func(src string)

// L is a text of the interface that belongs to none of Slack's namespaces, in
// the active language. What isn't known, somebody's own words among it, comes
// back as it is.
func L(src string) string {
	s := cur.Load()
	if t, ok := s.own[src]; ok && !strings.Contains(t, "{") {
		return s.branded(t)
	}
	if Missing != nil && s.own != nil {
		Missing(src)
	}
	return src
}

// F is L with {name}s in it: F("Added {name} to VIPs", "name", n).
func F(src string, args ...any) string { return T("", src, args...) }

// Phrase is L for what may be somebody's words: only a text of three words or
// more, which nobody writes by chance just as the interface does.
func Phrase(src string) string {
	s := cur.Load()
	if s.own == nil || len(src) < 8 {
		return src
	}
	if i := strings.IndexByte(src[1:], ' '); i < 0 || strings.IndexByte(strings.TrimRight(src[i+2:], " "), ' ') < 0 {
		return src
	}
	return L(src)
}

// Nearest is the language that comes with the app and is closest to want, a
// system's language: the same one, else another of its family, else English.
func Nearest(want string) string {
	all := Embedded()
	for _, l := range all {
		if strings.EqualFold(l, want) {
			return l
		}
	}
	family, _, _ := strings.Cut(want, "-")
	for _, l := range all {
		if f, _, _ := strings.Cut(l, "-"); l != EnUS && strings.EqualFold(f, family) {
			return l
		}
	}
	return EnUS
}

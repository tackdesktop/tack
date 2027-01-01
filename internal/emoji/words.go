package emoji

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/json"
	"sync"
)

// words.<locale>.json.gz is what each standard emoji is called in a language,
// from Unicode's CLDR annotations (THIRD_PARTY_NOTICES.md): one row per emoji,
// [name, word...], the emoji's own name first. A word may be a few of them
// ("chorando de rir").
//
//go:embed words.*.json.gz
var wordFiles embed.FS

var (
	wordsMu sync.Mutex
	wordsIn = map[string]map[string][]string{}
)

// Words are the words for every standard emoji in locale, by primary name;
// nil when the app has none for it.
func Words(locale string) map[string][]string {
	wordsMu.Lock()
	defer wordsMu.Unlock()
	if m, ok := wordsIn[locale]; ok {
		return m
	}
	m := readWords(locale)
	wordsIn[locale] = m
	return m
}

func readWords(locale string) map[string][]string {
	raw, err := wordFiles.ReadFile("words." + locale + ".json.gz")
	if err != nil {
		return nil
	}
	r, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	var rows [][]string
	if json.NewDecoder(r).Decode(&rows) != nil {
		return nil
	}
	m := make(map[string][]string, len(rows))
	for _, row := range rows {
		if len(row) > 1 {
			m[row[0]] = row[1:]
		}
	}
	for name, more := range moreWords[locale] {
		if has := m[name]; len(has) > 0 { // the first is its name
			m[name] = append(has[:len(has):len(has)], more...)
		}
	}
	return m
}

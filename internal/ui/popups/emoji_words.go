package popups

import (
	"sort"
	"strings"
	"sync"

	"github.com/some-du6e/clack/internal/acrank"
	"github.com/some-du6e/clack/internal/emoji"
	"github.com/some-du6e/clack/internal/i18n"
)

// epWords are the standard emoji's words in a language, for both searches:
// ":festa" finds :tada: when the app speaks Portuguese.
type epWords struct {
	of   [][]string // by id; folded, "_" between the words of one
	rows []epWordRow
}

type epWordRow struct {
	word string
	id   int32
	tag  bool // about the emoji, not its name
}

type epWordsKey struct {
	std    *epStdTable
	locale string
}

var (
	epWordsMu sync.Mutex
	epWordsIn = map[epWordsKey]*epWords{}
)

// words are the table's in the language in use; nil without any.
func (t *epStdTable) words() *epWords {
	k := epWordsKey{t, i18n.Locale()}
	epWordsMu.Lock()
	defer epWordsMu.Unlock()
	if w, ok := epWordsIn[k]; ok {
		return w
	}
	var w *epWords
	if m := emoji.Words(k.locale); m != nil {
		w = &epWords{of: make([][]string, len(t.names))}
		for id, ns := range t.names {
			for i, word := range m[ns[0]] {
				f := epWordFold(word)
				w.of[id] = append(w.of[id], f)
				w.rows = append(w.rows, epWordRow{f, int32(id), i > 0})
			}
		}
		// as the names go, the shortest first; the same word is on many: the best known first
		sort.SliceStable(w.rows, func(i, j int) bool {
			a, b := &w.rows[i], &w.rows[j]
			if len(a.word) != len(b.word) {
				return len(a.word) < len(b.word)
			}
			return emoji.Seldom(t.names[a.id][0]) < emoji.Seldom(t.names[b.id][0])
		})
	}
	epWordsIn[k] = w
	return w
}

func epWordFold(s string) string {
	return strings.ReplaceAll(acrank.Fold(strings.TrimSpace(s)), " ", "_")
}

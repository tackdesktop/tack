package demo

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/some-du6e/clack/internal/slack"
)

// What is written in the search box, and whether a message answers it.

type searchQuery struct {
	text       string   // the words as typed, for the service
	terms, not []string // folded: no case, no accents
	in, from   []string // any of each
	conds      []cond
	exact      bool      // whole words
	from0, to0 time.Time // from0 <= the message < to0, when set
	scene      *scene    // what conds are about, when there are any
}

// ask is the query as the service takes it.
func (o searchQuery) ask() Ask {
	a := Ask{Text: o.text, In: o.in, From: o.from, Since: o.from0, Until: o.to0}
	if o.exact {
		words := searchTokens(o.text)
		for i, t := range words {
			if !strings.Contains(t, `"`) {
				words[i] = `"` + t + `"`
			}
		}
		a.Text = strings.Join(words, " ")
	}
	if len(a.In) == 0 && !a.empty() {
		a.In = o.scene.shared(o.conds)
	}
	return a
}

// searchTokens splits a query at spaces outside quotes.
func searchTokens(q string) []string {
	quoted := false
	return strings.FieldsFunc(q, func(r rune) bool {
		if r == '"' || r == '\u201c' || r == '\u201d' {
			quoted = !quoted
		}
		return !quoted && unicode.IsSpace(r)
	})
}

var refName = regexp.MustCompile(`(<[#@][A-Za-z0-9]+)\|[^>]*>`)

func (w *World) parseQuery(q string) searchQuery {
	var o searchQuery
	q = refName.ReplaceAllString(q, "$1>") // a name may have spaces
	ref := func(v string) string {
		v = strings.Trim(v, "<>")
		v = strings.TrimLeft(v, "#@")
		id, _, _ := strings.Cut(v, "|")
		return id
	}
	var words []string
	who := func(v string) string {
		id := ref(strings.Trim(v, "\"\u201c\u201d"))
		if strings.EqualFold(id, "me") {
			return SelfID
		}
		return w.named(id)
	}
	for _, t := range searchTokens(q) {
		neg := strings.HasPrefix(t, "-") && len(t) > 1
		if neg {
			t = t[1:]
		}
		if k, v, ok := strings.Cut(t, ":"); ok && !strings.HasPrefix(t, `"`) {
			switch k = strings.ToLower(k); k {
			case "in":
				id := ref(v)
				var two string // the conversation with somebody
				name := strings.TrimLeft(v, "\"\u201c<")
				p, channel := "", ""
				if !strings.HasPrefix(name, "#") {
					p = who(v)
				}
				w.mu.Lock()
				for _, c := range w.convs {
					if c.Name == id && !strings.HasPrefix(name, "@") {
						channel = c.ID
					}
					if c.IsIM && p != "" && c.User == p {
						two = c.ID
					}
				}
				w.mu.Unlock()
				id = orStr(channel, orStr(two, id))
				if neg {
					o.conds = append(o.conds, cond{k, id, true})
				} else {
					o.in = append(o.in, id)
				}
				continue
			case "from":
				if neg {
					o.conds = append(o.conds, cond{k, who(v), true})
				} else {
					o.from = append(o.from, who(v))
				}
				continue
			case "with", "to", "dm", "creator":
				o.conds = append(o.conds, cond{k, who(v), neg})
				continue
			case "is", "has", "hasmy", "type", "threads":
				if v != "" {
					o.conds = append(o.conds, cond{k, strings.ToLower(v), neg})
				}
				continue
			case "before", "after", "on", "during":
				o.when(k, v, time.Now())
				continue
			}
		}
		raw := strings.Trim(t, "\"\u201c\u201d")
		if raw == "" {
			continue
		}
		if neg {
			o.not = append(o.not, foldText(raw))
		} else {
			o.terms, words = append(o.terms, foldText(raw)), append(words, t)
		}
	}
	o.text = strings.Join(words, " ")
	if len(o.conds) > 0 {
		o.scene = w.sceneOf(o.conds)
	}
	return o
}

// when narrows the query to a modifier's days.
func (o *searchQuery) when(k, v string, now time.Time) {
	from, to, ok := searchDays(v, now)
	if !ok {
		return
	}
	switch k {
	case "before":
		from, to = time.Time{}, from
	case "after":
		from, to = to, time.Time{}
	}
	if !from.IsZero() && from.After(o.from0) {
		o.from0 = from
	}
	if !to.IsZero() && (o.to0.IsZero() || to.Before(o.to0)) {
		o.to0 = to
	}
}

var searchMonths = [12][]string{{"january", "jan", "janeiro"}, {"february", "feb", "fevereiro", "fev"}, {"march", "mar", "marco"}, {"april", "apr", "abril", "abr"},
	{"may", "maio", "mai"}, {"june", "jun", "junho"}, {"july", "jul", "julho"}, {"august", "aug", "agosto", "ago"}, {"september", "sep", "setembro", "set"},
	{"october", "oct", "outubro", "out"}, {"november", "nov", "novembro"}, {"december", "dec", "dezembro", "dez"}}

// searchDays is the span a date names: a day, a month or a year.
func searchDays(v string, now time.Time) (from, to time.Time, ok bool) {
	v = foldText(strings.Trim(v, `"`))
	y, m, d := now.Date()
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, now.Location()) }
	switch v {
	case "today", "hoje":
		return day(y, m, d), day(y, m, d+1), true
	case "yesterday", "ontem":
		return day(y, m, d-1), day(y, m, d), true
	case "week", "semana":
		return day(y, m, d-6), day(y, m, d+1), true
	case "month", "mes":
		return day(y, m, 1), day(y, m+1, 1), true
	case "year", "ano":
		return day(y, 1, 1), day(y+1, 1, 1), true
	}
	for i, names := range searchMonths {
		for _, n := range names {
			if v != n {
				continue
			}
			mo := time.Month(i + 1)
			if mo > m { // the last one there was
				y--
			}
			return day(y, mo, 1), day(y, mo+1, 1), true
		}
	}
	for _, f := range []struct {
		layout  string
		y, m, d int
	}{{"2006-01-02", 0, 0, 1}, {"02/01/2006", 0, 0, 1}, {"2006-01", 0, 1, 0}, {"2006", 1, 0, 0}} {
		if t, err := time.ParseInLocation(f.layout, v, now.Location()); err == nil {
			return t, t.AddDate(f.y, f.m, f.d), true
		}
	}
	return from, to, false
}

func (o searchQuery) match(h searchHit) bool {
	if len(o.in) > 0 && !hasStr(o.in, h.ch) {
		return false
	}
	if len(o.from) > 0 && !hasStr(o.from, h.m.User) {
		return false
	}
	if !o.from0.IsZero() || !o.to0.IsZero() {
		sec, _ := strconv.ParseFloat(h.m.TS, 64)
		at := time.Unix(int64(sec), 0)
		if at.Before(o.from0) || !o.to0.IsZero() && !at.Before(o.to0) {
			return false
		}
	}
	if !o.scene.match(o.conds, h) {
		return false
	}
	if len(o.terms)+len(o.not) > 0 {
		text := h.m.Text
		for _, a := range h.m.Attachments { // an app's message may be only a card
			text += "\n" + a.Title + "\n" + a.Text
		}
		text = foldText(text)
		for _, t := range o.terms {
			if !h.remote && !o.says(text, t) {
				return false
			}
		}
		for _, t := range o.not {
			if o.says(text, t) {
				return false
			}
		}
	}
	return len(o.terms) > 0 || len(o.in) > 0 || len(o.from) > 0 || len(o.conds) > 0 || !o.from0.IsZero() || !o.to0.IsZero()
}

// says is whether t is in text, as a word of its own when whole words were
// asked for.
func (o searchQuery) says(text, t string) bool {
	if !o.exact {
		return strings.Contains(text, t)
	}
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for at := 0; ; {
		i := strings.Index(text[at:], t)
		if i < 0 {
			return false
		}
		i += at
		before, _ := utf8.DecodeLastRuneInString(text[:i])
		after, _ := utf8.DecodeRuneInString(text[i+len(t):])
		if !letter(before) && !letter(after) {
			return true
		}
		_, n := utf8.DecodeRuneInString(text[i:])
		at = i + n
	}
}

// hasKind is has:k. known is false for a kind that nothing here has.
func hasKind(m slack.Message, k string) (yes, known bool) {
	switch k {
	case "link", "url":
		return strings.Contains(m.Text, "<http") || strings.Contains(m.Text, "http://") || strings.Contains(m.Text, "https://"), true
	case "file":
		return len(m.Files) > 0, true
	case "image":
		for _, f := range m.Files {
			if strings.HasPrefix(f.Mimetype, "image/") {
				return true, true
			}
		}
		return false, true
	case "pin":
		return m.PinnedInfo != nil, true
	case "reaction":
		return len(m.Reactions) > 0, true
	}
	if name := strings.Trim(k, ":"); name != k {
		for _, r := range m.Reactions {
			if base, _, _ := strings.Cut(r.Name, "::"); base == name {
				return true, true
			}
		}
		return false, true
	}
	return false, false
}

// foldText is s without case or accents, one rune for each of s's.
func foldText(s string) string {
	plain := true
	for i := 0; i < len(s) && plain; i++ {
		plain = s[i] < 0x80
	}
	if plain {
		return strings.ToLower(s)
	}
	return strings.Map(foldRune, s)
}

func foldRune(r rune) rune {
	if r >= 0x80 {
		var b [4]byte
		if d := norm.NFD.PropertiesString(string(r)).Decomposition(); len(d) > 0 {
			for _, base := range string(append(b[:0], d...)) {
				r = base
				break
			}
		}
	}
	return unicode.ToLower(r)
}

// hlTerms marks where the terms are in text, the first of each.
func hlTerms(text string, terms []string) string {
	rs := []rune(text)
	low := []rune(foldText(text))
	if len(low) != len(rs) {
		return text
	}
	type span struct{ from, to int }
	var spans []span
	for _, t := range terms {
		i := strings.Index(string(low), t)
		if t == "" || i < 0 {
			continue
		}
		from := len([]rune(string(low)[:i]))
		s := span{from, from + len([]rune(t))}
		clash := false
		for _, o := range spans {
			clash = clash || s.from < o.to && o.from < s.to
		}
		if !clash {
			spans = append(spans, s)
		}
	}
	if len(spans) == 0 {
		return text
	}
	var out strings.Builder
	for i, r := range rs {
		for _, s := range spans {
			if s.to == i {
				out.WriteString("")
			}
		}
		for _, s := range spans {
			if s.from == i {
				out.WriteString("")
			}
		}
		out.WriteRune(r)
	}
	for _, s := range spans {
		if s.to == len(rs) {
			out.WriteString("")
		}
	}
	return out.String()
}

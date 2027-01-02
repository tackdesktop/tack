package slack

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Said is what a message says, in words to compare with another's: its blocks without the
// message it answers, or its text when it has none.
func Said(text string, blocks json.RawMessage) string {
	if answers, rest := CutQuote(blocks); answers != "" {
		blocks = rest
	}
	var all []any
	if json.Unmarshal(blocks, &all) != nil || len(all) == 0 {
		return strings.Join(strings.Fields(text), " ")
	}
	var b strings.Builder
	for _, block := range all {
		say(&b, block)
		b.WriteByte(' ')
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func say(b *strings.Builder, v any) {
	el, _ := v.(map[string]any)
	if inside, ok := el["elements"].([]any); ok {
		for _, e := range inside {
			say(b, e)
			if in, _ := e.(map[string]any); in["elements"] != nil { // a line, or an item of a list
				b.WriteByte(' ')
			}
		}
		return
	}
	if rows, ok := el["rows"].([]any); ok { // a table's
		for _, r := range rows {
			cells, _ := r.([]any)
			for _, c := range cells {
				say(b, c)
				b.WriteByte(' ')
			}
		}
		return
	}
	if name, ok := el["name"].(string); ok && el["type"] == "emoji" {
		b.WriteString(":" + name + ":") // no part of a word it is next to
		return
	}
	for _, key := range []string{"text", "url", "user_id", "usergroup_id", "channel_id", "range"} {
		switch s := el[key].(type) {
		case string:
			b.WriteString(s)
		case map[string]any: // a title's
			say(b, s)
		}
	}
}

// Unnamed are blocks, or attachments with blocks, with no block_id, which is another each
// time they are made: two that are the same are equal.
func Unnamed(raw json.RawMessage) string {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			delete(v, "block_id")
			walk(v["blocks"])
		}
	}
	walk(v)
	out, _ := json.Marshal(v)
	return string(out)
}

// Within reports whether whole has part in it, from the start of a word to the end of one.
func Within(part, whole string) bool {
	first, _ := utf8.DecodeRuneInString(part)
	last, _ := utf8.DecodeLastRuneInString(part)
	joined := func(a, b rune) bool { return inWord(a) && inWord(b) }
	for from := 0; part != ""; {
		i := strings.Index(whole[from:], part)
		if i < 0 {
			break
		}
		i += from
		before, _ := utf8.DecodeLastRuneInString(whole[:i])
		after, _ := utf8.DecodeRuneInString(whole[i+len(part):])
		if !joined(before, first) && !joined(last, after) {
			return true
		}
		_, n := utf8.DecodeRuneInString(whole[i:])
		from = i + n
	}
	return false
}

func inWord(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r))
}

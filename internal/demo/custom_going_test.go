package demo

import (
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

// What didn't arrive as the app closed is a draft of its words: what it answered isn't one of them.
func TestDraftOfAnAnswer(t *testing.T) {
	quote := slack.QuoteBlock("1700000000.000100", "Ana", "what she said")
	words := draftBlocks(slack.Message{Text: "mine"})
	for what, c := range map[string]struct {
		m    slack.Message
		want string
	}{
		"with words":       {slack.Message{Text: "mine", Blocks: slack.WithQuote(quote, words)}, string(words)},
		"with only a file": {slack.Message{Blocks: slack.WithQuote(quote, nil)}, "[]"},
		"without blocks":   {slack.Message{Text: "mine", Blocks: slack.WithQuote(quote, nil)}, string(words)},
	} {
		if got := string(newGoing("C1", c.m, false, []string{"F1"}).draft.Blocks); got != c.want || strings.Contains(got, "what she said") {
			t.Errorf("%s the draft has %s", what, got)
		}
	}
}

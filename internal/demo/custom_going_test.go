package demo

import (
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

// What didn't arrive as the app closed is a draft of its words and of what it answered, which
// isn't one of them.
func TestDraftOfAnAnswer(t *testing.T) {
	quote := slack.QuoteBlock("1700000000.000100", "Ana", "what she said")
	words := draftBlocks(slack.Message{Text: "mine"})
	for what, c := range map[string]struct {
		m    slack.Message
		want string
	}{
		"with words":       {slack.Message{Text: "mine", Blocks: slack.WithQuote(quote, words)}, string(slack.WithQuote(quote, words))},
		"with only a file": {slack.Message{Blocks: slack.WithQuote(quote, nil)}, string(slack.WithQuote(quote, nil))},
		"no answer":        {slack.Message{Text: "mine", Blocks: words}, string(words)},
		"without blocks":   {slack.Message{Text: "mine", Blocks: slack.WithQuote(quote, nil)}, string(slack.WithQuote(quote, words))},
	} {
		if got := string(newGoing("C1", c.m, false, []string{"F1"}).draft.Blocks); got != c.want {
			t.Errorf("%s the draft has %s", what, got)
		}
	}
}

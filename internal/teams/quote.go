package teams

import (
	"encoding/json"
	"strings"

	"github.com/some-du6e/clack/internal/slack"
)

// toTeamsIn is a message as Teams has it, with what it answers quoted before
// it (slack.QuoteBlock).
func (b *Bridge) toTeamsIn(ch string, blocks json.RawMessage, text string) (string, []Mention) {
	ts, rest := slack.CutQuote(blocks)
	if ts == "" {
		return toTeams(blocks, text, b.whoIn(ch), b.emojiHTML)
	}
	quote := b.quoted(ch, ts)
	if quote == "" { // gone since: what it said stays, as a quote of no one
		return toTeams(blocks, text, b.whoIn(ch), b.emojiHTML)
	}
	if len(rest) == 0 && strings.TrimSpace(text) == "" {
		return quote, nil
	}
	content, ms := toTeams(rest, text, b.whoIn(ch), b.emojiHTML)
	return quote + content, ms
}

// requote has the quote of a message to be kept say what the one sent to Teams
// does: editing it later finds the one by the other.
func (b *Bridge) requote(ch string, m slack.Message) slack.Message {
	ts, rest := slack.CutQuote(m.Blocks)
	if ts == "" {
		return m
	}
	of, ok := b.sess.World.Message(ch, ts)
	if !ok {
		return m
	}
	u, _ := b.person(of.User)
	m.Blocks = slack.WithQuote(slack.QuoteBlock(ts, u.Name, preview(of)), rest)
	return m
}

package teams

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"golang.org/x/net/html"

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

// answered is the message ts of ch, for an answer to it. A draft may answer one that wasn't read
// in this run: Teams is asked for it, once.
func (b *Bridge) answered(ch, ts string) (slack.Message, bool) {
	m, ok := b.sess.World.Message(ch, ts)
	conv, here := b.convOf(ch)
	if ok || !here || b.remote == nil {
		return m, ok
	}
	key := ch + " " + ts
	b.mu.Lock()
	m, ok = b.cited[key]
	b.mu.Unlock()
	if ok {
		return m, m.TS != ""
	}
	ctx, cancel := b.checking()
	defer cancel()
	raw, err := b.remote.one(ctx, conv, teamsID(ts))
	switch {
	case err == nil:
		if m, _, _, ok = b.translate(raw); !ok {
			m = slack.Message{} // deleted
		}
	case !isStatus(err, http.StatusNotFound) && !errors.Is(err, errNotThatOne):
		return m, logged(err) == nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cited == nil || len(b.cited) > 200 {
		b.cited = map[string]slack.Message{}
	}
	b.cited[key] = m
	return m, ok
}

// answerOf is the message that content, of a chat, begins with the answer to: when it was sent,
// who wrote it and what it said, and content after that.
func answerOf(content string) (ts, who, text, rest string) {
	body := bodyOf(content)
	if body == nil {
		return "", "", "", content
	}
	q := body.FirstChild
	for q != nil && q.Type == html.TextNode && strings.TrimSpace(q.Data) == "" {
		q = q.NextSibling
	}
	if q == nil || q.Data != "blockquote" || attr(q, "itemtype") != replyType {
		return "", "", "", content
	}
	if ts, _ = slackTS(attr(q, "itemid")); ts == "" {
		return "", "", "", content
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch attr(n, "itemprop") {
		case "mri":
			who = plain(n)
			return
		case "preview":
			text = plain(n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(q)
	for n := q.NextSibling; n != nil; n = n.NextSibling {
		rest += outer(n)
	}
	return ts, who, text, rest
}

// requote has the quote of a message to be kept say what the one sent to Teams
// does: editing it later finds the one by the other.
func (b *Bridge) requote(ch string, m slack.Message) slack.Message {
	ts, rest := slack.CutQuote(m.Blocks)
	if ts == "" {
		return m
	}
	of, ok := b.answered(ch, ts)
	if !ok {
		return m
	}
	u, _ := b.person(of.User)
	m.Blocks = slack.WithQuote(slack.QuoteBlock(ts, u.Name, preview(of)), rest)
	return m
}

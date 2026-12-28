package slack

import (
	"encoding/json"
	"strings"
)

// A message may answer another by quoting it, in a service whose
// conversations have no threads. The quote is the message's first block, a
// rich_text any client shows, and its block_id says which message it is.

const quoteID = "tackquote:"

// QuoteBlock quotes the message ts of who, which said text.
func QuoteBlock(ts, who, text string) json.RawMessage {
	type el map[string]any
	raw, _ := json.Marshal(el{"type": "rich_text", "block_id": quoteID + ts, "elements": []el{{"type": "rich_text_quote", "elements": []el{
		{"type": "text", "text": who, "style": el{"bold": true}}, {"type": "text", "text": "\n" + text}}}}})
	return raw
}

// WithQuote puts quote before a message's blocks.
func WithQuote(quote, blocks json.RawMessage) json.RawMessage {
	var bs []json.RawMessage
	_ = json.Unmarshal(blocks, &bs)
	raw, err := json.Marshal(append([]json.RawMessage{quote}, bs...))
	if err != nil {
		return blocks
	}
	return raw
}

// CutQuote takes the quote from a message's blocks: the message it answers,
// "" for none, and the blocks after it, nil when there are none.
func CutQuote(blocks json.RawMessage) (ts string, rest json.RawMessage) {
	var bs []json.RawMessage
	if json.Unmarshal(blocks, &bs) != nil || len(bs) == 0 {
		return "", blocks
	}
	var first struct {
		ID string `json:"block_id"`
	}
	_ = json.Unmarshal(bs[0], &first)
	ts, ok := strings.CutPrefix(first.ID, quoteID)
	if !ok {
		return "", blocks
	}
	if len(bs) == 1 {
		return ts, nil
	}
	rest, _ = json.Marshal(bs[1:])
	return ts, rest
}

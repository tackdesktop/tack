package slack

import "encoding/json"

// WithTable is a message's blocks with table after them.
func WithTable(blocks, table json.RawMessage) json.RawMessage {
	if len(table) == 0 {
		return blocks
	}
	var bs []json.RawMessage
	_ = json.Unmarshal(blocks, &bs)
	raw, err := json.Marshal(append(bs, table))
	if err != nil {
		return blocks
	}
	return raw
}

// WithText is the blocks was of a message, or of a draft, with text's in place of its words:
// the quote it begins with and its table stay. text may be nil, for none.
func WithText(was, text json.RawMessage) json.RawMessage {
	out := text
	if len(out) == 0 {
		out = json.RawMessage(`[]`)
	}
	if ts, _ := CutQuote(was); ts != "" {
		var bs []json.RawMessage
		_ = json.Unmarshal(was, &bs)
		out = WithQuote(bs[0], out)
	}
	return WithTable(out, TableOf(was))
}

// TableOf is the first table of a message's blocks, nil for none.
func TableOf(blocks json.RawMessage) json.RawMessage {
	var bs []json.RawMessage
	_ = json.Unmarshal(blocks, &bs)
	for _, raw := range bs {
		var b struct {
			Type string            `json:"type"`
			Rows []json.RawMessage `json:"rows"`
		}
		if json.Unmarshal(raw, &b) == nil && b.Type == "table" && len(b.Rows) > 0 {
			return raw
		}
	}
	return nil
}

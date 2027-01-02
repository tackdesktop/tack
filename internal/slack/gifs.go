package slack

import "encoding/json"

// The GIFs of a message are image blocks that move, each in an attachment of its own, as Slack's
// composer sends them. A service whose messages have no attachments has them after the blocks.

func isGIF(raw json.RawMessage) bool {
	var b struct {
		Type     string `json:"type"`
		URL      string `json:"image_url"`
		Animated bool   `json:"is_animated"`
	}
	return json.Unmarshal(raw, &b) == nil && b.Type == "image" && b.Animated && b.URL != ""
}

// GIFTitles are what the GIFs of a message's attachments are called, "GIF" for one with no name.
func GIFTitles(attachments json.RawMessage) (out []string) {
	var gifs []json.RawMessage
	_ = json.Unmarshal(WithGIFs(nil, attachments), &gifs)
	for _, g := range gifs {
		var of struct {
			Alt string `json:"alt_text"`
		}
		if _ = json.Unmarshal(g, &of); of.Alt == "" {
			of.Alt = "GIF"
		}
		out = append(out, of.Alt)
	}
	return out
}

// Holds is whether a list of blocks or attachments has any.
func Holds(list json.RawMessage) bool {
	var all []json.RawMessage
	return json.Unmarshal(list, &all) == nil && len(all) > 0
}

// WithGIFs is a message's blocks with the GIFs of its attachments after them.
func WithGIFs(blocks, attachments json.RawMessage) json.RawMessage {
	var all []struct {
		Blocks []json.RawMessage `json:"blocks"`
	}
	_ = json.Unmarshal(attachments, &all)
	for _, a := range all {
		for _, b := range a.Blocks {
			if isGIF(b) {
				blocks = WithTable(blocks, b)
			}
		}
	}
	return blocks
}

// CutGIFs takes the GIFs from a message's blocks: what is left, nil for nothing, and the GIFs
// as attachments, nil for none.
func CutGIFs(blocks json.RawMessage) (rest, attachments json.RawMessage) {
	type attachment struct {
		Blocks []json.RawMessage `json:"blocks"`
	}
	var bs, others []json.RawMessage
	var gifs []attachment
	_ = json.Unmarshal(blocks, &bs)
	for _, b := range bs {
		if isGIF(b) {
			gifs = append(gifs, attachment{[]json.RawMessage{b}})
		} else {
			others = append(others, b)
		}
	}
	if gifs == nil {
		return blocks, nil
	}
	if others != nil {
		rest, _ = json.Marshal(others)
	}
	attachments, _ = json.Marshal(gifs)
	return rest, attachments
}

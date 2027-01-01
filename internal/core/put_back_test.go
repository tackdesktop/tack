package core

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// What a message that arrived says needn't be kept of those that failed before it, and the
// fields that have the same are emptied, whichever went first.
func TestSaid(t *testing.T) {
	at := time.Unix(1700000000, 0)
	gif := func(id, url string) json.RawMessage {
		return json.RawMessage(`[{"blocks":[{"type":"image","block_id":"` + id + `","image_url":"` + url + `"}]}]`)
	}
	quoting := slack.WithQuote(slack.QuoteBlock("1700000000.000100", "Ana", "what"), json.RawMessage(`[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"a b"}]}]}]`))
	for name, c := range map[string]struct {
		failed, went SendOpts
		later        bool // the one that failed was sent after it
		over, gone   bool
	}{
		"the same":                         {SendOpts{Text: "a b"}, SendOpts{Text: "a b"}, false, true, true},
		"the same, sent before":            {SendOpts{Text: "a b"}, SendOpts{Text: "a b"}, true, true, true},
		"in something longer":              {SendOpts{Text: "a b"}, SendOpts{Text: "a b c"}, false, true, false},
		"in something longer, before":      {SendOpts{Text: "a b"}, SendOpts{Text: "a b c"}, true, false, false},
		"something else":                   {SendOpts{Text: "a b"}, SendOpts{Text: "b"}, false, false, false},
		"in a thread":                      {SendOpts{Text: "a b"}, SendOpts{Text: "a b", ThreadTS: "1"}, false, false, false},
		"the same, in answer to something": {SendOpts{Text: "a b"}, SendOpts{Text: "a b", Blocks: quoting}, false, true, false},
		"the same, in answer, sent after":  {SendOpts{Text: "a b", Blocks: quoting}, SendOpts{Text: "a b"}, true, false, false},
		"only a GIF":                       {SendOpts{Attachments: gif("x", "u")}, SendOpts{Attachments: gif("y", "u")}, false, true, true},
		"another GIF":                      {SendOpts{Attachments: gif("x", "u")}, SendOpts{Attachments: gif("y", "v")}, false, false, false},
		"only files, and then nothing":     {SendOpts{}, SendOpts{}, false, false, false},
	} {
		var gone []string
		p := &pendingSend{opts: c.failed, failed: true, back: true, at: at}
		for _, field := range []string{"one", "two"} {
			p.gone = append(p.gone, func() { gone = append(gone, field) })
		}
		a := &App{pending: map[string]*pendingSend{"id": p}}
		went := at.Add(time.Minute)
		if c.later {
			went = at.Add(-time.Minute)
		}
		for _, f := range a.saidLocked(c.went, went) {
			f()
		}
		if p.over != c.over || slices.Equal(gone, []string{"one", "two"}) != c.gone || !c.gone && len(gone) > 0 {
			t.Errorf("%s: over %v, fields emptied %v", name, p.over, gone)
		}
	}
}

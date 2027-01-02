package slack

import (
	"encoding/json"
	"testing"
)

func TestGIFs(t *testing.T) {
	const words, gif = `{"type":"rich_text","elements":[]}`, `{"type":"image","image_url":"https://media.giphy.com/a.gif","is_animated":true}`
	atts := json.RawMessage(`[{"blocks":[` + gif + `]},{"blocks":[{"type":"image","image_url":"https://x.example/a.png"}]},{"text":"a card"}]`)
	for _, c := range []struct{ blocks, with string }{
		{`[` + words + `]`, `[` + words + `,` + gif + `]`},
		{``, `[` + gif + `]`},
		{`[]`, `[` + gif + `]`},
	} {
		with := WithGIFs(json.RawMessage(c.blocks), atts)
		if string(with) != c.with {
			t.Errorf("%q with the GIF is %s", c.blocks, with)
		}
		rest, back := CutGIFs(with)
		if want := c.blocks; want == "[]" && rest != nil || want != "[]" && string(rest) != want {
			t.Errorf("%s without it is %s", with, rest)
		}
		if string(back) != `[{"blocks":[`+gif+`]}]` {
			t.Errorf("the GIF of %s is %s", with, back)
		}
	}
	if rest, gifs := CutGIFs(json.RawMessage(`[` + words + `]`)); string(rest) != `[`+words+`]` || gifs != nil {
		t.Errorf("without a GIF: %s, %s", rest, gifs)
	}
	if got := WithGIFs(json.RawMessage(`[]`), nil); string(got) != `[]` {
		t.Errorf("no attachments: %s", got)
	}
}

package demo

import (
	"encoding/json"
	"errors"

	"github.com/some-du6e/clack/internal/slack"
)

// GIF is one the service found.
type GIF struct {
	URL, Small, Title string // Small is the picture of the picker's grid
	W, H              int
}

// ErrNoGIFs is Custom.GIFs' answer where the organization has them turned off.
var ErrNoGIFs = errors.New("demo: GIFs are turned off")

func (w *World) findGIFs(words string) any {
	if w.custom.GIFs == nil {
		return failMap("gifs_off")
	}
	list, err := w.custom.GIFs(words)
	switch {
	case errors.Is(err, ErrNoGIFs):
		return failMap("gifs_off")
	case err != nil:
		return failMap("internal_error")
	}
	out := make([]any, 0, len(list))
	for _, g := range list {
		whole := map[string]any{"url": g.URL, "dims": []int{g.W, g.H}}
		small := map[string]any{"url": orStr(g.Small, g.URL), "dims": []int{g.W, g.H}}
		out = append(out, map[string]any{"id": g.URL, "content_description": g.Title,
			"media_formats": map[string]any{"gif": whole, "tinygif": small}})
	}
	return okMap("gifs", out)
}

// withGIFs is the blocks of a message, or of a draft, with the GIFs that came beside them.
func (w *World) withGIFs(blocks, attachments json.RawMessage) json.RawMessage {
	if w.custom == nil || w.custom.GIFFiles == nil {
		return blocks
	}
	return slack.WithGIFs(blocks, attachments)
}

// gifsAsFiles has the GIFs of m, which went as id, as its files.
func (w *World) gifsAsFiles(id string, m *slack.Message) {
	if w.custom == nil || w.custom.GIFFiles == nil {
		return
	}
	rest, gifs := slack.CutGIFs(m.Blocks)
	if gifs != nil {
		m.Files = append(m.Files, w.custom.GIFFiles(id, m.Blocks)...)
		m.Blocks = rest
	}
}

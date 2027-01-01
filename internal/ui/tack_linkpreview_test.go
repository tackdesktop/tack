package ui

import (
	"context"
	"image"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/slack"
)

// A link's preview is Slack's card, with its page's picture beside the text. With
// TACK_INLINE_SHOTS_DIR they are drawn.
func TestTackLinkPreviews(t *testing.T) {
	size, scale := image.Pt(1440, 1000), float32(1)
	dir := os.Getenv("TACK_INLINE_SHOTS_DIR")
	if dir != "" {
		size, scale = image.Pt(2560, 1800), 2
	}
	e, s, _ := tackWindow(t, "pt-BR", size, scale)
	var mu sync.Mutex
	got := map[string]bool{}
	e.a.th.Images.(*imgcache.Cache).SetFetcher(func(ctx context.Context, raw string) ([]byte, error) {
		_, name, ok := strings.Cut(raw, "https://pictures.example/")
		if !ok {
			return s.Fetch(ctx, raw)
		}
		mu.Lock()
		got[name] = true
		mu.Unlock()
		if name == "capa" {
			return drawnPicture(t, 1200, 630), nil
		}
		return drawnPicture(t, 120, 120), nil
	})
	c := e.a.Core()
	dm, user := "", ""
	for _, id := range c.S.ConvIDs() {
		cv, _ := c.Conv(id)
		if u, ok := c.User(cv.User); ok && cv.Kind == "im" && strings.HasPrefix(u.RealName, "Elisa") {
			dm, user = id, cv.User
		}
	}
	e.openChannel(dm)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(dm) > 0 })
	page := func(link, title string) slack.Attachment {
		return slack.Attachment{ID: 100, Title: title, TitleLink: link, FromURL: link, OriginalURL: link, ServiceName: "contoso.example", Fallback: title,
			Text: "Cinco passos para achar a consulta lenta, com exemplos de cada um e o que olhar primeiro."}
	}
	small, wide := page("https://contoso.example/a", "Guia de consultas"), page("https://contoso.example/b", "Guia de latência")
	small.ThumbURL, small.ThumbWidth, small.ThumbHeight = "https://pictures.example/icone", 120, 120
	wide.ImageURL, wide.ImageWidth, wide.ImageHeight = "https://pictures.example/capa", 1200, 630
	s.World.Receive(dm, slack.Message{User: user, Text: "Este ajuda: <https://contoso.example/a>", Attachments: []slack.Attachment{small}})
	s.World.Receive(dm, slack.Message{User: demo.SelfID, Text: "E este: <https://contoso.example/b>", Attachments: []slack.Attachment{wide}})
	e.until("both pictures", 15*time.Second, func() bool {
		e.frame()
		mu.Lock()
		defer mu.Unlock()
		return got["capa"] && got["icone"]
	})
	e.settle(500 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "links")
	}
}

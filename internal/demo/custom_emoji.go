package demo

import (
	"log"
	"net/url"
	"strings"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// EmojiMaker is a Remote where the viewer can add emoji of the workspace's own.
type EmojiMaker interface {
	// NewEmoji makes one of a picture, and says what it is called and where the picture
	// is served. An error a Refusal is of says why not.
	NewEmoji(name string, picture []byte) (called, at string, err error)
}

// newEmoji is emoji.add.
func (w *World) newEmoji(f url.Values) any {
	m, ok := w.custom.Remote.(EmojiMaker)
	if !ok || w.custom.ReadOnly {
		return failMap("restricted_action")
	}
	name, picture := strings.Trim(f.Get("name"), ":"), f.Get(fakeslack.PhotoDataKey)
	w.mu.Lock()
	_, taken := w.ws.Emoji[name]
	w.mu.Unlock()
	switch {
	case name == "":
		return failMap("error_bad_name")
	case picture == "":
		return failMap("error_bad_upload")
	case taken:
		return failMap("error_name_taken")
	}
	name, at, err := m.NewEmoji(name, []byte(picture))
	if err != nil {
		log.Printf("teams: emoji novo: %v", err)
		return refusedFor(err)
	}
	w.SetEmoji(map[string]string{name: at})
	out := okMap()
	out["emoji"] = map[string]any{"name": name, "url": at}
	return out
}

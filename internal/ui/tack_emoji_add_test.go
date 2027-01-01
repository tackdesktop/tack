package ui

import (
	"image"
	"os"
	"slices"
	"testing"
	"time"
)

// The picker has Slack's Add Emoji where the workspace takes emoji, and it opens the
// dialog. With TACK_INLINE_SHOTS_DIR both are drawn.
func TestTackAddEmoji(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1280, 820), 1)
	shot := func(name string) {
		if dir := os.Getenv("TACK_INLINE_SHOTS_DIR"); dir != "" {
			e.shotTo(t, dir, name)
		}
	}
	e.a.OpenEmojiPicker(image.Pt(640, 640), func(string) {})
	e.until("the picker", 20*time.Second, func() bool { return slices.Contains(e.drawnFrame(), "Adicionar emoji") })
	shot("emoji-picker")
	picker := len(e.a.overlays)
	card := e.a.overlays[picker-1].(interface{ Rect() image.Rectangle }).Rect()
	e.click(image.Pt(card.Min.X+54, card.Max.Y-28))
	e.until("the dialog", 5*time.Second, func() bool { return slices.Contains(e.drawnFrame(), "2. Dê um nome") })
	if n := len(e.a.overlays); n != picker {
		t.Errorf("%d things open, and %d before", n, picker)
	}
	shot("emoji-dialog")
}

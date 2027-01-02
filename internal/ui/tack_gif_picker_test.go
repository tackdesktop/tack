package ui

import (
	"image"
	"os"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// Slack's GIF picker with Teams: a GIF that is picked waits in the message, goes with its words,
// and is there as a picture that moves.
func TestTackGIFPicker(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1100, 800), 1)
	ch := ids["deploys"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	c := e.channelComposer(ch)
	e.typeText("subiu!")
	e.settle(200 * time.Millisecond)
	open := func() bool { _, ok := topOverlay[*popups.EmojiPicker](e.a); return ok }
	press := func(name string) {
		t.Helper()
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Name == name {
				e.click(it.At.Min.Add(it.At.Size().Div(2)))
				return
			}
		}
		t.Fatalf("there is no %q", name)
	}
	press("Adicionar emoji e GIFs")
	e.until("the picker", 5*time.Second, open)
	e.settle(300 * time.Millisecond)
	press("GIFs")
	e.settle(1500 * time.Millisecond)
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "gif-picker-1")
	e.typeText("funcionou")
	e.settle(1200 * time.Millisecond)
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "gif-picker-2")
	p, _ := topOverlay[*popups.EmojiPicker](e.a)
	at := p.Rect().Min
	e.click(at.Add(image.Pt(12+50, 116+50)))
	e.until("it in the message", 5*time.Second, func() bool { return c.GIFs() == 1 && !open() })
	e.settle(600 * time.Millisecond)
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "gif-picker-3")
	c.Focus()
	e.settle(100 * time.Millisecond)
	e.press(key.NameReturn, 0)
	e.until("it sent", 10*time.Second, func() bool { return c.GIFs() == 0 && e.loadedMessages(ch) > 0 })
	e.settle(1500 * time.Millisecond)
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "gif-picker-4")
	tl := e.a.data.core.S.Timeline(ch).Msgs
	m, ok := s.World.Message(ch, tl[len(tl)-1].TS)
	if !ok || m.User != demo.SelfID || len(m.Files) != 1 || m.Files[0].Filetype != "gif" || m.Files[0].Title != "Funcionou" {
		t.Errorf("sent, it is %+v", m)
	}

	// a message's change has no place for one
	e.typeText("segue")
	e.settle(200 * time.Millisecond)
	e.press(key.NameReturn, 0)
	e.until("it sent too", 10*time.Second, func() bool { return c.DocText() == "" })
	e.settle(1500 * time.Millisecond)
	e.press(key.NameUpArrow, 0)
	e.settle(800 * time.Millisecond)
	press("Emoji")
	e.until("the picker", 5*time.Second, open)
	e.settle(300 * time.Millisecond)
	for _, it := range aloud.Read(&e.r, e.size) {
		if it.Name == "GIFs" {
			t.Error("a message being changed is offered GIFs")
		}
	}
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "gif-picker-5")
}

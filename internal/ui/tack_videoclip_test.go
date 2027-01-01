package ui

import (
	"bytes"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/media"
	_ "github.com/some-du6e/clack/internal/media/avf"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/icons"
)

// The composer's camera records a video clip, which joins the message with its picture,
// and goes; in the user's language, all of it.
func TestTackVideoClip(t *testing.T) {
	if !huddle.VideoClipsSupported() {
		t.Skip("nothing encodes video here")
	}
	t.Setenv("CLACK_HUDDLE_TESTSCREEN", "1")
	t.Setenv("CLACK_HUDDLE_TESTCAM", "640x360")
	oldPlayers, oldMic := videoBackend, composer.ClipDevice
	videoBackend = media.NewFake(media.FakeOptions{Log: func(string, ...any) {}})
	composer.ClipDevice = func() huddle.Device { return huddle.NewToneDevice(440) }
	t.Cleanup(func() { videoBackend, composer.ClipDevice = oldPlayers, oldMic })
	size, scale := image.Pt(1440, 900), float32(1)
	dir := os.Getenv("TACK_CLIP_SHOTS_DIR")
	if dir != "" {
		size, scale = image.Pt(2560, 1600), 2
	}
	e, s, ids := tackWindow(t, "pt-BR", size, scale)
	shot := func(name string) {
		if dir != "" {
			e.settle(300 * time.Millisecond)
			e.shotTo(t, dir, name)
		}
	}
	hud := e.a.huddles()
	hud.NoWindow = true
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.settle(500 * time.Millisecond)
	icon := false
	icons.DrawHook = func(n string) { icon = icon || n == "video" }
	e.frame()
	icons.DrawHook = nil
	if !icon || !composer.RecordsVideo(e.a.Core(), ch) {
		t.Fatal("the composer has no camera button")
	}
	// the + menu has it as well
	r := e.channelComposer(ch).PlusRect()
	e.click(r.Min.Add(r.Size().Div(2)))
	e.settle(300 * time.Millisecond)
	if got := strings.Join(e.drawnFrame(), "|"); !strings.Contains(got, "Gravar clipe de vídeo|") || !strings.Contains(got, "Gravar clipe de áudio|") {
		t.Errorf("the + menu is %s", got)
	}
	shot("videoclip-plus")
	e.press(key.NameEscape, 0)
	e.settle(300 * time.Millisecond)
	r = e.channelComposer(ch).VideoRect()
	e.click(r.Min.Add(r.Size().Div(2)))
	e.frame()
	rec := hud.ClipRecorder()
	if rec == nil {
		t.Fatal("it didn't open")
	}
	e.until("the camera", 10*time.Second, func() bool { e.frame(); return rec.Ready() && rec.Booth().Frame().Img != nil })
	e.settle(300 * time.Millisecond)
	says := func(what string, wants ...string) {
		t.Helper()
		got := strings.Join(e.drawnFrame(), "|")
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q", what, w)
			}
		}
	}
	says("before", "Gravar clipe de vídeo", "Compartilhe sua tela (opcional)", "Enviar vídeo", "Gravar")
	shot("videoclip-before")
	rec.Start()
	e.until("the count", 5*time.Second, func() bool { e.frame(); return rec.State() == vclip.Counting })
	says("counting", "A gravação começa em", "Parar")
	shot("videoclip-count")
	e.until("the recording", 10*time.Second, func() bool { e.frame(); return rec.Elapsed() > 1200*time.Millisecond })
	says("recording", "/ 5:00", "Compartilhar tela", "Pausar", "Parar")
	shot("videoclip-recording")
	e.press(key.NameSpace, 0)
	e.until("the pause", 5*time.Second, func() bool { e.frame(); return rec.State() == vclip.Paused })
	e.settle(1300 * time.Millisecond)
	says("paused", "Retomar", "Começar de novo")
	shot("videoclip-paused")
	rec.Stop()
	e.until("the clip", 10*time.Second, func() bool { e.frame(); _, ok := rec.File(); return ok })
	e.settle(700 * time.Millisecond)
	says("after", "Começar de novo", "Selecionar miniatura", "Baixar", "Concluído")
	shot("videoclip-review")

	// another picture to show it with: its last
	was, _ := rec.File()
	first := vclip.Poster(was.Data)
	for range 2 {
		e.press(key.NameTab, 0)
	}
	e.press(key.NameReturn, 0)
	e.settle(1500 * time.Millisecond)
	says("the thumbnail", "Selecionar miniatura", "Cancelar", "Selecionar")
	e.press(key.NameTab, 0)
	e.press(key.NameEnd, 0)
	e.settle(time.Second)
	shot("videoclip-thumbnail")
	for range 2 {
		e.press(key.NameTab, 0)
	}
	e.press(key.NameReturn, 0)
	e.until("another picture", 10*time.Second, func() bool {
		e.frame()
		now := vclip.Poster(was.Data)
		return len(now) > 0 && !bytes.Equal(now, first) && !strings.Contains(strings.Join(e.drawnFrame(), "|"), "Cancelar")
	})
	e.settle(300 * time.Millisecond)
	shot("videoclip-review-thumbnail")

	// "Done" is the last stop of Tab
	before := e.loadedMessages(ch)
	for range 2 {
		e.press(key.NameTab, 0)
	}
	e.press(key.NameReturn, 0)
	e.until("the window going", 5*time.Second, func() bool { e.frame(); return !hud.ClipOpen() })
	if n := e.channelComposer(ch).Attached(); n != 1 {
		t.Fatalf("%d files are attached", n)
	}
	e.settle(1500 * time.Millisecond)
	shot("videoclip-attached")
	if c := e.a.convos[ch+"/"].comp.(composerBox); !c.Focused() {
		t.Error("the composer isn't given the focus back")
	}
	e.r.Queue(key.EditEvent{Text: "como ficou"})
	e.settle(300 * time.Millisecond)
	e.press(key.NameReturn, 0)
	e.until("the message", 15*time.Second, func() bool { e.frame(); return e.loadedMessages(ch) > before })
	tl := e.a.Core().S.Timeline(ch)
	m := tl.Msgs[len(tl.Msgs)-1]
	if len(m.Files) != 1 || m.Files[0].Mimetype != "video/mp4" {
		t.Fatalf("the message has %d files", len(m.Files))
	}
	if up, ok := s.FS.File(m.Files[0].ID); !ok || up.Subtype != vclip.VideoSubtype || up.CompleteSubtype != vclip.VideoSubtype {
		t.Errorf("it went up as %q, %q", up.Subtype, up.CompleteSubtype)
	}
	if !strings.HasPrefix(m.Files[0].Title, "Vídeo - ") {
		t.Errorf("it is called %q", m.Files[0].Title)
	}
	e.settle(700 * time.Millisecond)
	shot("videoclip-sent")

	// the window's own close: nothing is recorded behind it, and a clip isn't lost for it
	open := func() *vclip.VideoRecorder {
		t.Helper()
		e.settle(300 * time.Millisecond)
		r := e.channelComposer(ch).VideoRect()
		e.click(r.Min.Add(r.Size().Div(2)))
		e.frame()
		rec := hud.ClipRecorder()
		if rec == nil {
			t.Fatal("it didn't open again")
		}
		e.until("the camera again", 10*time.Second, func() bool { e.frame(); return rec.Ready() })
		return rec
	}
	rec = open()
	if e.a.closeToTray(); hud.ClipOpen() || rec.State() != vclip.Closed {
		t.Errorf("the window closed, and the recorder is %v", rec.State())
	}
	rec = open()
	rec.Start()
	e.until("a recording", 10*time.Second, func() bool { e.frame(); return rec.State() == vclip.Filming })
	if !e.a.closeToTray() || !hud.ClipOpen() || rec.State() != vclip.Filming {
		t.Errorf("closing the window while it records: open %v, %v", hud.ClipOpen(), rec.State())
	}
	e.settle(300 * time.Millisecond)
	says("closing", "Excluir clipe")
	hud.CloseClip()
}

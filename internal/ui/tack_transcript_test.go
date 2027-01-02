package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/media"
	"github.com/some-du6e/clack/internal/media/mediatest"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// What is said in a voice message: its player has it written, the message shows how it begins,
// and it opens whole, as in Slack.
func TestTackTranscript(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	shots := os.Getenv("TACK_SHOTS")
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1100, 800), 1)
	ch := ids["deploys"]
	ana := ""
	for _, u := range s.WS.Users {
		if u.RealName == "Ana Modelo" {
			ana = u.ID
		}
	}
	const at = "https://eu-api.asm.skype.com/v1/objects/0-eu-d1-voz/views/audio"
	voice := func(id, user string) string {
		return s.World.Receive(ch, slack.Message{User: user, Files: []slack.File{{ID: id, Name: "Mensagem de voz.m4a", Title: "Mensagem de voz", Mimetype: "audio/mp4", Filetype: "m4a",
			Subtype: "slack_audio", Mode: "hosted", URLPrivate: at, AAC: at, DurationMS: 25000, User: user, IsTranscriptionRegionSupported: true}}})
	}
	theirs, mine := voice("F0HERS", ana), voice("F0MINE", demo.SelfID)
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.settle(500 * time.Millisecond)
	find := func(name string, n int) (image.Point, bool) {
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Name == name {
				if n--; n < 0 {
					return it.At.Min.Add(it.At.Size().Div(2)), true
				}
			}
		}
		return image.Point{}, false
	}
	press := func(name string, n int) {
		t.Helper()
		p, ok := find(name, n)
		if !ok {
			var all []string
			for _, it := range aloud.Read(&e.r, e.size) {
				all = append(all, it.Name)
			}
			t.Fatalf("there is no %q among %q", name, all)
		}
		e.click(p)
		e.settle(300 * time.Millisecond)
	}
	status := func(ts string) slack.Transcription {
		m, _ := s.World.Message(ch, ts)
		return slack.TranscriptionOf(&m.Files[0])
	}

	e.shotTo(t, shots, "transcript-1-before")
	press("Gerar transcrição", 0)
	e.until("its transcript", 5*time.Second, func() bool { return status(theirs).Status == "complete" })
	press("Gerar transcrição", 0) // the other one's
	e.until("the other's", 5*time.Second, func() bool { return status(mine).Status == "complete" })
	e.settle(300 * time.Millisecond)
	e.shotTo(t, shots, "transcript-2-preview")
	if _, ok := find("Remover transcrição", 1); ok {
		t.Error("somebody else's preview can be taken away")
	}

	press("Ver transcrição", 0)
	c, ok := topOverlay[*popups.TranscriptCard](e.a)
	if !ok {
		t.Fatal("it didn't open")
	}
	e.settle(500 * time.Millisecond)
	if got := c.Text(); !strings.HasPrefix(got, "0:00: Oi, pessoal, tudo bem?\n0:05: Acabei de olhar") {
		t.Errorf("it is %q", got)
	}
	e.shotTo(t, shots, "transcript-3-open")
	press("Mudar idioma", 0)
	e.shotTo(t, shots, "transcript-4-languages")
	m, ok := topOverlay[*popups.Menu](e.a)
	if !ok || !slices.Contains(m.Labels(), "Español (México)") {
		t.Fatal("there are no languages")
	}
	press("English (US)", 0)
	if _, ok := topOverlay[*popups.TranscriptCard](e.a); ok {
		t.Error("it stays open")
	}
	e.until("it in English", 5*time.Second, func() bool { return status(theirs).Locale == "en-US" && status(theirs).Status == "complete" })

	p, ok := find("Remover transcrição", 0)
	if !ok {
		t.Fatal("the viewer's own has no x")
	}
	e.movePtr(p)
	e.settle(300 * time.Millisecond)
	e.shotTo(t, shots, "transcript-5-x")
	e.click(p)
	e.settle(300 * time.Millisecond)
	e.shotTo(t, shots, "transcript-6-remove")
	press("Remover", 0)
	e.until("it gone", 5*time.Second, func() bool { return status(mine).Preview == nil })
	if status(theirs).Preview == nil {
		t.Error("the other one's went too")
	}
	e.settle(300 * time.Millisecond)
	s.World.Transcribed("F0HERS", slack.Transcription{Status: "processing"})
	s.World.Transcribed("F0MINE", slack.Transcription{Status: "fatal"})
	e.settle(500 * time.Millisecond)
	e.shotTo(t, shots, "transcript-7-processing")
	for _, name := range []string{"Processando transcrição…", "A transcrição não está disponível"} {
		if _, ok := find(name, 0); !ok {
			t.Errorf("no button says %q", name)
		}
	}
}

// A recorded video has its captions over it, which have its transcript made the first time,
// in the conversation and in the viewer, where the whole of it is beside it too.
func TestTackCaptions(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	shots := os.Getenv("TACK_SHOTS")
	old := videoBackend
	videoBackend = media.NewFake(media.FakeOptions{Log: func(string, ...any) {}})
	t.Cleanup(func() { videoBackend = old })
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1100, 800), 1)
	e.a.th.Images.(*imgcache.Cache).SetFetcher(func(ctx context.Context, raw string) ([]byte, error) {
		if strings.HasSuffix(raw, "/wide") {
			return drawnPicture(t, 800, 450), nil
		}
		return s.Fetch(ctx, raw)
	})
	e.a.Core().Stored = func(_ context.Context, _ string, off int64) (io.ReadCloser, slack.RangeInfo, error) {
		film := mediatest.GreyGreyRed
		return io.NopCloser(bytes.NewReader(film[off:])), slack.RangeInfo{Status: 206, Start: off, Total: int64(len(film)), Seekable: true}, nil
	}
	ch := ids["deploys"]
	ana := ""
	for _, u := range s.WS.Users {
		if u.RealName == "Ana Modelo" {
			ana = u.ID
		}
	}
	const at = "https://contoso.sharepoint.com/sites/time/Docs/demo.mp4"
	ts := s.World.Receive(ch, slack.Message{User: ana, Text: "Olhem:", Files: []slack.File{{ID: "FVID", Name: "demo.mp4", Title: "demo.mp4", Mimetype: "video/mp4", Filetype: "mp4", PrettyType: "MP4",
		Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: at, MP4: at, ThumbVideo: "https://pictures.example/wide", Video: &slack.FileVideo{Outputs: json.RawMessage(`["mp4"]`)},
		OriginalW: 1280, OriginalH: 720, ThumbVideoW: 1280, ThumbVideoH: 720, DurationMS: 3000, User: ana, IsTranscriptionRegionSupported: true}}})
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	var tile image.Rectangle
	e.until("the tile", 15*time.Second, func() bool {
		rs := rectsOf(e.channelFiles(ch), ts)
		if len(rs) == 1 {
			tile = rs[0].R
		}
		return len(rs) == 1
	})
	e.settle(500 * time.Millisecond)
	find := func(name string) (image.Point, bool) {
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Name == name {
				return it.At.Min.Add(it.At.Size().Div(2)), true
			}
		}
		return image.Point{}, false
	}
	hover := func() { e.videoHover(tile.Min.Add(image.Pt(tile.Dx()/2, tile.Dy()/3)), 200*time.Millisecond) }
	press := func(name string) {
		t.Helper()
		p, ok := find(name)
		if !ok {
			var all []string
			for _, it := range aloud.Read(&e.r, e.size) {
				all = append(all, it.Name)
			}
			t.Fatalf("there is no %q among %q", name, all)
		}
		e.click(p)
		e.settle(300 * time.Millisecond)
	}
	status := func() slack.Transcription {
		m, _ := s.World.Message(ch, ts)
		return slack.TranscriptionOf(&m.Files[0])
	}
	hover()
	e.shotTo(t, shots, "captions-1-none")
	if _, ok := find("Gerar transcrição"); !ok {
		t.Error("the corner has no transcript")
	}
	press("Ativar legendas")
	e.until("its transcript", 5*time.Second, func() bool { return status().Status == "complete" })
	e.until("the preference", 5*time.Second, func() bool {
		v, ok := e.a.Core().Pref("enable_media_captions")
		return ok && string(v) == "true"
	})
	e.clickAt(tile.Min.Add(image.Pt(tile.Dx()/2, tile.Dy()/3)), time.Second)
	e.until("the video plays", 15*time.Second, func() bool {
		st, _ := e.a.vids.TileState("channel", ch, ts, "FVID")
		return st.Playing && !st.Loading
	})
	e.settle(400 * time.Millisecond)
	e.shotTo(t, shots, "captions-2-on")
	e.movePtr(image.Pt(700, 100))
	e.settle(300 * time.Millisecond)
	e.shotTo(t, shots, "captions-3-alone")
	hover()
	if _, ok := find("Desativar legendas"); !ok {
		t.Error("they can't be turned off")
	}
	press("Ver transcrição")
	if _, ok := topOverlay[*popups.TranscriptCard](e.a); !ok {
		t.Fatal("the corner's button opens nothing")
	}
	e.shotTo(t, shots, "captions-4-transcript")
	e.press(key.NameEscape, 0)
	hover()
	press("Expandir")
	lb, ok := topOverlay[*popups.Lightbox](e.a)
	if !ok {
		t.Fatal("the viewer didn't open")
	}
	e.settle(500 * time.Millisecond)
	e.movePtr(image.Pt(500, 300))
	e.movePtr(image.Pt(510, 310))
	e.settle(300 * time.Millisecond)
	e.shotTo(t, shots, "captions-5-viewer")
	press("Ver transcrição")
	if _, ok := topOverlay[*popups.TranscriptCard](e.a); !ok {
		t.Error("the viewer's button opens nothing")
	}
	e.shotTo(t, shots, "captions-6-viewer-transcript")
	e.press(key.NameEscape, 0)
	if top, ok := topOverlay[*popups.Lightbox](e.a); !ok || top != lb {
		t.Fatal("Escape closed the viewer too")
	}
	e.movePtr(image.Pt(520, 320))
	e.settle(200 * time.Millisecond)
	press("Desativar legendas")
	e.until("them off", 5*time.Second, func() bool {
		v, _ := e.a.Core().Pref("enable_media_captions")
		return string(v) == "false"
	})
}

// A video taken with the phone upright is narrow: what the corner and the bar don't have room
// for is in its menu.
func TestTackCaptionsNarrow(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	shots := os.Getenv("TACK_SHOTS")
	old := videoBackend
	videoBackend = media.NewFake(media.FakeOptions{Log: func(string, ...any) {}})
	t.Cleanup(func() { videoBackend = old })
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1100, 800), 1)
	e.a.th.Images.(*imgcache.Cache).SetFetcher(func(ctx context.Context, raw string) ([]byte, error) {
		if strings.HasSuffix(raw, "/tall") {
			return drawnPicture(t, 450, 800), nil
		}
		return s.Fetch(ctx, raw)
	})
	ch := ids["deploys"]
	const at = "https://contoso.sharepoint.com/sites/time/Docs/celular.mp4"
	ts := s.World.Receive(ch, slack.Message{User: s.WS.Users[1].ID, Files: []slack.File{{ID: "FTALL", Name: "celular.mp4", Title: "celular.mp4", Mimetype: "video/mp4", Filetype: "mp4", PrettyType: "MP4",
		Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: at, MP4: at, ThumbVideo: "https://pictures.example/tall", Video: &slack.FileVideo{Outputs: json.RawMessage(`["mp4"]`)},
		OriginalW: 720, OriginalH: 1280, ThumbVideoW: 720, ThumbVideoH: 1280, DurationMS: 3000, User: s.WS.Users[1].ID, IsTranscriptionRegionSupported: true}}})
	e.openChannel(ch)
	var tile image.Rectangle
	e.until("the tile", 20*time.Second, func() bool {
		rs := rectsOf(e.channelFiles(ch), ts)
		if len(rs) == 1 {
			tile = rs[0].R
		}
		return len(rs) == 1
	})
	e.settle(500 * time.Millisecond)
	names := func() (all []string) {
		for _, it := range aloud.Read(&e.r, e.size) {
			all = append(all, it.Name)
		}
		return all
	}
	press := func(name string) {
		t.Helper()
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Name == name || strings.HasPrefix(it.Name, name+" ") {
				e.click(it.At.Min.Add(it.At.Size().Div(2)))
				e.settle(300 * time.Millisecond)
				return
			}
		}
		t.Fatalf("there is no %q among %q", name, names())
	}
	e.videoHover(tile.Min.Add(image.Pt(tile.Dx()/2, tile.Dy()/3)), 200*time.Millisecond)
	e.shotTo(t, shots, "captions-7-narrow")
	t.Logf("the tile is %v; %q", tile, names())
	press("Configurações")
	e.shotTo(t, shots, "captions-8-narrow-menu")
	press("Gerar transcrição")
	e.until("its transcript", 5*time.Second, func() bool {
		m, _ := s.World.Message(ch, ts)
		return slack.TranscriptionOf(&m.Files[0]).Status == "complete"
	})
}

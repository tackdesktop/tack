package composer

import (
	"image"
	"sync"

	"gioui.org/op/paint"
	"golang.org/x/image/draw"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/huddle"
)

// Video clips: the composer's camera button (VideoComposerButton) opens the recorder
// (huddleui/clip_window.go). Its clip joins the attachments and goes up at once, as an
// audio one does; its tile has its first picture.

// VideoClipHost is a Host that can record one: attach gets it, and closed runs when the
// recorder goes, however it does.
type VideoClipHost interface {
	RecordVideoClip(attach func(vclip.VideoFile), closed func())
	VideoClipOpen() bool
	CloseVideoClip()
}

// videoRecorder is whether this build makes them. Tests replace it.
var videoRecorder = huddle.VideoClipsSupported

// RecordsVideo is whether ch's composer has the video clip's button.
func RecordsVideo(app *core.App, ch string) bool { return videoRecorder() && app.VideoClipsAllowed(ch) }

// videoClipOn is enableStoryButton for this composer.
func (c *Composer) videoClipOn() bool {
	if c.edit != nil || c.field != nil || c.api.a == nil {
		return false
	}
	_, ok := c.h.(VideoClipHost)
	return ok && RecordsVideo(c.api.a, c.ch)
}

// filming are the composers whose recorder is open.
var filming struct {
	sync.Mutex
	m map[*Composer]VideoClipHost
}

// openVideoRecorder is the button's click. The clip goes to the conversation it was
// opened in, and only while that is still this composer's.
func (c *Composer) openVideoRecorder() {
	h, ok := c.h.(VideoClipHost)
	if !ok || h.VideoClipOpen() {
		return
	}
	app := c.h.Core()
	gone := func() bool { return c.done || c.h.Core() != app }
	filming.Lock()
	if filming.m == nil {
		filming.m = map[*Composer]VideoClipHost{}
	}
	filming.m[c] = h
	filming.Unlock()
	h.RecordVideoClip(func(f vclip.VideoFile) {
		if !gone() {
			c.att.addVideo(f)
		}
	}, func() {
		filming.Lock()
		delete(filming.m, c)
		filming.Unlock()
		if !gone() {
			c.Focus()
		}
	})
}

// closeVideo ends this composer's recorder, and the recording, as it goes.
func (c *Composer) closeVideo() {
	filming.Lock()
	h := filming.m[c]
	filming.Unlock()
	if h != nil {
		h.CloseVideoClip()
	}
}

func closeVideos() {
	filming.Lock()
	cs := make([]*Composer, 0, len(filming.m))
	for c := range filming.m {
		cs = append(cs, c)
	}
	filming.Unlock()
	for _, c := range cs {
		c.closeVideo()
	}
}

// addVideo attaches one: what was recorded, as a clip; a file that was chosen, as the
// file it is.
func (a *attachments) addVideo(f vclip.VideoFile) bool {
	if f.Subtype == "" {
		return a.add(f.Name, f.Data)
	}
	w := vclip.File{Name: f.Name, Mime: f.Mime, Subtype: f.Subtype, Data: f.Data, Duration: f.Duration.Seconds()}
	return a.addClipOf(w, &clipMeta{subtype: f.Subtype, mime: f.Mime, duration: w.Duration, first: f.First, w: f.W, h: f.H})
}

// clipThumb is img's middle, px by px.
func clipThumb(img *image.RGBA, px int) paint.ImageOp {
	b := img.Bounds()
	s := min(b.Dx(), b.Dy())
	at := b.Min.Add(image.Pt((b.Dx()-s)/2, (b.Dy()-s)/2))
	dst := image.NewRGBA(image.Rect(0, 0, px, px))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, image.Rectangle{Min: at, Max: at.Add(image.Pt(s, s))}, draw.Src, nil)
	return paint.NewImageOp(dst)
}

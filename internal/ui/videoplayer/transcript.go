package videoplayer

import (
	"image"
	"image/color"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/icons"
)

// A clip's transcript: the player's button for it (MediaTranscriptPopoverButton), and what
// richview shows under the player (richview.Transcripts).

// Playing is where a clip is in its player, for its transcript.
type Playing struct {
	Elapsed func() time.Duration
	Seek    func(time.Duration)
}

// TranscriptOpener is optional on a RowHost: what its button and the message's preview do.
type TranscriptOpener interface {
	// OpenTranscript shows it at win (window coordinates; empty when unknown) or view (the
	// View's); beside is the message's "View transcript", and not the button.
	OpenTranscript(f *richtext.File, win, view image.Rectangle, beside bool, p Playing)
	Transcribe(f *richtext.File)
	RemoveTranscriptPreview(f *richtext.File)
}

// ShowsTranscript is richview.Transcripts'.
func (r *Row) ShowsTranscript(f *richtext.File) bool {
	_, ok := r.h.(TranscriptOpener)
	return ok && r.c.showTranscript(f)
}

// ViewTranscript is "View transcript" under the player.
func (r *Row) ViewTranscript(f *richtext.File, win, view image.Rectangle) {
	if to, ok := r.h.(TranscriptOpener); ok {
		to.OpenTranscript(f, win, view, true, r.playing(f))
	}
}

// RemoveTranscriptPreview is the x beside it.
func (r *Row) RemoveTranscriptPreview(f *richtext.File) {
	if to, ok := r.h.(TranscriptOpener); ok {
		to.RemoveTranscriptPreview(f)
	}
}

func (r *Row) playing(f *richtext.File) Playing {
	c := r.c
	return Playing{
		Elapsed: func() time.Duration {
			c.mu.Lock()
			defer c.mu.Unlock()
			if t := c.tiles[r.key(f)]; t != nil {
				return t.elapsed
			}
			return 0
		},
		Seek: func(at time.Duration) {
			c.mu.Lock()
			defer c.mu.Unlock()
			t := r.tileLocked(f)
			if f.IsAudio {
				if t.au == nil {
					t.au = &audioState{}
				}
				c.audioSeekLocked(t, at)
				return
			}
			c.playFromLocked(t, at)
		},
	}
}

// playFromLocked has a video play from at.
func (c *Controller) playFromLocked(t *tile, at time.Duration) {
	t.elapsed, t.played = at, true
	if t.h == nil {
		t.startAt = at
		c.mountLocked(t, true)
		return
	}
	t.h.Seek(at)
	if st := t.h.State(); st.Paused || st.Ended {
		t.h.Play()
	}
}

// transcriptAsks is whether a click on the button has the transcript made: there is none, or
// it failed. Without transcribe_opt_in_ui_v2 the service makes them by itself.
func (c *Controller) transcriptAsks(f *richtext.File) bool {
	return c.transcribeUI() && (f.Transcript == "" || f.Transcript == "none" || f.Transcript == "failed")
}

// transcriptClick is the button's: it asks for the transcript, or shows it; one being made, or
// that can't be, does nothing.
func (r *Row) transcriptClick(f *richtext.File, win, view image.Rectangle) {
	to, ok := r.h.(TranscriptOpener)
	switch {
	case !ok:
	case r.c.transcriptAsks(f):
		to.Transcribe(f)
	case f.Transcript == "complete":
		to.OpenTranscript(f, win, view, false, r.playing(f))
	}
}

// transcriptButton draws it: the transcript's glyph (list-view without the experiment), or a
// 20px InfiniteSpinner while it is being made, in quiet frames as the pill's (spinner.go).
func (r *Row) transcriptButton(gtx layout.Context, t *tile, f *richtext.File, b image.Rectangle, hot bool, pal audioPal) {
	c := r.c
	if f.Transcript == "processing" && c.transcribeUI() {
		r.hearing(gtx, t, b, gtx.Dp(20), pal.highlight)
		return
	}
	name := "list-view"
	if c.transcribeUI() {
		name = "transcript"
	}
	if !c.transcriptAsks(f) && f.Transcript != "complete" { // it can't be made
		hot, pal.max70 = false, pal.mid30
	}
	r.iconButton(gtx, b, name, hot, pal)
}

// hearing spins at the middle of b, d pixels wide, for as long as it is drawn.
func (r *Row) hearing(gtx layout.Context, t *tile, b image.Rectangle, d int, col color.NRGBA) {
	c := r.c
	c.mu.Lock()
	if t.hearing == nil || t.hearing.frames[0].Size().X != d {
		t.hearing = &spinLive{frames: spinImagesIn(d, col), t0: gtx.Now}
	}
	spin := t.hearing
	t.hears = true
	c.spinLocked()
	c.mu.Unlock()
	defer op.Offset(b.Min.Add(b.Size().Sub(image.Pt(d, d)).Div(2))).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: image.Pt(d, d)}.Push(gtx.Ops).Pop()
	paint.NewLiveImageOp(spin).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// captionsButton draws the captions' at b.
func (r *Row) captionsButton(gtx layout.Context, t *tile, f *richtext.File, b image.Rectangle, at image.Point) {
	c := r.c
	st := c.capsOf(f)
	col := white
	if st == capsComing || st == capsNever {
		col.A = 128
	} else if at.In(b) {
		paint.FillShape(gtx.Ops, btnHover, clip.UniformRRect(b, gtx.Dp(4)).Op(gtx.Ops))
	}
	is := gtx.Dp(20)
	off := op.Offset(b.Min.Add(b.Size().Sub(image.Pt(is, is)).Div(2))).Push(gtx.Ops)
	icons.Get(c.captionsIcon(f))(gtx, unit.Dp(20), col)
	off.Pop()
	c.tip(gtx, tipID{t.k, "captions"}, at.In(b), b, false, 60*time.Millisecond, c.captionsTip(f))
}

// spinImagesIn are the spinner's frames at d pixels in col.
func spinImagesIn(d int, col color.NRGBA) []paint.ImageOp {
	spinMu.Lock()
	defer spinMu.Unlock()
	k := tinted{d, col}
	if fs, ok := spinTinted[k]; ok {
		return fs
	}
	if len(spinTinted) > 8 { // themes tried one after the other
		clear(spinTinted)
	}
	fs := make([]paint.ImageOp, spinFrames)
	for i := range fs {
		img := spinFrame(d, float64(i)/spinFrames)
		for p := 0; p < len(img.Pix); p += 4 {
			a := uint32(img.Pix[p+3])
			img.Pix[p], img.Pix[p+1], img.Pix[p+2] = uint8(uint32(col.R)*a/255), uint8(uint32(col.G)*a/255), uint8(uint32(col.B)*a/255)
		}
		fs[i] = paint.NewImageOp(img)
	}
	spinTinted[k] = fs
	return fs
}

type tinted struct {
	d   int
	col color.NRGBA
}

var spinTinted = map[tinted][]paint.ImageOp{}

// transcriptTip is the button's label.
func (c *Controller) transcriptTip(f *richtext.File) string {
	switch {
	case f.Transcript == "processing":
		return i18n.T("stories_av", "Processing transcript…")
	case c.transcriptAsks(f):
		return i18n.T("stories_av", "Generate transcript")
	case f.Transcript == "complete":
		return i18n.T("stories_av", "View transcript")
	}
	return i18n.T("stories_av", "Transcript isn’t available")
}

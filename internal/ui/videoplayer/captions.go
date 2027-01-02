package videoplayer

import (
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// A video's captions are the lines of its transcript, over it (CaptionsButton and the track of
// the video). The viewer turns them on and off for all of them (enable_media_captions), and a
// click in one that has no transcript has it made.

// Line is one of a transcript's, and when it is said.
type Line struct {
	Start, End time.Duration
	Text       string
}

// SettingsItem is one of the gear's menu, besides the speed.
type SettingsItem struct {
	Label string
	Off   bool // it can't be chosen
	Do    func()
}

// What there is of a video's transcript.
const (
	capsNone   = iota // none yet
	capsComing        // it is being made
	capsReady
	capsNever
)

// said is a clip's lines as they were asked for.
type said struct {
	locale string
	lines  []Line
	again  time.Time // it didn't come: when to ask for it again
}

// captionsSet is how long captions just turned on, or off, are so while the pref is another.
const captionsSet = 10 * time.Second

func (c *Controller) capsOf(f *richtext.File) int {
	switch {
	case f.Transcript == "processing":
		return capsComing
	case f.Transcript == "complete":
		return capsReady
	case c.transcriptAsks(f):
		return capsNone
	}
	return capsNever
}

// hasCaptions is whether f's player has their button at all.
func (c *Controller) hasCaptions(f *richtext.File) bool {
	return c.env.Lines != nil && c.env.Transcribe != nil && f != nil && f.IsVideo && c.showTranscript(f)
}

// captionsOnLocked is enable_media_captions.
func (c *Controller) captionsOnLocked() bool {
	if time.Since(c.capsAt) < captionsSet {
		return c.capsOn
	}
	if c.env.Pref == nil {
		return false
	}
	v, ok := c.env.Pref("enable_media_captions")
	return ok && prefBool(v)
}

// captionsClick is the button's: on or off, or the transcript is asked for and they are on.
func (c *Controller) captionsClick(f *richtext.File) {
	on := true
	switch c.capsOf(f) {
	case capsReady:
		c.mu.Lock()
		on = !c.captionsOnLocked()
		c.mu.Unlock()
	case capsNone:
		c.env.Transcribe(f.ID, "lazy-transcript-generation")
	default:
		return
	}
	c.mu.Lock()
	c.capsOn, c.capsAt = on, time.Now()
	c.mu.Unlock()
	c.setPref("enable_media_captions", on)
	if c.env.Repaint != nil {
		c.env.Repaint()
	}
}

// captionsTip is the button's label, and captionsLabel the menu's.
func (c *Controller) captionsTip(f *richtext.File) string {
	switch c.capsOf(f) {
	case capsComing:
		return i18n.T("stories_av", "Generating captions…")
	case capsNever:
		return i18n.T("stories_av", "Captions not available")
	}
	return c.captionsTurn(f)
}

func (c *Controller) captionsLabel(f *richtext.File) string {
	if c.capsOf(f) == capsComing {
		return i18n.T("stories_av", "Captions processing")
	}
	return c.captionsTip(f)
}

func (c *Controller) captionsTurn(f *richtext.File) string {
	c.mu.Lock()
	on := c.captionsOnLocked()
	c.mu.Unlock()
	if on && c.capsOf(f) == capsReady {
		return i18n.T("stories_av", "Turn off captions")
	}
	return i18n.T("stories_av", "Turn on captions")
}

func (c *Controller) captionsIcon(f *richtext.File) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.captionsOnLocked() && f.Transcript == "complete" {
		return "captions-filled"
	}
	return "captions"
}

// captionLocked is what is said in f at a time, "" for nothing, and without the lines until
// they come.
func (c *Controller) captionLocked(f *richtext.File, at time.Duration) string {
	if !c.hasCaptions(f) || f.Transcript != "complete" || !c.captionsOnLocked() {
		return ""
	}
	s := c.said[f.ID]
	if s == nil || s.locale != f.TranscriptLocale || !s.again.IsZero() && time.Now().After(s.again) {
		s = &said{locale: f.TranscriptLocale}
		if c.said == nil {
			c.said = map[string]*said{}
		}
		c.said[f.ID] = s
		go c.env.Lines(f.ID, func(lines []Line, ok bool) {
			c.mu.Lock()
			if s.lines = lines; !ok {
				s.again = time.Now().Add(30 * time.Second)
			}
			c.mu.Unlock()
			if c.env.Repaint != nil {
				c.env.Repaint()
			}
		})
	}
	for i := len(s.lines) - 1; i >= 0; i-- {
		if l := s.lines[i]; l.Start <= at {
			if at < max(l.End, l.Start+time.Second) {
				return l.Text
			}
			return ""
		}
	}
	return ""
}

var captionBg = color.NRGBA{A: 204} // #000000cc

// drawCaption draws words at the middle of box, which ends up off its bottom: 18px, 24 in the
// media viewer, white on black at .8.
func (c *Controller) drawCaption(gtx layout.Context, box image.Rectangle, up int, sp float32, words string) {
	th := c.theme()
	if th == nil || strings.TrimSpace(words) == "" || box.Empty() {
		return
	}
	px, py := gtx.Dp(8), gtx.Dp(2)
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(max(1, box.Dx()*9/10-2*px), 1<<16)}
	d := th.Text(g, theme.LabelOpts{Font: font.Font{Weight: theme.Regular}, Size: unit.Sp(sp), MaxLines: 3, Color: white, Align: text.Middle}, words)
	call := m.Stop()
	w, h := d.Size.X+2*px, d.Size.Y+2*py
	at := image.Pt(box.Min.X+(box.Dx()-w)/2, max(box.Min.Y, box.Max.Y-up-gtx.Dp(8)-h))
	paint.FillShape(gtx.Ops, captionBg, clip.Rect{Min: at, Max: at.Add(image.Pt(w, h))}.Op())
	defer op.Offset(at.Add(image.Pt(px, py))).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// settingsItems are the captions and the transcript in the gear's menu; open shows the latter.
func (r *Row) settingsItems(f *richtext.File, open func()) (items []SettingsItem) {
	c := r.c
	if !c.hasCaptions(f) {
		return nil
	}
	st := c.capsOf(f)
	items = append(items, SettingsItem{Label: c.captionsLabel(f), Off: st == capsComing || st == capsNever, Do: func() { c.captionsClick(f) }})
	label := c.transcriptTip(f)
	switch {
	case st == capsComing:
		label = i18n.T("stories_av", "Transcript processing")
	case f.Transcript == "failed":
		label = i18n.T("stories_av", "Transcription failed. Try again")
	}
	return append(items, SettingsItem{Label: label, Off: st == capsComing || st == capsNever, Do: open})
}

// Captions is what the media viewer's footer has of f's: the button's icon and its label, and
// whether it can be pressed. icon is "" when it has none.
func (v *Viewer) Captions(f *richtext.File) (icon, tip string, on bool) {
	if v == nil || !v.c.hasCaptions(f) {
		return "", "", false
	}
	st := v.c.capsOf(f)
	return v.c.captionsIcon(f), v.c.captionsTip(f), st == capsNone || st == capsReady
}

func (v *Viewer) ToggleCaptions(f *richtext.File) {
	if v != nil && v.c.hasCaptions(f) {
		v.c.captionsClick(f)
	}
}

// SetFile has the viewer's player follow how f's transcript goes.
func (v *Viewer) SetFile(f *richtext.File) {
	if v == nil || f == nil {
		return
	}
	v.c.mu.Lock()
	defer v.c.mu.Unlock()
	if t := v.tileLocked(); t != nil {
		t.f = f
	}
}

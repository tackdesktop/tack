package popups

import (
	"context"
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// What is said in a clip (Slack's MediaTranscript as a popover, fJFg): 440 wide, the text at
// most 400 tall with 16px 20px around it; "Transcript (auto-generated)" (18px Black), whose clip
// it is and when (13px), then a line for each thing said, its time in foreground_high at .5 and
// its text, both the highlight's blue while it is being said. A line goes to its moment of the
// clip. Copy and Close are 8px from the corner (36px, 4px apart); under a line, in a 52px
// footer, "change language".
//
// Slack's footer also asks for feedback of its own transcription, which isn't here.

var nsStories = i18n.NS("stories_av")

const transcriptW, transcriptH, transcriptFoot = 440, 400, 52

// TranscriptOpts are the clip's.
type TranscriptOpts struct {
	File   *richtext.File
	Author string    // who it is from
	At     time.Time // when
	// Elapsed is where the clip is now, and Seek goes to a moment of it.
	Elapsed func() time.Duration
	Seek    func(time.Duration)
	// Place is where the popover goes around the anchor ("bottom-left" under the player's
	// button, "right-top" beside the message's "View transcript").
	Place   string
	OffsetX float32
}

// TranscriptCard is a clip's transcript, open.
type TranscriptCard struct {
	*Popover
	h Host
	o TranscriptOpts

	t      slack.Transcription
	loaded bool // or it couldn't be
	list   layout.List
	lines  []widget.Clickable

	copyBtn, closeBtn, langBtn widget.Clickable
	copyTip, closeTip          TipState
	langR                      image.Rectangle // in the card
}

// NewTranscript shows f's transcript at anchor (window coordinates).
func NewTranscript(h Host, anchor image.Rectangle, o TranscriptOpts) *TranscriptCard {
	c := h.Core()
	if c == nil || o.File == nil {
		return nil
	}
	p := &TranscriptCard{h: h, o: o}
	p.list.Axis = layout.Vertical
	p.Popover = NewPopover(h, p.layout, PopoverOpts{Anchor: anchor, Popover: o.Place, OffsetX: o.OffsetX, Width: transcriptW})
	h.ShowOverlay(p)
	file := o.File.ID
	run(h, func(ctx context.Context) (slack.Transcription, error) { return c.Transcript(ctx, file) }, func(t slack.Transcription, err error) {
		p.loaded = true
		if err == nil {
			p.t, p.lines = t, make([]widget.Clickable, len(t.Lines))
		}
	})
	return p
}

// Text is the whole of it, as Copy leaves it.
func (p *TranscriptCard) Text() string {
	var b strings.Builder
	for _, l := range p.t.Lines {
		fmt.Fprintf(&b, "%s: %s\n", moment(l.StartMS), l.Contents)
	}
	return b.String()
}

// moment is a time of a clip: m:ss, or h:mm:ss.
func moment(ms int) string {
	s := ms / 1000
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// state is its title, and what is said in the place of the lines ("" when they are there).
func (p *TranscriptCard) state() (title, instead string) {
	title = nsStories.T("Transcript (auto-generated)")
	switch s := p.t.Status; {
	case !p.loaded:
		return title, nsStories.T("Loading…")
	case s == "processing":
		return nsStories.T("Transcript processing"), nsStories.T("Give it another try in a few minutes.")
	case s == "failed" || s == "fatal" || s == "none":
		return nsStories.T("Transcript isn’t available"), nsStories.T("Unfortunately, Slack can’t provide a transcript of this message.")
	case len(p.t.Lines) == 0:
		return title, nsStories.T("Could not load transcript")
	}
	return title, ""
}

func (p *TranscriptCard) layout(gtx layout.Context) layout.Dimensions {
	th := p.h.Theme()
	cl := colorsOf(th)
	w := gtx.Constraints.Max.X
	if p.closeBtn.Clicked(gtx) {
		p.Dismiss()
	}
	if p.copyBtn.Clicked(gtx) {
		copyText(gtx, p.Text())
		toastIcon(p.h, nsStories.T("Copied to clipboard"), "check")
	}
	if p.langBtn.Clicked(gtx) {
		p.languages()
	}
	for i := range p.lines {
		if p.lines[i].Clicked(gtx) && p.o.Seek != nil {
			p.o.Seek(time.Duration(p.t.Lines[i].StartMS) * time.Millisecond)
		}
	}
	now := -1
	if p.o.Elapsed != nil {
		now = int(p.o.Elapsed().Milliseconds())
	}
	title, instead := p.state()
	n := 1 + len(p.t.Lines)
	if instead != "" {
		n = 2
	}
	foot := dp(gtx, transcriptFoot)
	lg := gtx
	lg.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, max(0, min(dp(gtx, transcriptH), gtx.Constraints.Max.Y-foot)))}
	h := p.list.Layout(lg, n, func(gtx layout.Context, i int) layout.Dimensions {
		switch {
		case i == 0:
			return p.head(gtx, title)
		case instead != "":
			return p.inside(gtx, 16, func(gtx layout.Context) layout.Dimensions {
				return para(gtx, th, 15, 22, theme.Regular, cl.Fg, instead, 0)
			})
		}
		l := &p.t.Lines[i-1]
		under := float32(4)
		if i == n-1 {
			under = 16
		}
		return p.inside(gtx, under, func(gtx layout.Context) layout.Dimensions {
			when, said := th.C.FgMuted, cl.Fg
			if now >= l.StartMS && now < l.EndMS {
				when, said = cl.Link, cl.Link
			}
			return p.lines[i-1].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				t := text(gtx, th, 15, theme.Regular, when, moment(l.StartMS)).Size
				x := t.X + dp(gtx, 8)
				d := at(gtx, image.Pt(x, 0), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Constraints{Max: image.Pt(max(1, gtx.Constraints.Max.X-x), 1<<20)}
					return para(gtx, th, 15, 22, theme.Regular, said, l.Contents, 0)
				})
				sz := image.Pt(x+d.Size.X, max(t.Y, d.Size.Y))
				pointerCursor(gtx, sz)
				return layout.Dimensions{Size: sz}
			})
		})
	}).Size.Y
	fill(gtx, image.Rect(0, h, w, h+border1(gtx)), cl.Divider)
	at(gtx, image.Pt(0, h), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(w, foot))
		return p.footer(gtx, h)
	})
	return layout.Dimensions{Size: image.Pt(w, h+foot)}
}

// inside is content between the card's 20px sides, with under dp below it.
func (p *TranscriptCard) inside(gtx layout.Context, under float32, w layout.Widget) layout.Dimensions {
	side, all := dp(gtx, 20), gtx.Constraints.Max.X
	d := at(gtx, image.Pt(side, 0), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(max(1, all-2*side), 1<<20)}
		return w(gtx)
	})
	return layout.Dimensions{Size: image.Pt(all, d.Size.Y+dp(gtx, under))}
}

func (p *TranscriptCard) head(gtx layout.Context, title string) layout.Dimensions {
	th := p.h.Theme()
	cl := colorsOf(th)
	w := gtx.Constraints.Max.X
	box, gap, edge := dp(gtx, 36), dp(gtx, 4), dp(gtx, 8)
	side, y := dp(gtx, 20), dp(gtx, 16)
	room := w - side - edge - 2*box - gap - edge
	y += at(gtx, image.Pt(side, y), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(room, 1<<20)}
		return para(gtx, th, 18, 23, theme.Black, cl.Fg, title, 0)
	}).Size.Y
	if who := p.o.Author; who != "" {
		y += at(gtx, image.Pt(side, y), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w-2*side, 1<<20)}
			if !p.o.At.IsZero() {
				who = nsStories.T("{author} at {time}", "author", who, "time", clock(p.o.At))
			}
			return para(gtx, th, 13, 18, theme.Regular, cl.Fg, who, 1)
		}).Size.Y
	}
	for i, b := range []struct {
		c    *widget.Clickable
		tip  *TipState
		icon string
		name string
	}{{&p.copyBtn, &p.copyTip, "copy", nsStories.T("Copy")}, {&p.closeBtn, &p.closeTip, "close", nsStories.T("Close")}} {
		at(gtx, image.Pt(w-edge-box-(1-i)*(box+gap), edge), func(gtx layout.Context) layout.Dimensions {
			d := iconButton(gtx, b.c, b.icon, 36, 20, cl.Fg2, cl.BgHover, 8)
			Tooltip(gtx, th, b.tip, b.c.Hovered(), d.Size, Above, b.name, "")
			return d
		})
	}
	return layout.Dimensions{Size: image.Pt(w, y+dp(gtx, 16))}
}

func (p *TranscriptCard) footer(gtx layout.Context, top int) layout.Dimensions {
	th := p.h.Theme()
	cl := colorsOf(th)
	x, y := dp(gtx, 16), dp(gtx, 12)
	gtx.Constraints.Min = image.Point{}
	for _, part := range nsStories.RT("Not what you expected? <language>Change language</language>") {
		link := part.Tag == "language"
		x += at(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			if !link {
				return text(gtx, th, 13, theme.Regular, cl.Fg, part.Text)
			}
			return p.langBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				d := text(gtx, th, 13, theme.Regular, cl.Link, part.Text)
				if p.langBtn.Hovered() {
					fill(gtx, image.Rect(0, d.Size.Y-dp(gtx, 1), d.Size.X, d.Size.Y), cl.Link)
				}
				defer clip.Rect{Max: d.Size}.Push(gtx.Ops).Pop()
				pointer.CursorPointer.Add(gtx.Ops)
				p.langR = image.Rectangle{Max: d.Size}.Add(image.Pt(x, top+y))
				return d
			})
		}).Size.X
	}
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

// languages is the footer's menu: another language is another transcript, and the card closes.
func (p *TranscriptCard) languages() {
	c := p.h.Core()
	if c == nil {
		return
	}
	items := []MenuItem{{Header: nsStories.T("Select transcript language")}}
	for _, l := range c.TranscriptLanguages() {
		items = append(items, MenuItem{Key: l.Code, Label: l.Name, AsIs: true, Radio: true, Checked: l.Code == p.t.Locale, Do: func() {
			p.Dismiss()
			c.Transcribe(p.o.File.ID, l.Code, "transcript-language-change")
		}})
	}
	p.h.ShowOverlay(NewMenuOpts(p.h, items, MenuOpts{Anchor: p.langR.Add(p.Rect().Min), Popover: "bottom-left", OffsetY: 8, TryOpposite: true}))
}

// ConfirmRemoveTranscript asks before a clip's message goes without how its transcript begins
// (RemoveMediaTranscriptPreviewConfirmationModal).
func ConfirmRemoveTranscript(h Host, file string) {
	Confirm(h, nsStories.T("Remove transcript preview?"),
		nsStories.T("This will remove the preview of your clip’s transcript when shared in a conversation. This cannot be undone."),
		nsStories.T("Remove"), true, nil, func() {
			actDo(h, "", func(ctx context.Context, a *core.App) error { return a.RemoveTranscriptPreview(ctx, file) })
		})
}

// ClipAuthor is who m is from, for its clip's transcript.
func ClipAuthor(c *core.App, m *core.Message) string {
	if m.Name != "" || m.User == "" || c == nil {
		return m.Name
	}
	return strings.TrimPrefix(c.S.UserName(m.User), "@")
}

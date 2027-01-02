package videoplayer

import (
	"image"
	"math"
	"time"

	"gioui.org/io/event"
	gkey "gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"

	"github.com/some-du6e/clack/internal/ui/richview"
)

// The keyboard of an audio player: its buttons are an unstyled button and Kit's, and
// Scrubber's thumb has tabIndex 0. Space and Enter press a button; on the scrubber → ↑
// are a second more, ← ↓ one less, PageUp and PageDown a tenth of it all, Home and End
// its ends. The tags are those a video's controls have (keys.go).

// audioControls are the controls in the order they are drawn, with the tag of each.
var audioControls = []struct {
	tag  int
	zone audioZone
}{{fPill, azPlay}, {fScrub, azScrub}, {fExpand, azTranscript}, {fSpeed, azSpeed}, {fMore, azMore}}

// rect is where control k is.
func (z *audioZones) rect(k audioZone) image.Rectangle {
	switch k {
	case azPlay:
		return z.play
	case azScrub:
		return z.scrub
	case azSpeed:
		return z.speed
	case azMore:
		return z.more
	case azTranscript:
		return z.transcript
	}
	return image.Rectangle{}
}

// audioFocusAreas has the keys reach the controls, and draws the ring around the one
// they are on.
func (r *Row) audioFocusAreas(gtx layout.Context, t *tile, s richview.MediaSlot) {
	if r.disabled(s.File) {
		return
	}
	c := r.c
	c.mu.Lock()
	z, focus := t.au.z, t.focus
	c.mu.Unlock()
	pass := pointer.PassOp{}.Push(gtx.Ops)
	defer pass.Pop()
	for _, k := range audioControls {
		at := z.rect(k.zone)
		if at.Empty() {
			continue
		}
		a := clip.Rect(at).Push(gtx.Ops)
		event.Op(gtx.Ops, &t.ftags[k.tag])
		a.Pop()
		if focus == k.tag && c.env.FocusRing != nil {
			rad := gtx.Dp(4)
			switch k.zone {
			case azPlay:
				rad = at.Dx() / 2
			case azScrub:
				rad = gtx.Dp(2)
			}
			c.env.FocusRing(gtx, at, rad)
		}
	}
}

// audioKeys takes the controls' focus and keys.
func (r *Row) audioKeys(gtx layout.Context, t *tile, s richview.MediaSlot) {
	c := r.c
	for _, k := range audioControls {
		tag := &t.ftags[k.tag]
		filters := []event.Filter{gkey.FocusFilter{Target: tag}}
		if k.zone == azScrub {
			for _, n := range sliderKeys {
				filters = append(filters, gkey.Filter{Focus: tag, Name: n})
			}
		} else {
			filters = append(filters, gkey.Filter{Focus: tag, Name: gkey.NameSpace}, gkey.Filter{Focus: tag, Name: gkey.NameReturn})
		}
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			var menu bool
			c.mu.Lock()
			switch e := ev.(type) {
			case gkey.FocusEvent:
				switch {
				case e.Focus:
					t.focus = k.tag
				case t.focus == k.tag:
					t.focus = -1
				}
			case gkey.Event:
				if e.State != gkey.Press || r.disabled(s.File) {
					break
				}
				switch k.zone {
				case azPlay:
					c.audioClickLocked(t)
				case azScrub:
					c.audioKeySeekLocked(t, e.Name)
				default:
					menu = true
				}
			}
			z := t.au.z
			c.mu.Unlock()
			if menu {
				r.audioMenu(gtx, t, s, k.zone, z)
			}
			if c.env.Repaint != nil {
				c.env.Repaint()
			}
		}
	}
}

// audioKeySeekLocked is the scrubber's key n.
func (c *Controller) audioKeySeekLocked(t *tile, n gkey.Name) {
	d := t.durLocked()
	if d <= 0 {
		return
	}
	if v, ok := sliderStep(n, false, t.elapsed.Seconds(), d.Seconds(), 1, 0.1*d.Seconds()); ok {
		c.audioSeekLocked(t, time.Duration(math.Round(v*1000))*time.Millisecond)
	}
}

package huddleui

import (
	"image"
	"image/color"
	"runtime"
	"slices"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/slackc"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The huddle window's large size, Slack's huddle_window_full (the chunks
// shared-js_modern_components_huddle_huddle-window_tsx and client-boot-render,
// build 1798548199):
//
//   - a window wider than 820px is large (getHuddleSurfaceFromWindowSize).
//     HuddleWindowResizeButton in the title bar goes from one size to the other
//     (resizeHuddleWindow: 1680×1050 at least, its right edge staying where it
//     was, kept on the display), and each size comes back where it was left
//     (huddleWindowLayout: lastSurface, compact, expanded).
//   - the people: HuddlePeopleGridView, squares of 106 to 450px 16px apart, at
//     most 12 in a row and 15 a page, screen shares before the people with who
//     shares under them (HuddleScreenshareTileFooter); under the pages, their
//     dots and buttons with the faces of the next ones.
//   - a screen share: HuddleContentActiveView, with HuddleVideoStrip's 150px
//     tiles in a column at its right and HuddleTopToolbar over it: who shares,
//     the zoom (zoom.go), View larger, Open in new window, Back to grid. The
//     first two that somebody starts take the stage by themselves. A click on
//     the screen hides everything else, and another shows it again.
//
// Slack's own extras aren't here: drawing on the screen, effects, and the other
// grid of huddles_new_grids.
const (
	compactMaxW  = 820
	compactWinW  = 589
	compactWinH  = 351
	largeWinW    = 1680
	largeWinH    = 1050
	minWinW      = 455
	minWinH      = 302
	gridGap      = 16
	gridTileMax  = 450
	gridTileMin  = 106
	gridCols     = 12
	gridPage     = 15
	gridPagesH   = 50 // --pagination_gap
	stripW       = 160
	stripTile    = 150
	topBarH      = 36 // .p-huddle_top_toolbar__container, margin 8px
	resizeBtn    = 26 // 22px and 2px around
	shareFooterH = 60
)

// WindowFrame is where a window was: its frame in Gio's screen coordinates, or
// only its size in dp where windows can't be placed (Linux).
type WindowFrame struct {
	X      int  `json:"x,omitempty"`
	Y      int  `json:"y,omitempty"`
	Width  int  `json:"width"`
	Height int  `json:"height"`
	Placed bool `json:"placed,omitempty"`
}

func (f WindowFrame) rect() image.Rectangle {
	return image.Rect(f.X, f.Y, f.X+f.Width, f.Y+f.Height)
}

// WindowLayouts is the huddle window's two sizes and which it had last.
type WindowLayouts struct {
	Large    bool        `json:"large,omitempty"`
	Compact  WindowFrame `json:"compact"`
	Expanded WindowFrame `json:"expanded"`
}

// layoutsHost is a Host that keeps them between launches.
type layoutsHost interface {
	HuddleLayouts() WindowLayouts
	SetHuddleLayouts(WindowLayouts)
}

func (c *Controller) layouts() WindowLayouts {
	if h, ok := c.h.(layoutsHost); ok {
		return h.HuddleLayouts()
	}
	return WindowLayouts{}
}

// keepSoon hands the window's place to the app once it has been still a while.
func (w *window) keepSoon() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.keeping = w.sizes.kept
	if w.keepTimer == nil {
		w.keepTimer = time.AfterFunc(time.Second, func() {
			w.mu.Lock()
			l := w.keeping
			w.keepTimer = nil
			w.mu.Unlock()
			w.c.keepLayouts(l)
		})
	}
}

// keepLayouts hands them to the app to keep.
func (c *Controller) keepLayouts(l WindowLayouts) {
	if h, ok := c.h.(layoutsHost); ok {
		h.SetHuddleLayouts(l)
	}
}

// sizing is a huddle window's place, as the system last told it.
type sizing struct {
	kept     WindowLayouts
	frame    image.Rectangle // on the screen; empty where that isn't told
	disp     app.Display     // which it is on
	size     image.Point     // in dp, this frame
	full     bool            // the system's full screen
	windowed bool            // neither that, nor maximized or minimized

	// side is what of its size was made for a panel at its side, in dp. A size asked
	// for comes some frames later, or never: next is side once it does.
	side, next image.Point
	asking     bool
	asked      time.Time
	askedAt    image.Point // its size then

	// leaving is the size it had filling the display, until the one it had before is
	// back; until calm the system may still be on its way there
	filled  bool
	leaving image.Point
	left    time.Time
	calm    time.Time
}

// calmAfter is how long a window that no longer fills the display takes to settle.
const calmAfter = 400 * time.Millisecond

// settled reports whether the window has its own size, and not one on its way to it.
func (g *sizing) settled(now time.Time) bool {
	return g.windowed && g.leaving == (image.Point{}) && !now.Before(g.calm)
}

// patience is how long a size asked for, or coming back, is waited for.
const patience = 2 * time.Second

// room asks for what a side panel takes, on top of the size there is (or, less than
// nothing, gives it back) and returns the size to ask for.
func (g *sizing) room(by image.Point, now time.Time) image.Point {
	g.next, g.asking, g.asked, g.askedAt = g.side.Add(by), true, now, g.size
	return g.size.Add(by)
}

// giveBack is the size to ask for once no panel is at the side; false where there is
// nothing to give back, or it isn't the time: the window fills the display, or is
// still that big on its way back.
func (g *sizing) giveBack(now time.Time) (image.Point, bool) {
	if g.asking || !g.settled(now) || g.side == (image.Point{}) {
		return image.Point{}, false
	}
	size := g.room(image.Point{}.Sub(g.side), now)
	size = image.Pt(max(size.X, min(g.size.X, minWinW)), max(size.Y, min(g.size.Y, minWinH))) // it was made smaller since
	if size == g.size {
		g.side, g.asking = image.Point{}, false
		return size, false
	}
	return size, true
}

// measured takes the size a frame has.
func (g *sizing) measured(size image.Point, now time.Time) {
	if size != g.size && now.Before(g.calm) { // another step of the way
		g.calm = now.Add(calmAfter)
	}
	g.size = size
	if g.asking && size != g.askedAt {
		g.side, g.asking = g.next, false
	} else if g.asking && now.Sub(g.asked) > patience { // it doesn't come
		g.asking = false
		if g.next.X < g.side.X { // the room is the call's now
			g.side = g.next
		}
	}
	if g.leaving != (image.Point{}) && (size != g.leaving || now.Sub(g.left) > patience) {
		if size != g.leaving {
			g.calm = now.Add(calmAfter)
		}
		g.leaving = image.Point{}
	}
	if g.settled(now) {
		g.keep()
	}
}

// opening are the options of a window that opens as it was left.
func (g *sizing) opening(l WindowLayouts) []app.Option {
	g.kept = l
	f, w, h := l.Compact, compactWinW, compactWinH
	if l.Large {
		f, w, h = l.Expanded, largeWinW, largeWinH
	}
	if !f.Placed && f.Width > 0 {
		w, h = f.Width, f.Height
	}
	out := []app.Option{app.Title("Huddle - " + AppName), app.Size(unit.Dp(w), unit.Dp(h)), app.MinSize(unit.Dp(minWinW), unit.Dp(minWinH))}
	ds := displays()
	if len(ds) == 0 || !f.Placed && !l.Large {
		return out
	}
	r := f.rect()
	if !f.Placed {
		d := primary(ds)
		sz := image.Pt(scaled(w, d), scaled(h, d))
		r = image.Rectangle{Max: sz}.Add(d.WorkArea.Min.Add(d.WorkArea.Size().Sub(sz).Div(2)))
	}
	return append(out, app.Bounds(keepOn(r, nearest(r, ds).WorkArea)))
}

// scaled is n dp in d's screen units.
func scaled(n int, d app.Display) int {
	if d.Scale > 0 {
		return int(float32(n) * d.Scale)
	}
	return n
}

// displays lists the screens; a var for tests.
var displays = func() []app.Display {
	if runtime.GOOS == "linux" {
		return nil
	}
	return app.Displays()
}

func primary(ds []app.Display) app.Display {
	for _, d := range ds {
		if d.Primary {
			return d
		}
	}
	return ds[0]
}

// nearest is the display most of r is on, else the primary one.
func nearest(r image.Rectangle, ds []app.Display) app.Display {
	best, area := primary(ds), 0
	for _, d := range ds {
		if in := r.Intersect(d.WorkArea); in.Dx()*in.Dy() > area {
			best, area = d, in.Dx()*in.Dy()
		}
	}
	return best
}

// keepOn is r moved into area, and cut to it.
func keepOn(r, area image.Rectangle) image.Rectangle {
	w, h := min(r.Dx(), area.Dx()), min(r.Dy(), area.Dy())
	x := max(area.Min.X, min(r.Min.X, area.Max.X-w))
	y := max(area.Min.Y, min(r.Min.Y, area.Max.Y-h))
	return image.Rect(x, y, x+w, y+h)
}

// note takes what the system says of the window. Its size as it is drawn comes with the
// next frame, which keeps both (measured); only moved, there may be none.
func (g *sizing) note(cfg app.Config, now time.Time) {
	filled := cfg.Mode == app.Fullscreen || cfg.Mode == app.Maximized
	if g.filled && !filled {
		g.leaving, g.left = g.size, now
	}
	g.full, g.filled, g.windowed = cfg.Mode == app.Fullscreen, filled, cfg.Mode == app.Windowed
	b := cfg.Bounds()
	if b.Empty() {
		return
	}
	moved := b.Size() == g.frame.Size()
	g.frame, g.disp = b, cfg.Display()
	if moved && g.settled(now) {
		g.keep()
	}
}

func (g *sizing) keep() {
	f := WindowFrame{Width: g.size.X, Height: g.size.Y}
	if !g.frame.Empty() {
		f = WindowFrame{X: g.frame.Min.X, Y: g.frame.Min.Y, Width: g.frame.Dx(), Height: g.frame.Dy(), Placed: true}
	}
	if d := f.Width - scaled(g.size.X, g.disp); f.Placed && max(d, -d) > scaled(40, g.disp) {
		return // one of them is of before
	}
	f.Width -= scaled(g.side.X, g.disp) // the chat's room goes with it
	f.Height -= scaled(g.side.Y, g.disp)
	if f.Width <= 0 || f.Height <= 0 {
		return
	}
	if g.kept.Large = f.Width > scaled(compactMaxW, g.disp); g.kept.Large {
		g.kept.Expanded = f
	} else {
		g.kept.Compact = f
	}
}

// resized is the option that makes the window large, or compact.
func (g *sizing) resized(large bool) app.Option {
	f, w, h := g.kept.Compact, compactWinW, compactWinH
	if large {
		f, w, h = g.kept.Expanded, largeWinW, largeWinH
	}
	if g.frame.Empty() {
		return app.Size(unit.Dp(max(w, f.Width)), unit.Dp(max(h, f.Height)))
	}
	bar := max(0, g.frame.Dy()-scaled(g.size.Y, g.disp)) // the title bar the system draws
	w, h = max(scaled(w, g.disp), f.Width), max(scaled(h, g.disp)+bar, f.Height)
	r := image.Rect(g.frame.Max.X-w, g.frame.Min.Y, g.frame.Max.X, g.frame.Min.Y+h)
	if wa := g.disp.WorkArea; !wa.Empty() {
		r = keepOn(r, wa)
	}
	return app.Bounds(r)
}

// measure takes the window's size as this frame has it.
func (w *window) measure(gtx C) {
	px := max(gtx.Metric.PxPerDp, .1)
	sz := gtx.Constraints.Max
	kept := w.sizes.kept
	w.sizes.measured(image.Pt(int(float32(sz.X)/px+.5), int(float32(sz.Y)/px+.5)), gtx.Now)
	if w.popout == "" && w.w != nil && kept != w.sizes.kept {
		w.keepSoon()
	}
	w.large = w.popout == "" && w.sizes.size.X-w.sizes.side.X > compactMaxW
	if !w.large {
		w.expanded = false
	}
	g := &w.sizes
	if !g.asking && !w.chat.open && !w.panel.shown {
		if size, ok := g.giveBack(gtx.Now); ok { // the panel closed
			w.askSize(size)
		}
		if g.asking || g.side == (image.Point{}) { // else its room is there still
			w.chat.widened, w.panel.widened = false, false
		}
	}
	if gtx.Now.Before(g.calm) { // what waited for it
		gtx.Execute(op.InvalidateCmd{At: g.calm})
	}
}

// askSize asks for a size in dp.
func (w *window) askSize(size image.Point) {
	if w.askedFor != nil {
		w.askedFor(size)
	}
	if w.w != nil {
		win := w.w
		go win.Option(app.Size(unit.Dp(size.X), unit.Dp(size.Y))) // never from a frame (close)
	}
}

// escape leaves full screen, where nothing else takes the key.
func (w *window) escape(gtx C) {
	if !w.sizes.full {
		return
	}
	for {
		e, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			return
		}
		if e, ok := e.(key.Event); ok && e.State == key.Press {
			w.fullScreen(false)
		}
	}
}

// setLarge asks for the other size.
func (w *window) setLarge(large bool) {
	w.expanded = false
	if w.w == nil || w.large == large {
		return
	}
	win, opt := w.w, w.sizes.resized(large)
	w.sizes.room(image.Point{}.Sub(w.sizes.side), time.Now()) // a size of its own, without the panel's room
	w.chat.widened, w.panel.widened = false, false
	go win.Option(opt) // never from a frame (close)
}

// resizeButton is HuddleWindowResizeButton, in the title bar's right.
func (w *window) resizeButton(gtx C, titleH int) {
	cl, b := w.click("resize"), gtx.Dp(resizeBtn)
	if cl.Clicked(gtx) {
		if w.sizes.full {
			w.fullScreen(false)
		} else {
			w.setLarge(!w.large)
		}
	}
	icon, tip := "window-expand", nsHuddles.T("Show large window")
	switch {
	case w.sizes.full: // the screen that filled it may have gone, with its own button
		icon, tip = "window-expand-filled", nsHuddles.T("Exit full screen")
	case w.large:
		icon, tip = "window-contract", nsHuddles.T("Show mini window")
	}
	r := image.Rect(0, 0, b, b).Add(image.Pt(gtx.Constraints.Max.X-b-gtx.Dp(8), (titleH-b)/2))
	ink := w.inks().title
	at(gtx, r.Min, r.Size(), func(gtx C) D {
		return button(gtx, cl, r.Size(), func(gtx C, hov bool) {
			if hov {
				theme.RRect(gtx, image.Rectangle{Max: r.Size()}, gtx.Dp(4), theme.WithAlpha(ink, 0x26))
			}
		}, func(gtx C) D {
			iconAt(gtx, r.Size(), icon, 20, ink)
			aloud.Stands(gtx.Ops, r.Size(), tip)
			return D{}
		})
	})
	if cl.Hovered() {
		w.hintBelow(tip, r)
	}
}

// staged is the screen share on the stage, nil for the people. In the compact
// window there is no grid to go back to.
func (w *window) staged(st huddle.State) *huddle.Video {
	var open []*huddle.Video
	var all []string
	for i := range st.Videos {
		if v := &st.Videos[i]; v.Content {
			if all = append(all, v.Key); !w.c.popped(v.Key) {
				open = append(open, v)
			}
		}
	}
	mine := func(v *huddle.Video) bool {
		return slices.ContainsFunc(st.Participants, func(p huddle.Participant) bool { return p.Self && p.UserID == v.UserID })
	}
	for _, v := range open {
		if !slices.Contains(w.seen, v.Key) && len(open) <= 2 && !mine(v) {
			w.onStage = v.Key
		}
	}
	w.seen = all
	w.shares = w.shares[:0]
	for _, v := range open {
		w.shares = append(w.shares, v.Key)
	}
	for _, v := range open {
		if v.Key == w.onStage {
			return v
		}
	}
	w.onStage, w.expanded = "", false
	if len(open) > 0 && !w.large {
		return open[0]
	}
	return nil
}

// presented is the compact window's BasePresentedItemsPane: the shared screen as
// wide as the window, who speaks small in its corner, and arrows between the
// screens of several. A click makes the window large.
func (w *window) presented(gtx C, s *huddle.Session, st huddle.State, v *huddle.Video, ps []huddle.Participant, cams map[string]string, r image.Rectangle, now time.Time) {
	rad := gtx.Dp(8)
	theme.RRect(gtx, r, rad, bgOverlayDark)
	if img, ok := w.vids.get(s, v.Key); ok {
		at(gtx, r.Min, r.Size(), func(gtx C) D { fit(gtx, img, r.Size(), rad); return D{} })
	} else {
		at(gtx, r.Min, r.Size(), func(gtx C) D {
			centerLabel(gtx, w.th, r.Size(), 13, theme.Bold, hudWhite, nsHuddles.T("Loading screen share…")) // no Slack key
			return D{}
		})
	}
	// Slack's drawing layer over a shared screen (BaseDrawRenderer):
	// Clack draws no annotations, so natively it's empty
	drawP := slackc.Props{"$key": "huddle-draw-" + v.Key, "huddleId": s.RoomID(), "screenShareId": v.Key,
		"isScreenSharing": true, "width": r.Dx(), "height": r.Dy()}
	at(gtx, r.Min, r.Size(), func(gtx C) D { return slackc.Render(gtx, "BaseDrawRenderer", drawP, noNative) })

	big := w.click("share-large")
	if big.Clicked(gtx) {
		w.onStage = v.Key
		w.setLarge(true)
	}
	at(gtx, r.Min, r.Size(), func(gtx C) D {
		return button(gtx, big, r.Size(), func(gtx C, hov bool) {
			if !hov {
				return
			}
			theme.RRect(gtx, image.Rectangle{Max: r.Size()}, rad, color.NRGBA{R: 0x1d, G: 0x1c, B: 0x1d, A: 0x99})
			label := nsHuddles.T("View shared screen")
			ls := labelSize(gtx, w.th, 13, theme.Bold, label)
			box := ls.Add(image.Pt(gtx.Dp(24), gtx.Dp(12)))
			at(gtx, r.Size().Sub(box).Div(2), box, func(gtx C) D {
				theme.RRect(gtx, image.Rectangle{Max: box}, gtx.Dp(8), hudFrame)
				centerLabel(gtx, w.th, box, 13, theme.Bold, hudWhite, label)
				return D{}
			})
		}, func(gtx C) D {
			aloud.Part(gtx.Ops, r.Size(), nsHuddles.T("View shared screen"))
			return D{}
		})
	})
	if p := speaks(ps); p != nil {
		d := min(gtx.Dp(90), r.Dy()/2)
		m := gtx.Dp(8)
		w.tileR(gtx, s, *p, cams[p.AttendeeID], image.Rect(r.Min.X+m, r.Max.Y-m-d, r.Min.X+m+d, r.Max.Y-m), now, rad)
	}
	w.popoutButton(gtx, v, r)
	if i := slices.Index(w.shares, v.Key); len(w.shares) > 1 {
		b := image.Pt(gtx.Dp(24), gtx.Dp(24))
		for k, d := range []struct {
			key, icon, name string
			by              int
		}{{"share-prev", "chevron-left", i18n.L("Previous screen"), -1}, {"share-next", "chevron-right", i18n.L("Next screen"), 1}} {
			cl, to := w.click(d.key), i+d.by
			on := to >= 0 && to < len(w.shares)
			if cl.Clicked(gtx) && on {
				w.onStage = w.shares[to]
				gtx.Execute(op.InvalidateCmd{})
			}
			at(gtx, image.Pt(r.Max.X-gtx.Dp(8)-(2-k)*b.X, r.Max.Y-gtx.Dp(8)-b.Y), b, func(gtx C) D {
				return button(gtx, cl, b, func(gtx C, _ bool) { theme.Fill(gtx, image.Rectangle{Max: b}, hudFrame) }, func(gtx C) D {
					ink := hudWhite
					if !on {
						ink = theme.WithAlpha(hudWhite, 0x66)
					}
					iconAt(gtx, b, d.icon, 16, ink)
					aloud.Unusable(gtx.Ops, b, !on)
					aloud.Stands(gtx.Ops, b, d.name)
					return D{}
				})
			})
		}
	}
}

// speaks is who spoke last of the others, else the first of them.
func speaks(ps []huddle.Participant) *huddle.Participant {
	var out *huddle.Participant
	for i := range ps {
		p := &ps[i]
		if p.Self {
			continue
		}
		if out == nil || p.SpokeAt.After(out.SpokeAt) {
			out = p
		}
	}
	return out
}

// layoutLarge is the large window's stage, in r: a screen share with the people
// beside it, or the grid.
func (w *window) layoutLarge(gtx C, s *huddle.Session, st huddle.State, share *huddle.Video, r image.Rectangle, now time.Time, bars bool) {
	ps := galleryOrder(st, w.c.handQueue())
	if w.c.hideSelf.Load() && len(ps) > 1 {
		ps = withoutSelf(ps)
	}
	cams := map[string]string{}
	var shares []huddle.Video
	for _, v := range st.Videos {
		if !v.Content {
			cams[v.AttendeeID] = v.Key
		} else if !w.c.popped(v.Key) && (share == nil || share.Key != v.Key) {
			shares = append(shares, v)
		}
	}
	selfCam(st, cams)
	w.phase, w.st = st.Phase, st
	ps, pins := w.c.pinnedFirst(st.RoomID, ps)
	g := gallery{w: w, s: s, st: st, ps: ps, cams: cams, shares: shares, now: now}
	switch {
	case share != nil:
		if w.expanded {
			w.layoutShare(gtx, s, share, r, 0)
			if bars {
				w.shareBar(gtx, st, share, r)
			}
			return
		}
		sr := r
		sr.Min.Y += gtx.Dp(8 + topBarH)
		if g.len() > 0 {
			sr.Max.X -= gtx.Dp(stripW)
			w.strip(gtx, g, image.Rect(sr.Max.X, sr.Min.Y, r.Max.X, r.Max.Y))
		}
		w.layoutShare(gtx, s, share, sr.Inset(gtx.Dp(8)), gtx.Dp(12))
		w.shareBar(gtx, st, share, r)
	case pins > 0 && len(cams) > 0:
		area := r.Inset(gtx.Dp(8))
		g.skip = pins
		if g.len() > 0 {
			area.Max.X -= gtx.Dp(stripW)
			w.strip(gtx, g, image.Rect(area.Max.X, r.Min.Y, r.Max.X, r.Max.Y))
		}
		w.pinnedTiles(gtx, s, ps[:pins], cams, area, 0, false, now)
	default:
		w.grid(gtx, g, r)
	}
}

// gallery is who and what has a tile: the screen shares, the people, who is
// being called.
type gallery struct {
	w      *window
	s      *huddle.Session
	st     huddle.State
	ps     []huddle.Participant
	cams   map[string]string
	shares []huddle.Video
	skip   int // the first people, who are on the stage
	now    time.Time
}

func (g gallery) len() int { return len(g.shares) + len(g.ps) - g.skip + len(g.st.Invites) }

// user is who the i-th tile is of.
func (g gallery) user(i int) string {
	if i < len(g.shares) {
		return g.shares[i].UserID
	}
	if i -= len(g.shares) - g.skip; i < len(g.ps) {
		return g.ps[i].UserID
	}
	return g.st.Invites[i-len(g.ps)].UserID
}

func (g gallery) draw(gtx C, i int, r image.Rectangle, footer bool) {
	if i < len(g.shares) {
		g.w.shareTile(gtx, g.s, g.shares[i], r, footer)
		return
	}
	if i -= len(g.shares) - g.skip; i < len(g.ps) {
		g.w.tile(gtx, g.s, g.ps[i], g.cams[g.ps[i].AttendeeID], r, g.now)
		return
	}
	g.w.inviteTile(gtx, g.st.Invites[i-len(g.ps)], r)
}

// gridFit is calculateGridLayout (OJkl): the columns that give n square tiles of
// at most maxT the most room in sz, and the tile's side.
func gridFit(sz image.Point, n, maxCols, maxT, minT int) (cols, side int) {
	top := min(sz.X/max(minT, 1), maxCols, n)
	cols, side = max(top, 1), minT
	area := 0
	for k := top; k > 0; k-- {
		rows := (n + k - 1) / k
		t := min(sz.X/k, maxT, sz.Y/rows)
		if t < minT {
			continue
		}
		if a := t * t; a > area || area == 0 {
			cols, side, area = k, t, a
		}
	}
	return cols, side
}

// grid is HuddlePeopleGridView.
func (w *window) grid(gtx C, g gallery, r image.Rectangle) {
	n := g.len()
	if n == 0 {
		return
	}
	pages := (n + gridPage - 1) / gridPage
	first, shown := w.pageOf(gridPage, n)*gridPage, n
	area := r
	if pages > 1 {
		shown = gridPage // the tiles keep their size on the last page
		area.Max.Y -= gtx.Dp(gridPagesH)
	}
	gap := gtx.Dp(gridGap)
	in := image.Pt(area.Dx()-gap, area.Dy())
	cols, cell := gridFit(in, shown, gridCols, gtx.Dp(gridTileMax)+gap, min(gtx.Dp(gridTileMin), in.X, in.Y))
	side := cell - gap
	if side <= 0 {
		return
	}
	shown = min(gridPage, n-first)
	rows := (shown + cols - 1) / cols
	y := area.Min.Y + (area.Dy()-rows*cell+gap)/2
	for i := 0; i < shown; i++ {
		row, col := i/cols, i%cols
		in := min(cols, shown-row*cols)
		x := area.Min.X + (area.Dx()-in*cell+gap)/2 + col*cell
		g.draw(gtx, first+i, image.Rect(x, y+row*cell, x+side, y+row*cell+side), true)
	}
	if pages > 1 {
		w.pages(gtx, g, pages, image.Rect(r.Min.X, area.Max.Y, r.Max.X, r.Max.Y))
	}
}

// pageOf is the page of per people, out of n, that has the first of those who were shown:
// the small window has fewer on one than the large, and who is shown stays so.
func (w *window) pageOf(per, n int) int {
	w.from = max(0, min(w.from, n-1))
	return w.from / per
}

// pages is the grid's dots and its two buttons, with how many are before and
// after this page and who.
func (w *window) pages(gtx C, g gallery, n int, r image.Rectangle) {
	dot, m := gtx.Dp(6), gtx.Dp(4)
	x := r.Min.X + (r.Dx()-n*(dot+2*m))/2
	page := w.pageOf(gridPage, g.len())
	for i := range n {
		cl := w.click("page:" + itoa(i))
		if cl.Clicked(gtx) {
			w.from = i * gridPage
			gtx.Execute(op.InvalidateCmd{})
		}
		b := image.Pt(dot+2*m, dot+2*m)
		at(gtx, image.Pt(x+i*b.X, r.Max.Y-gtx.Dp(8)-b.Y), b, func(gtx C) D {
			return button(gtx, cl, b, func(gtx C, _ bool) {
				ink := theme.WithAlpha(hudWhite, 0x99)
				if i == page {
					ink = hudWhite
				}
				theme.RRect(gtx, image.Rect(m, m, m+dot, m+dot), dot/2, ink)
			}, func(gtx C) D {
				aloud.Current(gtx.Ops, b, i == page)
				aloud.Stands(gtx.Ops, b, i18n.F("Page {page} of {total}", "page", i+1, "total", n))
				return D{}
			})
		})
	}
	before := page * gridPage
	after := g.len() - before - gridPage
	if page > 0 {
		var who []string
		for i := before - 1; i >= max(0, before-3); i-- {
			who = append(who, g.user(i))
		}
		w.pageButton(gtx, "page-prev", nsHuddles.T("Go to previous page"), before, who, r, -gridPage)
	}
	if after > 0 {
		var who []string
		for i := before + gridPage; i < min(g.len(), before+gridPage+3); i++ {
			who = append(who, g.user(i))
		}
		w.pageButton(gtx, "page-next", nsHuddles.T("Go to next page"), after, who, r, gridPage)
	}
}

// pageButton turns the page by people: to those before for a negative number.
func (w *window) pageButton(gtx C, key, tip string, n int, who []string, r image.Rectangle, by int) {
	cl := w.click(key)
	if cl.Clicked(gtx) {
		w.from = max(0, w.from+by)
		gtx.Execute(op.InvalidateCmd{})
	}
	num := itoa(n)
	look := pageLook(len(who))
	ns := labelSize(gtx, w.th, 15, look, num)
	av, lap := gtx.Dp(20), gtx.Dp(14)
	faces := gtx.Dp(4) + av + (len(who)-1)*lap
	if len(who) == 0 {
		faces = 0
	}
	h := gtx.Dp(32)
	sz := image.Pt(gtx.Dp(8+4+20)+faces+ns.X, h)
	p := image.Pt(r.Min.X+gtx.Dp(8), r.Min.Y+(r.Dy()-h)/2)
	if by > 0 {
		p.X = r.Max.X - gtx.Dp(8) - sz.X
	}
	at(gtx, p, sz, func(gtx C) D {
		return button(gtx, cl, sz, func(gtx C, hov bool) {
			box := image.Rectangle{Max: sz}
			theme.Border(gtx, box.Inset(-1), h/2, 1, color.NRGBA{R: 0x1d, G: 0x1c, B: 0x1d, A: 0x21})
			bg := hudWhite
			if !hov {
				bg = color.NRGBA{R: 0xf8, G: 0xf8, B: 0xf8, A: 0xff}
			}
			theme.RRect(gtx, box, h/2, bg)
		}, func(gtx C) D {
			ic := image.Pt(gtx.Dp(20), h)
			x := gtx.Dp(8)
			if len(who) == 0 {
				x = gtx.Dp(10)
			}
			if by < 0 {
				at(gtx, image.Pt(gtx.Dp(2), 0), ic, func(gtx C) D { iconAt(gtx, ic, "chevron-left", 20, hudInk); return D{} })
				x = gtx.Dp(2 + 20)
			}
			for i, u := range who {
				at(gtx, image.Pt(x+i*lap, (h-av)/2), image.Pt(av, av), func(gtx C) D {
					avatar(gtx, w.th, w.c.h.Images(), w.c.avatarURL(u, av), image.Pt(av, av), gtx.Dp(4))
					return D{}
				})
			}
			x += faces
			at(gtx, image.Pt(x, (h-ns.Y)/2), ns, func(gtx C) D { return w.th.Label(gtx, 15, look, hudInk, num) })
			if by > 0 {
				at(gtx, image.Pt(sz.X-gtx.Dp(2)-ic.X, 0), ic, func(gtx C) D { iconAt(gtx, ic, "chevron-right", 20, hudInk); return D{} })
			}
			aloud.Part(gtx.Ops, sz, tip)
			return D{}
		})
	})
	if cl.Hovered() {
		w.hint(tip, image.Rectangle{Min: p, Max: p.Add(sz)})
	}
}

// strip is HuddleVideoStrip: the tiles in a column, in the middle while they
// fit, else one under the other as it is scrolled.
func (w *window) strip(gtx C, g gallery, r image.Rectangle) {
	n, side, gap := g.len(), gtx.Dp(stripTile), gtx.Dp(2)
	h := side + 2*gap
	x := r.Min.X + gtx.Dp(2)
	defer clip.Rect(r.Inset(-gtx.Dp(8))).Push(gtx.Ops).Pop()
	if n*h <= r.Dy() {
		y := r.Min.Y + (r.Dy()-n*h)/2
		for i := range n {
			g.draw(gtx, i, image.Rect(x, y+gap, x+side, y+gap+side), false)
			y += h
		}
		return
	}
	w.stripList.Axis = layout.Vertical
	glow := gtx.Dp(8) // a speaker's, around their tile
	at(gtx, image.Pt(x-glow, r.Min.Y), image.Pt(side+2*glow, r.Dy()), func(gtx C) D {
		gtx.Constraints = layout.Exact(gtx.Constraints.Max)
		return w.stripList.Layout(gtx, n, func(gtx C, i int) D {
			g.draw(gtx, i, image.Rect(glow, gap, glow+side, gap+side), false)
			return D{Size: image.Pt(side+2*glow, h)}
		})
	})
	if pos := w.stripList.Position; pos.First+pos.Count < n || pos.OffsetLast < 0 { // --gradient:after
		fh := r.Dy() * 15 / 100
		fr := image.Rect(x, r.Max.Y-fh, x+side, r.Max.Y)
		bg := bgOverlayDark
		c := clip.Rect(fr).Push(gtx.Ops)
		paint.LinearGradientOp{Stop1: layout.FPt(image.Pt(0, fr.Min.Y)), Color1: theme.WithAlpha(bg, 0), Stop2: layout.FPt(image.Pt(0, fr.Max.Y)), Color2: bg}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		c.Pop()
	}
}

// shareTile is HuddleScreenshareTile: the screen small, with who shares it in the
// grid, or a mark in the strip. A click puts it on the stage.
func (w *window) shareTile(gtx C, s *huddle.Session, v huddle.Video, r image.Rectangle, footer bool) {
	cl := w.click("share-tile:" + v.Key)
	if cl.Clicked(gtx) {
		w.onStage = v.Key
		gtx.Execute(op.InvalidateCmd{})
	}
	sz, rad := r.Size(), gtx.Dp(tileRadius)
	name := w.c.displayName(v.UserID)
	tip := nsHuddles.T("View {member}’s screen", "member", name)
	at(gtx, r.Min, sz, func(gtx C) D {
		return button(gtx, cl, sz, func(gtx C, _ bool) {
			tileEdge(gtx, sz, rad)
			theme.RRect(gtx, image.Rectangle{Max: sz}, rad, bgOverlayDark)
			img, ok := w.vids.get(s, v.Key)
			if !footer || sz.X < gtx.Dp(150) {
				if ok {
					theme.Image(gtx, img, sz, rad)
				}
				if !footer {
					b := gtx.Dp(28)
					o := image.Pt(sz.X-b-gtx.Dp(5), sz.Y-b-gtx.Dp(5))
					at(gtx, o, image.Pt(b, b), func(gtx C) D {
						theme.RRect(gtx, image.Rect(0, 0, b, b), gtx.Dp(4), color.NRGBA{R: 0x12, G: 0x64, B: 0xa3, A: 0xff})
						iconAt(gtx, image.Pt(b, b), "screen", 20, hudWhite)
						return D{}
					})
				}
				return
			}
			defer clip.UniformRRect(image.Rectangle{Max: sz}, rad).Push(gtx.Ops).Pop()
			fh := gtx.Dp(shareFooterH)
			if ok {
				fit(gtx, img, image.Pt(sz.X, sz.Y-fh), 0)
			}
			theme.Fill(gtx, image.Rect(0, sz.Y-fh, sz.X, sz.Y), hudWhite)
			av, pad := gtx.Dp(36), gtx.Dp(12)
			at(gtx, image.Pt(pad, sz.Y-fh+(fh-av)/2), image.Pt(av, av), func(gtx C) D {
				avatar(gtx, w.th, w.c.h.Images(), w.c.avatarURL(v.UserID, av), image.Pt(av, av), gtx.Dp(8))
				return D{}
			})
			tx := pad + av + pad
			lw := max(0, sz.X-tx-pad)
			at(gtx, image.Pt(tx, sz.Y-fh+gtx.Dp(8)), image.Pt(lw, gtx.Dp(22)), func(gtx C) D {
				return w.th.Label(gtx, 15, theme.Bold, hudInk, name)
			})
			at(gtx, image.Pt(tx, sz.Y-fh+gtx.Dp(30)), image.Pt(lw, gtx.Dp(22)), func(gtx C) D {
				return w.th.Label(gtx, 15, theme.Regular, color.NRGBA{R: 0x61, G: 0x60, B: 0x61, A: 0xff}, nsHuddles.T("Screen share"))
			})
		}, func(gtx C) D {
			aloud.Part(gtx.Ops, sz, tip)
			return D{}
		})
	})
	if cl.Hovered() {
		w.hint(tip, r)
	}
}

// layoutShare is HuddleContentActiveView: the screen in r, zoomed, and a click on
// it hides everything else or brings it back.
func (w *window) layoutShare(gtx C, s *huddle.Session, v *huddle.Video, r image.Rectangle, rad int) {
	if r.Dx() <= 0 || r.Dy() <= 0 {
		return
	}
	if w.expanded {
		theme.Fill(gtx, r, color.NRGBA{A: 0xff})
	}
	img, ok := w.vids.get(s, v.Key)
	at(gtx, r.Min, r.Size(), func(gtx C) D {
		if !ok {
			centerLabel(gtx, w.th, r.Size(), 13, theme.Bold, hudWhite, nsHuddles.T("Loading screen share…")) // no Slack key
			return D{}
		}
		if w.zoom.keyed {
			w.zoom.keyed, w.awake = false, gtx.Now
		}
		if w.zoom.layout(gtx, w, v.Key, img, r.Size(), rad) {
			w.expanded, w.awake = !w.expanded, gtx.Now
			gtx.Execute(op.InvalidateCmd{})
		}
		aloud.Part(gtx.Ops, r.Size(), i18n.F("Screen of {name}", "name", w.c.displayName(v.UserID)))
		drawP := slackc.Props{"$key": "huddle-draw-" + v.Key, "huddleId": s.RoomID(), "screenShareId": v.Key,
			"isScreenSharing": true, "width": r.Dx(), "height": r.Dy()}
		return slackc.Render(gtx, "BaseDrawRenderer", drawP, noNative)
	})
}

// shareBar is HuddleTopToolbar over the screen in r.
func (w *window) shareBar(gtx C, st huddle.State, v *huddle.Video, r image.Rectangle) {
	h := gtx.Dp(topBarH)
	top := r.Min.Y + gtx.Dp(8)
	if w.expanded { // .p-huddle_top_toolbar__gradient
		// whole behind the buttons: they are white, and so may the screen be
		dark := color.NRGBA{R: 0x1d, G: 0x1c, B: 0x1d, A: 0x99}
		gr := image.Rect(r.Min.X, min(r.Max.Y, top+h), r.Max.X, min(r.Max.Y, r.Min.Y+gtx.Dp(85)))
		theme.Fill(gtx, image.Rect(r.Min.X, r.Min.Y, r.Max.X, gr.Min.Y), dark)
		c := clip.Rect(gr).Push(gtx.Ops)
		paint.LinearGradientOp{Stop1: layout.FPt(image.Pt(0, gr.Min.Y)), Color1: dark,
			Stop2: layout.FPt(image.Pt(0, gr.Max.Y)), Color2: theme.WithAlpha(dark, 0)}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		c.Pop()
	}
	// who shares, whose profile a click opens
	cl := w.click("share-who")
	if cl.Clicked(gtx) {
		w.openProfile(v.UserID)
	}
	name, sub := w.c.displayName(v.UserID), nsHuddles.T("Screen share")
	sub13 := labelSize(gtx, w.th, 13, theme.Regular, sub)
	x := r.Max.X - gtx.Dp(8)
	btn := func(id, icon, tip string, do func()) {
		b := image.Pt(h, h)
		x -= b.X
		p := image.Pt(x, top)
		c := w.click(id)
		if c.Clicked(gtx) {
			do()
			gtx.Execute(op.InvalidateCmd{})
		}
		at(gtx, p, b, func(gtx C) D {
			return button(gtx, c, b, nil, func(gtx C) D {
				ink := theme.WithAlpha(hudWhite, 0xb3)
				if c.Hovered() {
					ink = theme.WithAlpha(hudWhite, 0x80)
				}
				iconAt(gtx, b, icon, 20, ink)
				aloud.Stands(gtx.Ops, b, tip)
				return D{}
			})
		})
		if c.Hovered() {
			w.hintBelow(tip, image.Rectangle{Min: p, Max: p.Add(b)})
		}
		x -= gtx.Dp(2)
	}
	btn("share-grid", "close", nsHuddles.T("Back to grid"), func() { w.onStage, w.expanded = "", false })
	if w.c.popoutOn() {
		btn("share-popout", "open-in-window", nsHuddles.T("Open in new window"), func() { w.c.OpenPopout(v.Key, v.UserID) })
	}
	if w.sizes.full {
		btn("share-full", "window-expand-filled", nsHuddles.T("Exit full screen"), func() { w.fullScreen(false) })
	} else {
		btn("share-full", "window-expand", nsHuddles.T("Go full screen"), func() { w.fullScreen(true) })
	}
	x -= gtx.Dp(4)
	theme.Fill(gtx, image.Rect(x-max(1, gtx.Dp(1)), top+(h-gtx.Dp(18))/2, x, top+(h+gtx.Dp(18))/2), theme.WithAlpha(hudWhite, 0x4d))
	x -= gtx.Dp(4)
	x = w.zoom.bar(gtx, w, x, top, h)
	if !w.c.on(ExpNewGrids) {
		x -= gtx.Dp(connBtnW + 12)
		w.connectionButton(gtx, st, image.Pt(x, top+(h-gtx.Dp(connBtnH))/2))
	}

	av := gtx.Dp(36)
	lx := r.Min.X + gtx.Dp(8)
	room := max(0, x-lx-av-gtx.Dp(12+8+8)-sub13.X)
	mac := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(room, h)}
	nd := w.th.Label(g, 15, theme.Bold, hudWhite, name)
	call := mac.Stop()
	bw := av + gtx.Dp(12) + nd.Size.X
	at(gtx, image.Pt(lx, top), image.Pt(bw, h), func(gtx C) D {
		return button(gtx, cl, image.Pt(bw, h), nil, func(gtx C) D {
			avatar(gtx, w.th, w.c.h.Images(), w.c.avatarURL(v.UserID, av), image.Pt(av, av), gtx.Dp(8))
			return at(gtx, image.Pt(av+gtx.Dp(12), (h-nd.Size.Y)/2), nd.Size, func(gtx C) D { call.Add(gtx.Ops); return nd })
		})
	})
	if sx := lx + bw + gtx.Dp(8); sx+sub13.X <= x {
		at(gtx, image.Pt(sx, top+(h-sub13.Y)/2), sub13, func(gtx C) D {
			return w.th.Label(gtx, 13, theme.Regular, theme.WithAlpha(hudWhite, 0xb3), sub)
		})
	}
}

// barsFor is how long the bars stay over a screen alone once nothing moves
// (useWindowInteractivity).
const barsFor = 1800 * time.Millisecond

// bars reports whether the bars are drawn: always, but over a screen alone.
func (w *window) bars(gtx C) bool {
	for {
		e, ok := gtx.Event(pointer.Filter{Target: &w.awake, Kinds: pointer.Move | pointer.Drag | pointer.Press | pointer.Scroll})
		if !ok {
			break
		}
		if _, ok := e.(pointer.Event); ok {
			w.awake = gtx.Now
		}
	}
	if !w.expanded || w.more != nil || w.video != nil || w.audio != nil || w.leaveMenu != nil || w.stick != nil || w.quick != nil {
		return true
	}
	if until := w.awake.Add(barsFor); gtx.Now.Before(until) {
		gtx.Execute(op.InvalidateCmd{At: until})
		return true
	}
	return false
}

// listen is the area bars hears the pointer over: all of it, whatever is there.
func (w *window) listen(gtx C, sz image.Point) {
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &w.awake)
}

// fullScreen is HuddleToolbarFullscreenButton: the whole display, with only the
// shared screen on it.
func (w *window) fullScreen(on bool) {
	w.expanded, w.awake = on, time.Now()
	if !on && w.leftFull != nil {
		w.leftFull()
	}
	if w.w == nil {
		return
	}
	opt := app.Windowed.Option()
	if on {
		opt = app.Fullscreen.Option()
	}
	win := w.w
	go win.Option(opt)
}

// largeUI is what the large window adds to one.
type largeUI struct {
	leftFull  func()                 // tests
	askedFor  func(size image.Point) // tests
	large     bool                   // this frame's size
	sizes     sizing                 // large.go
	onStage   string                 // the screen share on the stage, by video key
	shares    []string               // those this window has
	seen      []string               // and those in windows of their own
	expanded  bool                   // only the screen: Slack's isFullscreen
	from      int                    // the first person of the page that is shown
	stripList widget.List
	zoom      zoom          // zoom.go
	awake     time.Time     // the pointer last moved, or a key was pressed
	keeping   WindowLayouts // for keepTimer, under mu
	keepTimer *time.Timer
}

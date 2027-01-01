package huddleui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/slack"
)

// crowd is the window in a huddle of n, some of them with a camera on or a screen
// shared.
func crowd(t *testing.T, dark bool, n int) (*shotEnv, *huddle.Session, func(shares ...int)) {
	e, s := windowShotEnv(t, dark, 2)
	var users []slack.User
	var more []huddle.Participant
	for i := 2; i < n; i++ {
		id := fmt.Sprintf("U0CROWD%03d", i)
		u := slack.User{ID: id, Name: fmt.Sprintf("crowd%d", i), RealName: fmt.Sprintf("Person Number %d", i)}
		u.Profile.Image72 = "https://avatars.test/" + id + ".png"
		u.Profile.Image192, u.Profile.Image512 = u.Profile.Image72, u.Profile.Image72
		users = append(users, u)
		more = append(more, huddle.Participant{UserID: id, AttendeeID: "att-" + id, InMedia: true, Muted: i%3 == 0})
	}
	e.h.app.S.PutUsers(users)
	tweak := e.w.tweak
	share := func(who ...int) {
		e.w.tweak = func(st *huddle.State) {
			tweak(st)
			st.Participants = append(st.Participants, more...)
			st.Videos = nil
			for _, i := range who {
				p := st.Participants[i]
				st.Videos = append(st.Videos, huddle.Video{Key: fmt.Sprintf("share-%d", i), AttendeeID: p.AttendeeID, UserID: p.UserID, Content: true, W: 1280, H: 720})
			}
		}
	}
	share()
	return e, s, share
}

// testScreen is a picture to stand for a shared screen.
func testScreen() paint.ImageOp {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for y := range 720 {
		for x := range 1280 {
			c := color.RGBA{0xf4, 0xf4, 0xf4, 0xff}
			if x%160 < 4 || y%90 < 4 {
				c = color.RGBA{0x12, 0x64, 0xa3, 0xff}
			}
			if x < 320 && y < 180 {
				c = color.RGBA{0xe0, 0x1e, 0x5a, 0xff}
			}
			img.Set(x, y, c)
		}
	}
	return paint.NewImageOp(img)
}

// The large window has the people in a grid, by pages, and a screen share on its
// stage with the people beside it.
func TestLargeWindow(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := map[bool]string{true: "-dark"}[dark]
		for _, n := range []int{2, 5, 20} {
			e, _, _ := crowd(t, dark, n)
			settle(t, e, 1280, 800)
			render(t, fmt.Sprintf("large-%d%s", n, name), 1280, 800, func(gtx C) { e.w.layout(gtx) })
			if !e.w.large {
				t.Fatal("1280 wide, and compact")
			}
			got := strings.Join(hudStrings(hudSurface{w: 1280, h: 800, draw: func(gtx C) { e.w.layout(gtx) }}), "\n")
			if want := fmt.Sprintf("%d people", n); !strings.Contains(got, want) {
				t.Errorf("no %q in %q", want, got)
			}
			if n == 20 {
				if !strings.Contains(got, "5") {
					t.Errorf("no count of who is on the next page: %q", got)
				}
				e.w.click("page-next").Click()
				render(t, "large-20-next"+name, 1280, 800, func(gtx C) { e.w.layout(gtx) })
				render(t, "large-20-next"+name, 1280, 800, func(gtx C) { e.w.layout(gtx) })
				if e.w.page != 1 {
					t.Errorf("page %d", e.w.page)
				}
			}
		}
		e, _, share := crowd(t, dark, 9)
		e.w.vids.set = map[string]paint.ImageOp{"share-1": testScreen(), "share-2": testScreen()}
		settle(t, e, 1280, 800)
		share(1)
		render(t, "large-share"+name, 1280, 800, func(gtx C) { e.w.layout(gtx) })
		if e.w.onStage != "share-1" {
			t.Errorf("somebody's screen doesn't take the stage: %q", e.w.onStage)
		}
		e.w.zoom.set(2, f32.Pt(-400, -200))
		render(t, "large-share-zoom"+name, 1280, 800, func(gtx C) { e.w.layout(gtx) })
		e.w.expanded, e.w.awake = true, time.Now()
		render(t, "large-share-only"+name, 1280, 800, func(gtx C) { e.w.layout(gtx) })
		e.w.expanded = false
		share(1, 2)
		for range 2 {
			render(t, "large-share-two"+name, 1280, 800, func(gtx C) { e.w.layout(gtx) })
		}
		e.w.click("share-grid").Click()
		for range 2 {
			render(t, "large-share-grid"+name, 1280, 800, func(gtx C) { e.w.layout(gtx) })
		}
		if e.w.onStage != "" {
			t.Errorf("back to the grid, and %q is on the stage", e.w.onStage)
		}
		e.w.click("share-tile:share-1").Click()
		for range 2 {
			render(t, "large-share-strip"+name, 900, 500, func(gtx C) { e.w.layout(gtx) })
		}
		if e.w.onStage != "share-1" {
			t.Errorf("a click on the screen in the grid: %q", e.w.onStage)
		}
		render(t, "compact-share"+name, 589, 351, func(gtx C) { e.w.layout(gtx) })
		if e.w.large || e.w.expanded {
			t.Error("589 wide, and large")
		}
	}
}

func TestGridFit(t *testing.T) {
	for _, c := range []struct {
		w, h, n    int
		cols, side int
	}{
		{1256, 680, 1, 1, 466}, {1256, 680, 2, 2, 466}, {1256, 680, 3, 3, 418},
		{1256, 680, 5, 3, 340}, {1256, 680, 15, 5, 226}, {400, 200, 15, 3, 106},
	} {
		if cols, side := gridFit(image.Pt(c.w, c.h), c.n, 12, 466, 106); cols != c.cols || side != c.side {
			t.Errorf("%d in %d×%d: %d of %d, want %d of %d", c.n, c.w, c.h, cols, side, c.cols, c.side)
		}
	}
}

// Each size comes back where it was left, on a display that is there.
func TestHuddleWindowSizes(t *testing.T) {
	d := app.Display{Bounds: image.Rect(0, 0, 1512, 982), WorkArea: image.Rect(0, 38, 1512, 944), Scale: 1, Primary: true}
	defer func(f func() []app.Display) { displays = f }(displays)
	displays = func() []app.Display { return []app.Display{d} }
	bounds := func(opts ...app.Option) image.Rectangle {
		var c app.Config
		for _, o := range opts {
			o(unit.Metric{PxPerDp: 1, PxPerSp: 1}, &c)
		}
		return c.Bounds()
	}
	var g sizing
	if b := bounds(g.opening(WindowLayouts{})...); !b.Empty() {
		t.Errorf("the first time it is placed at %v", b)
	}
	if b := bounds(g.opening(WindowLayouts{Large: true})...); b != d.WorkArea {
		t.Errorf("large for the first time: %v", b)
	}
	kept := WindowLayouts{Compact: WindowFrame{X: 1400, Y: 900, Width: 600, Height: 380, Placed: true}}
	if b := bounds(g.opening(kept)...); b != image.Rect(912, 564, 1512, 944) {
		t.Errorf("half off the screen: %v", b)
	}

	g = sizing{frame: image.Rect(800, 100, 1389, 479), disp: d, size: image.Pt(589, 351)}
	g.keep()
	if g.kept.Large || g.kept.Compact.Width != 589 {
		t.Errorf("kept %+v", g.kept)
	}
	if b := bounds(g.resized(true)); b != d.WorkArea {
		t.Errorf("made large: %v", b)
	}
	g.frame, g.size = image.Rect(100, 100, 1300, 900), image.Pt(1200, 772)
	g.keep()
	if !g.kept.Large || g.kept.Expanded.Width != 1200 || g.kept.Compact.X != 800 {
		t.Errorf("kept %+v", g.kept)
	}
	if b := bounds(g.resized(false)); b != image.Rect(711, 100, 1300, 479) {
		t.Errorf("made small, by its right edge: %v", b)
	}
}

// What a side panel adds to the window is not part of either size, and goes when the
// panel does; nor is the whole display's size, which the window still has for a while
// after it leaves it.
func TestHuddleWindowSideRoom(t *testing.T) {
	d := app.Display{Bounds: image.Rect(0, 0, 1512, 982), WorkArea: image.Rect(0, 38, 1512, 944), Scale: 1, Primary: true}
	now := time.Now()
	// at is a change of size as macOS tells it: the place, then a frame of that size
	at := func(g *sizing, mode app.WindowMode, r image.Rectangle) {
		t.Helper()
		var c app.Config
		app.Bounds(r)(unit.Metric{PxPerDp: 1, PxPerSp: 1}, &c)
		c.Mode = mode
		g.note(c, now)
		g.disp = d
		g.measured(image.Pt(r.Dx(), r.Dy()-28), now)
	}
	large := WindowFrame{X: 50, Y: 60, Width: 1200, Height: 800, Placed: true}
	g := sizing{kept: WindowLayouts{Expanded: large}, disp: d}
	small := image.Rect(300, 100, 300+589, 480)
	at(&g, app.Windowed, small)
	if g.kept.Large || g.kept.Compact.rect() != small {
		t.Fatalf("small: %+v", g.kept)
	}
	want := g.kept
	if sz := g.room(image.Pt(chatPanelW, 168), now); sz != image.Pt(589+chatPanelW, 352+168) {
		t.Errorf("with the chat it asks for %v", sz)
	}
	at(&g, app.Windowed, small) // drawn once more as it was
	if g.kept != want {
		t.Errorf("before it grows: %+v", g.kept)
	}
	wide := image.Rect(300, 100, 300+589+chatPanelW, 480+168)
	at(&g, app.Windowed, wide)
	if g.kept != want || g.side != image.Pt(chatPanelW, 168) {
		t.Errorf("with the chat: %+v, beside it %v", g.kept, g.side)
	}
	if sz := g.room(image.Point{}.Sub(g.side), now); sz != image.Pt(589, 352) {
		t.Errorf("without the chat it asks for %v", sz)
	}
	at(&g, app.Windowed, small)
	if g.kept != want || g.side != (image.Point{}) {
		t.Errorf("without the chat: %+v, beside it %v", g.kept, g.side)
	}

	// a desktop that gives no more room
	g.room(image.Pt(chatPanelW, 0), now)
	now = now.Add(patience + time.Second)
	at(&g, app.Windowed, small)
	if g.asking || g.side != (image.Point{}) {
		t.Errorf("still waiting: %+v", g)
	}

	// the whole display, and back: where windows aren't placed the old size is drawn
	// once more, after the mode
	at(&g, app.Windowed, large.rect())
	want = g.kept
	at(&g, app.Fullscreen, d.Bounds)
	g.note(app.Config{Mode: app.Windowed}, now)
	g.measured(image.Pt(1512, 982-28), now)
	if g.kept != want {
		t.Errorf("the display's size was kept: %+v", g.kept)
	}
	at(&g, app.Windowed, large.rect())
	if g.kept != want {
		t.Errorf("back: %+v, was %+v", g.kept, want)
	}
}

// Full screen can always be left: the screen that filled it may go, and the people are
// then over the whole display.
func TestLeaveFullScreen(t *testing.T) {
	e, _, share := crowd(t, false, 5)
	e.w.vids.set = map[string]paint.ImageOp{"share-1": testScreen()}
	share(1)
	h := &hand{t: t, e: e, r: new(input.Router), w: 1280, h: 800}
	h.frame()
	e.w.sizes.full, e.w.expanded = true, true
	h.frame()
	share()
	h.frame()
	render(t, "large-full-people", 1280, 800, e.w.layout)
	left := 0
	e.w.leftFull = func() { left++; e.w.sizes.full = false }
	e.w.click("resize").Click()
	h.frame()
	if left != 1 {
		t.Errorf("the button at the top: left %d times", left)
	}

	esc := func() {
		h.r.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
		h.frame()
		h.frame()
	}
	e.w.sizes.full = true
	h.frame()
	e.w.openPeople(e.c.Session())
	h.frame()
	h.frame()
	if e.w.people == nil {
		t.Fatal("no list of people")
	}
	esc()
	if left != 1 || e.w.people != nil {
		t.Errorf("Escape with the people open: left %d times, the people open: %v", left, e.w.people != nil)
	}
	esc()
	if left != 2 {
		t.Errorf("Escape: left %d times", left)
	}
	esc()
	if left != 2 {
		t.Errorf("Escape in a window: left %d times", left)
	}
}

func TestZoom(t *testing.T) {
	z := zoom{box: image.Pt(1000, 600)}
	z.step(-.1)
	if z.scale() != 1 || z.pan != (f32.Point{}) {
		t.Errorf("under 1: %+v", z)
	}
	z.set(2, f32.Pt(200, 100)) // what is under the pointer stays there
	if z.pan != f32.Pt(-200, -100) || z.level() != .5 {
		t.Errorf("about a point: %+v", z)
	}
	z.move(f32.Pt(-9999, 9999))
	if z.pan != f32.Pt(-500, 300) {
		t.Errorf("past the edge: %v", z.pan)
	}
	z.set(9, f32.Point{})
	if z.scale() != zoomMax {
		t.Errorf("over 3: %v", z.scale())
	}
	z.set(1, f32.Point{})
	if z.pan != (f32.Point{}) {
		t.Errorf("all of it, off its middle: %v", z.pan)
	}
}

// With the pointer and the keys: a click on the screen hides the rest, a drag
// moves it, the wheel zooms about the pointer, and alone it loses the bars once
// nothing moves.
func TestSharedScreenByHand(t *testing.T) {
	e, _, share := crowd(t, false, 4)
	e.w.vids.set = map[string]paint.ImageOp{"share-1": testScreen()}
	settle(t, e, 1280, 800)
	share(1)
	var (
		r   input.Router
		ops op.Ops
		now = time.Now()
		at  time.Duration
	)
	draw := func() string {
		var got string
		for range 2 {
			ops.Reset()
			gtx := shotCtx(&ops, 1280, 800)
			gtx.Source, gtx.Now = r.Source(), now
			e.w.layout(gtx)
			r.Frame(&ops)
		}
		got = strings.Join(hudStrings(hudSurface{w: 1280, h: 800, draw: func(gtx C) { gtx.Now = now; e.w.layout(gtx) }}), "\n")
		return got
	}
	mouse := func(k pointer.Kind, x, y float32, scroll float32, mod key.Modifiers) {
		at += 20 * time.Millisecond
		ev := pointer.Event{Kind: k, Source: pointer.Mouse, Position: f32.Pt(x, y), Time: at, Modifiers: mod, Scroll: f32.Pt(0, scroll)}
		if k == pointer.Press || k == pointer.Move && mod == key.ModShift {
			ev.Buttons = pointer.ButtonPrimary
		}
		ev.Modifiers &^= key.ModShift
		r.Queue(ev)
		draw()
	}
	click := func(x, y float32) { mouse(pointer.Press, x, y, 0, 0); mouse(pointer.Release, x, y, 0, 0) }
	draw()
	z := &e.w.zoom

	// the wheel: with Ctrl about the pointer, without it the screen moves
	mouse(pointer.Scroll, 700, 400, -120, key.ModCtrl) // two pixels a dp
	if z.scale() < 1.7 || z.scale() > 1.9 || z.pan == (f32.Point{}) {
		t.Fatalf("Ctrl and the wheel: %v, %v", z.scale(), z.pan)
	}
	was := z.pan
	mouse(pointer.Scroll, 700, 400, 30, 0)
	if z.pan.Y != was.Y-30 || z.scale() < 1.7 {
		t.Errorf("the wheel: %v, was %v", z.pan, was)
	}
	// two fingers
	by := z.scale()
	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(700, 400), Pinch: true, Modifiers: key.ModCtrl, Scroll: f32.Pt(0, 2*-100*.0953)}) // a tenth larger
	if draw(); z.scale() < by*1.095 || z.scale() > by*1.105 {
		t.Errorf("a pinch: %v, was %v", z.scale(), by)
	}
	// a drag is not a click
	was = z.pan
	mouse(pointer.Press, 500, 300, 0, 0)
	mouse(pointer.Move, 540, 320, 0, key.ModShift)
	mouse(pointer.Release, 540, 320, 0, 0)
	if z.pan != was.Add(f32.Pt(40, 20)) || e.w.expanded {
		t.Errorf("dragged to %v from %v, alone %v", z.pan, was, e.w.expanded)
	}
	for _, c := range []struct {
		name key.Name
		want float32
	}{{"0", 1}, {"+", 1.1}, {"+", 1.2}, {"-", 1.1}} {
		r.Queue(key.Event{Name: c.name, State: key.Press})
		if draw(); z.scale() != c.want {
			t.Errorf("%q: %v, want %v", c.name, z.scale(), c.want)
		}
	}

	// a click: only the screen, and its bars while something moves
	click(500, 300)
	if !e.w.expanded {
		t.Fatal("a click did nothing")
	}
	if got := draw(); !strings.Contains(got, "Leave") || !strings.Contains(got, "Screen share") {
		t.Errorf("the bars went at once: %q", got)
	}
	now = now.Add(barsFor)
	if got := draw(); strings.Contains(got, "Leave") || strings.Contains(got, "Screen share") {
		t.Errorf("nothing moves, and the bars stay: %q", got)
	}
	mouse(pointer.Move, 510, 300, 0, 0)
	if got := draw(); !strings.Contains(got, "Leave") {
		t.Errorf("the pointer moved, and no bars: %q", got)
	}
	click(500, 300)
	now = now.Add(time.Minute)
	if got := draw(); e.w.expanded || !strings.Contains(got, "Leave") {
		t.Errorf("another click: alone %v, %q", e.w.expanded, got)
	}
}

package ui

import (
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/slackc"
)

// monkeyWindows are the conversations' own windows of a round, which the test draws.
type monkeyWindows struct {
	m   *monkey
	all []*monkeyWindow
	was func(*ownWindow)
	n   int
}

type monkeyWindow struct {
	w    *ownWindow
	r    input.Router
	ops  op.Ops
	size image.Point
	n    int
}

var monkeyOwnSizes = []image.Point{{380, 400}, {700, 600}, {960, 720}, {1200, 800}}

func takeMonkeyWindows(m *monkey) *monkeyWindows {
	s := &monkeyWindows{m: m, was: openOwnWindow}
	m.e.a.winLive.Store(new(app.Window)) // one that isn't on any screen can be asked to come forward
	m.e.a.winEvented.Store(true)
	openOwnWindow = func(w *ownWindow) {
		s.n++
		s.all = append(s.all, &monkeyWindow{w: w, n: s.n, size: monkeyOwnSizes[m.rnd.IntN(len(monkeyOwnSizes))]})
	}
	return s
}

func (s *monkeyWindows) end() {
	slackc.LockFrame()
	s.m.e.a.closeOwnWindows()
	slackc.UnlockFrame()
	openOwnWindow = s.was
}

// frame draws them, and lets go of those that closed, as their own loop does.
func (s *monkeyWindows) frame() {
	a := s.m.e.a
	for _, w := range slices.Clone(s.all) {
		w.w.mu.Lock()
		closed := w.w.closed
		w.w.mu.Unlock()
		if closed {
			slackc.LockFrame()
			a.ownGone(w.w)
			slackc.UnlockFrame()
			s.all = slices.DeleteFunc(s.all, func(o *monkeyWindow) bool { return o == w })
			continue
		}
		w.ops.Reset()
		began := time.Now()
		w.w.frame(app.FrameEvent{Now: began, Size: w.size, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Source: w.r.Source()}, &w.ops)
		w.r.Frame(&w.ops)
		if took := time.Since(began); took > monkeySlow {
			s.m.find("slow frame of a window of its own", "", took.Milliseconds())
		}
	}
	if a.own != nil {
		s.m.find("the app is left in a window of its own", "", 0)
	}
	if n := len(a.owns); n > ownMost || n != len(s.all) {
		s.m.find("windows nobody knows of", fmt.Sprintf("%d, of %d", n, len(s.all)), 0)
	}
}

// find is a find in w, with its picture.
func (s *monkeyWindows) find(w *monkeyWindow, what, more string) {
	if f := s.m.found; f.of[what] == nil && s.m.e.gpu != nil {
		name := fmt.Sprintf("own-%03d.png", len(f.of)+1)
		more += " " + name
		if g, err := headless.NewWindow(w.size.X, w.size.Y); err == nil {
			defer g.Release()
			img := image.NewRGBA(image.Rectangle{Max: w.size})
			if g.Frame(&w.ops) == nil && g.Screenshot(img) == nil {
				if out, err := os.Create(filepath.Join(f.dir, name)); err == nil {
					_ = png.Encode(out, img)
					_ = out.Close()
				}
			}
		}
	}
	s.m.find(what, more, 0)
}

// does takes a step that is about the windows, or in one of them.
func (s *monkeyWindows) does() bool {
	m := s.m
	a := m.e.a
	if a.Core() == nil {
		return false
	}
	switch n := m.rnd.IntN(100); {
	case n < 4 || n < 15 && len(s.all) == 0:
		route := "c/" + m.chans[m.rnd.IntN(len(m.chans))]
		if tl := a.Core().S.Timeline(Route(route).Channel()); tl != nil && len(tl.Msgs) > 0 && m.rnd.IntN(3) == 0 {
			route += "/t/" + tl.Msgs[m.rnd.IntN(len(tl.Msgs))].TS
		}
		m.did("%s in a window of its own", route)
		a.OpenInWindow(route)
	case len(s.all) == 0:
		return false
	case n < 6:
		w := s.any()
		m.did("window %d closes", w.n)
		w.w.shut()
	case n < 10:
		s.looksAt(m.rnd.IntN(len(s.all)+1) - 1)
	case n < 11:
		w := s.any()
		w.size = monkeyOwnSizes[m.rnd.IntN(len(monkeyOwnSizes))]
		m.did("window %d is %v", w.n, w.size)
	case n < 45:
		s.in(s.any())
	default:
		return false
	}
	for range 3 {
		m.frame()
	}
	if m.rnd.IntN(3) == 0 {
		m.frames(time.Duration(m.rnd.IntN(300)) * time.Millisecond)
	}
	return true
}

func (s *monkeyWindows) any() *monkeyWindow { return s.all[s.m.rnd.IntN(len(s.all))] }

// looksAt has the focus go to a window, or to the main one.
func (s *monkeyWindows) looksAt(i int) {
	s.m.did("the focus goes to window %d", i)
	slackc.LockFrame()
	defer slackc.UnlockFrame()
	for k, w := range s.all {
		w.w.configured(app.Config{Mode: app.Windowed, Focused: k == i})
	}
	s.m.e.a.setFocused(i < 0)
}

// in does something in w.
func (s *monkeyWindows) in(w *monkeyWindow) {
	m := s.m
	p, what := m.pointAmong(placesIn(&w.r, w.size), w.size)
	pt := f32.Pt(float32(p.X), float32(p.Y))
	move := pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pt}
	press := func(b pointer.Buttons, mods key.Modifiers) {
		w.r.Queue(move, pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: b, Position: pt, Modifiers: mods},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pt, Modifiers: mods})
	}
	stroke := func(k key.Name, mods key.Modifiers) {
		m.did("window %d: key %v%s", w.n, mods, k)
		w.r.Queue(key.Event{Name: k, Modifiers: mods, State: key.Press}, key.Event{Name: k, Modifiers: mods, State: key.Release})
	}
	switch n := m.rnd.IntN(100); {
	case n < 42:
		mods := []key.Modifiers{0, 0, 0, 0, key.ModShortcut, key.ModShift}[m.rnd.IntN(6)]
		m.did("window %d: click %v%v %q", w.n, mods, p, what)
		press(pointer.ButtonPrimary, mods)
	case n < 54:
		m.did("window %d: right click %v %q", w.n, p, what)
		press(pointer.ButtonSecondary, 0)
	case n < 62:
		m.did("window %d: over %v %q", w.n, p, what)
		w.r.Queue(move)
		m.frames(300 * time.Millisecond)
	case n < 70:
		dy := float32(m.rnd.IntN(3000) - 1500)
		m.did("window %d: scroll %v %v", w.n, p, dy)
		w.r.Queue(move, pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: pt, Scroll: f32.Pt(0, dy)})
	case n < 82:
		word := monkeyWords[m.rnd.IntN(len(monkeyWords))]
		m.did("window %d: type %q", w.n, word)
		st := w.r.EditorState()
		w.r.Queue(key.EditEvent{Range: st.Selection.Range, Text: word})
	case n < 93:
		stroke(monkeyKeys[m.rnd.IntN(len(monkeyKeys))], pick(m.rnd, 0, 0, 0, key.ModShift, key.ModShortcut))
	default:
		stroke(key.Name(monkeyMods[m.rnd.IntN(len(monkeyMods)):][:1]), pick(m.rnd, key.ModShortcut, key.ModShortcut|key.ModShift))
	}
}

func pick[T any](r *rand.Rand, of ...T) T { return of[r.IntN(len(of))] }

// hearing looks at what a screen reader is told of each.
func (s *monkeyWindows) hearing() {
	for _, w := range s.all {
		all := aloud.Read(&w.r, w.size)
		if len(all) == 0 {
			s.find(w, "aloud: nothing, in a window of its own", "")
		}
		for _, it := range all {
			holds := func(f aloud.Item) bool { return f.Kind == aloud.Field && f.At.In(it.At) && f.At != it.At }
			if it.Name == "" && it.At.Dx() > 14 && !slices.ContainsFunc(all, holds) {
				s.find(w, fmt.Sprintf("aloud: no words for %dx%d, in a window of its own", it.At.Dx(), it.At.Dy()), fmt.Sprint(it.At))
			}
		}
	}
}

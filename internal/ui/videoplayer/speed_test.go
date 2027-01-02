package videoplayer

import (
	"image"
	"slices"
	"testing"
	"time"

	gkey "gioui.org/io/key"
	"gioui.org/io/pointer"
)

// The speed of a video: the button over it or the gear of a small one, by pointer and by
// key, and the player that follows the pref, a new one too.
func TestVideoSpeed(t *testing.T) {
	c, p := fakeEnv(t)
	type opened struct {
		m      SpeedMenu
		mute   func()
		closed func()
	}
	var menus []opened
	c.env.SpeedMenu = func(_ image.Rectangle, m SpeedMenu, closed func()) { menus = append(menus, opened{m, nil, closed}) }
	c.env.SettingsMenu = func(_ image.Rectangle, m SpeedMenu, _ []SettingsItem, mute func(), _ bool, closed func()) {
		menus = append(menus, opened{m, mute, closed})
	}
	g := &tileRig{c: c, r: c.Row("channel", "C1", "1.0", &cornerHost{}), f: videoFile("F1"), size: image.Pt(480, 270), at: time.Second}
	g.frame()
	g.frame()
	click := func(b image.Rectangle) {
		t.Helper()
		at := b.Min.Add(b.Size().Div(2))
		g.ev(pointer.Move, at, 0)
		g.ev(pointer.Press, at, pointer.ButtonPrimary)
		g.ev(pointer.Release, at, 0)
		g.frame()
	}
	st := state(t, c, g.r, g.f)
	if st.Speed.Empty() || !st.Gear.Empty() || st.Speed.Overlaps(st.Mute) || st.Speed.Max.X > 480-8 {
		t.Fatalf("480px wide: the speed at %v, the gear at %v, the mute at %v", st.Speed, st.Gear, st.Mute)
	}
	click(st.Speed)
	if len(menus) != 1 || state(t, c, g.r, g.f).Mounted {
		t.Fatalf("the speed's click opened %d menus, the video mounted: %v", len(menus), state(t, c, g.r, g.f).Mounted)
	}
	m := menus[0]
	if len(m.m.Labels) != 8 || m.m.Labels[m.m.Selected] != "1x" || m.m.Labels[5] != "1.5x" {
		t.Errorf("the speeds are %q, %d in force", m.m.Labels, m.m.Selected)
	}
	g.ev(pointer.Leave, image.Pt(-5, -5), 0)
	if !state(t, c, g.r, g.f).Active {
		t.Error("its menu is open and the controls are gone")
	}
	m.m.Pick(5)
	m.closed()
	g.frame()
	if state(t, c, g.r, g.f).Active {
		t.Error("its menu is closed and the controls stay")
	}
	if w := p.writes(); !slices.Equal(w, []string{"media_playback_speed=1.5"}) {
		t.Errorf("picking 1.5x wrote %v", w)
	}

	// what plays follows it, at once and from the start
	c.Click("channel", "C1", "1.0", "F1")
	waitForTile(t, c, g.r, g.f, "the video plays at 1.5x", 5*time.Second, func() bool {
		g.frame()
		st := state(t, c, g.r, g.f)
		return st.Playing && !st.Loading && st.Rate == 1.5
	})
	c.StepSpeed(true)
	g.frame()
	if r := state(t, c, g.r, g.f).Rate; r != 1.75 {
		t.Errorf("a step up plays at %v", r)
	}
	for range 20 {
		c.StepSpeed(false)
	}
	g.frame()
	if r := state(t, c, g.r, g.f).Rate; r != 0.25 {
		t.Errorf("the slowest plays at %v", r)
	}

	// two steps before the server has said that it took the first are two steps
	keep := c.env.SetPref
	c.env.SetPref = func(string, any) {}
	c.StepSpeed(true)
	c.StepSpeed(true)
	g.frame()
	if r := state(t, c, g.r, g.f).Rate; r != 0.75 {
		t.Errorf("two steps up from 0.25 play at %v", r)
	}
	c.mu.Lock()
	c.speedAt = time.Now().Add(-speedWait - time.Second) // it never took them
	c.mu.Unlock()
	g.frame()
	if r := state(t, c, g.r, g.f).Rate; r != 0.25 {
		t.Errorf("refused, it plays at %v", r)
	}

	// up and down again before the server has said that it took the first: it doesn't go up
	// once more as that is said
	var due []any
	c.env.SetPref = func(_ string, v any) { due = append(due, v) }
	c.StepSpeed(true)
	g.frame()
	c.StepSpeed(false)
	for i := 0; ; i++ {
		g.frame()
		if r := state(t, c, g.r, g.f).Rate; r != 0.25 {
			t.Errorf("up and down, with %d of them taken, play at %v", i, r)
		}
		if i == len(due) {
			break
		}
		keep("media_playback_speed", due[i])
	}
	if len(due) != 2 || len(c.picks) != 0 {
		t.Errorf("%d picks written, %v waited for", len(due), c.picks)
	}
	c.env.SetPref = keep

	// with the keyboard
	g.focusOn(fSpeed)
	g.press(gkey.NameReturn, 0)
	if len(menus) != 2 {
		t.Errorf("Enter on the speed: %d menus", len(menus))
	} else {
		menus[1].closed()
	}

	// small ones have a gear, if there is room, with Mute where the bar hasn't
	for _, tc := range []struct {
		w    int
		gear bool
		mute bool
	}{{250, true, false}, {150, true, false}, {130, true, true}, {100, false, false}} {
		g := &tileRig{c: c, r: c.Row("channel", "C1", "2.0", &cornerHost{}), f: videoFile("F2"), size: image.Pt(tc.w, 180), at: time.Second}
		g.frame()
		g.frame()
		st := state(t, c, g.r, g.f)
		if !st.Speed.Empty() || st.Gear.Empty() == tc.gear || st.Gear.Overlaps(st.Mute) || !st.Gear.Empty() && st.Gear.Max.X > tc.w-8 {
			t.Errorf("%dpx wide: the speed at %v, the gear at %v, the mute at %v", tc.w, st.Speed, st.Gear, st.Mute)
		}
		if !tc.gear {
			continue
		}
		n := len(menus)
		at := st.Gear.Min.Add(st.Gear.Size().Div(2))
		g.ev(pointer.Move, at, 0)
		g.ev(pointer.Press, at, pointer.ButtonPrimary)
		g.ev(pointer.Release, at, 0)
		if len(menus) != n+1 {
			t.Errorf("%dpx wide: the gear opened %d menus", tc.w, len(menus)-n)
			continue
		}
		if got := menus[n]; (got.mute != nil) != tc.mute {
			t.Errorf("%dpx wide: its menu has Mute: %v", tc.w, got.mute != nil)
		} else if tc.mute {
			got.mute()
			if muted, _ := c.Volume(); !muted {
				t.Error("Mute in the gear's menu didn't mute")
			}
		}
		menus[n].closed()
	}
}

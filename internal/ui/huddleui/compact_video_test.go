package huddleui

import (
	"fmt"
	"image"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/huddle"
)

// The tiles of the small window with cameras on: as large as they fit, apart from
// each other, inside the window, and the last page's as the others'.
func TestVideoTiles(t *testing.T) {
	gtx := layout.Context{Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}}
	for _, c := range []struct {
		w, h, n, full int // dp
		side, rows    int
	}{
		{581, 230, 1, 1, 214, 1},
		{581, 230, 2, 2, 214, 1}, // the usual call
		{447, 230, 2, 2, 213, 1}, // the narrowest window
		{581, 230, 3, 3, 159, 1},
		{581, 480, 3, 3, 230, 2},
		{581, 230, 4, 4, 105, 2},
		{581, 160, 4, 4, 118, 1}, // too low for two
		{581, 480, 4, 4, 230, 2}, // the tall one has them in two rows, as Slack's
		{581, 230, 6, 6, 105, 2},
		{581, 230, 1, 6, 105, 1}, // the last page
		{800, 800, 1, 1, 350, 1},
		{800, 800, 5, 5, 250, 3},
	} {
		r := image.Rect(0, 0, 2*c.w, 2*c.h).Add(image.Pt(8, 64))
		got := videoTiles(gtx, r, c.n, c.full)
		if len(got) != c.n {
			t.Errorf("%+v: %d tiles", c, len(got))
			continue
		}
		rows := map[int]bool{}
		for i, a := range got {
			rows[a.Min.Y] = true
			if !a.In(r) || a.Dx() != a.Dy() {
				t.Errorf("%+v: the tile %d is %v, in %v", c, i, a, r)
			}
			for _, b := range got[:i] {
				if a.Inset(-3).Overlaps(b) {
					t.Errorf("%+v: %v and %v touch", c, a, b)
				}
			}
		}
		if side := got[0].Dx() / 2; side != c.side || len(rows) != c.rows {
			t.Errorf("%+v: %d dp in %d rows", c, side, len(rows))
		}
	}
	for _, r := range []image.Rectangle{{}, image.Rect(0, 0, 20, 20), image.Rect(0, 0, 400, 10)} {
		for _, a := range videoTiles(gtx, r, 3, 3) {
			if a.Empty() || !a.In(r) {
				t.Errorf("no room in %v, and a tile at %v", r, a)
			}
		}
	}
}

// Six people at a time, with who is after and before them told by the two buttons.
func TestVideoPanePages(t *testing.T) {
	for _, n := range []int{2, 4, 6, 9, 14} {
		e, _, _ := crowd(t, true, n)
		cameras(e)
		settle(t, e, 589, 351)
		number := regexp.MustCompile(`^\d+$`)
		draw := func(name string) string {
			for range 2 {
				render(t, fmt.Sprintf("compact-video-%d%s", n, name), 589, 351, func(gtx C) { e.w.layout(gtx) })
			}
			told := []string{fmt.Sprint(e.w.from/min(n, videoPage), ":")}
			for _, l := range hudStrings(hudSurface{w: 589, h: 351, draw: func(gtx C) { e.w.layout(gtx) }}) {
				if number.MatchString(l) {
					told = append(told, l)
				}
			}
			slices.Sort(told[1:])
			return strings.Join(told, " ")
		}
		want := []string{"0:"}
		switch n {
		case 9:
			want = []string{"0: 3", "1: 6"}
		case 14:
			want = []string{"0: 8", "1: 2 6", "2: 12"}
		}
		for i, w := range want {
			if i > 0 {
				e.w.click("page-next").Click()
			}
			if got := draw(fmt.Sprintf("-%d", i+1)); got != w {
				t.Errorf("%d people, page %d: %q, want %q", n, i+1, got, w)
			}
		}
		if n == 9 {
			e.w.click("page-prev").Click()
			if got := draw("-back"); got != "0: 3" {
				t.Errorf("back to the first page: %q", got)
			}
		}
	}
}

// cameras has every other person's on.
func cameras(e *shotEnv) {
	tweak := e.w.tweak
	e.w.vids.set = map[string]paint.ImageOp{}
	e.w.tweak = func(st *huddle.State) {
		tweak(st)
		for i := range st.Participants {
			if p := &st.Participants[i]; i%2 == 1 {
				p.Camera = true
				key := "cam-" + p.AttendeeID
				st.Videos = append(st.Videos, huddle.Video{Key: key, AttendeeID: p.AttendeeID, UserID: p.UserID, W: 1280, H: 720})
				e.w.vids.set[key] = testScreen()
			}
		}
	}
}

// At every size the small window has, with a banner over the tiles and without, everybody is
// on some page and in the window, and nobody over another.
func TestVideoTilesFit(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		gtx := layout.Context{Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}}
		for _, banner := range []int{0, 58} {
			for w := 455; w <= 820; w += 15 {
				for h := 302; h <= 1000; h += 12 {
					r := image.Rect(gtx.Dp(4), gtx.Dp(unit.Dp(76+banner)), gtx.Dp(unit.Dp(w-4)), gtx.Dp(unit.Dp(h-56)))
					for n := 1; n <= 20; n++ {
						full, seen := min(n, videoPage), 0
						for first := 0; first < n; first += full {
							tiles := videoTiles(gtx, r, min(full, n-first), full)
							seen += len(tiles)
							if cell := tiles[0].Dx() + gtx.Dp(videoGap); first == 0 && cell < gtx.Dp(videoTileMin)+gtx.Dp(videoGap) { // too small already: no other rows make them larger
								for cols := 1; cols <= full; cols++ {
									if c := min((r.Dx()-2*gtx.Dp(videoEdge+30))/cols, (r.Dy()-2*gtx.Dp(videoEdge))/((full+cols-1)/cols)); c > cell+gtx.Dp(3) {
										t.Fatalf("%dx%d, scale %v, banner %d, %d people: %d wide, and %d in %d columns", w, h, scale, banner, n, cell, c, cols)
									}
								}
							}
							for i, a := range tiles {
								if a.Empty() || !a.In(r) || slices.ContainsFunc(tiles[:i], a.Overlaps) {
									t.Fatalf("%dx%d, scale %v, banner %d, %d people: a tile at %v of %v", w, h, scale, banner, n, a, r)
								}
							}
						}
						if seen != n {
							t.Fatalf("%dx%d, %d people: %d tiles", w, h, n, seen)
						}
					}
				}
			}
		}
	}
}

// Who is shown stays so when the window becomes large, which has more people on a page, and
// small again.
func TestVideoPageAcrossSizes(t *testing.T) {
	e, _, _ := crowd(t, true, 20)
	cameras(e)
	settle(t, e, 589, 351)
	draw := func(w, h int) {
		for range 3 {
			render(t, "", w, h, func(gtx C) { e.w.layout(gtx) })
		}
	}
	draw(589, 351)
	e.w.click("page-next").Click()
	draw(589, 351)
	if e.w.from != 6 {
		t.Fatalf("the second page is from %d", e.w.from)
	}
	draw(1280, 800)
	if got := e.w.pageOf(gridPage, 20); !e.w.large || got != 0 {
		t.Errorf("large (%v), with who was shown on page %d", e.w.large, got)
	}
	draw(589, 351)
	if e.w.large || e.w.from != 6 {
		t.Errorf("small again, from %d", e.w.from)
	}
}

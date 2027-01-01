package huddleui

import (
	"image"

	"gioui.org/font"
	"gioui.org/unit"

	"github.com/some-du6e/clack/internal/ui/theme"
)

// The small window with a camera on is HuddleCompactVideoPane (yT9P): square
// tiles with 8px corners and 4px between them, six at a time, and two round
// buttons at the sides with how many people are before and after them. Slack
// makes its window as tall as the tiles need. Here it keeps the size it was given,
// so the tiles take what there is, in its three columns (two for four people) unless
// others leave them much larger.
const (
	videoPage    = 6
	videoGap     = 4
	videoRadius  = 8
	videoSide    = 48 // where the buttons are
	videoEdge    = 8
	videoTileMin = 80
	videoTileOne = 350 // in one row, and in more
	videoTileMax = 250
)

// videoTiles are the tiles of the n people of a page in r, and the side they
// have when the page is full, which is what they keep on the last one.
func videoTiles(gtx C, r image.Rectangle, n, full int) []image.Rectangle {
	gap := gtx.Dp(videoGap)
	side := gtx.Dp(videoSide)
	if full <= 2 { // nothing is at the sides, and two fill the window
		side = gtx.Dp(videoEdge)
	}
	in := image.Pt(r.Dx()-2*side+gap, r.Dy()-2*gtx.Dp(videoEdge)+gap)
	least := min(gtx.Dp(videoTileMin)+gap, in.X, in.Y)
	if n <= 0 || least <= gap {
		return nil
	}
	most := func(dp int) int { return max(least, min(in.X/2, gtx.Dp(unit.Dp(dp))+gap)) }
	fit := func(widest int) (cols, cell int) {
		if cols, cell = gridFit(in, full, widest, most(videoTileOne), least); full > cols {
			cols, cell = gridFit(in, full, widest, most(videoTileMax), least)
		}
		if (full+cols-1)/cols*cell > in.Y { // the window is too low for them
			cols, cell = gridFit(in, full, widest, most(videoTileMax), gap+1)
		}
		return cols, cell
	}
	theirs := 3
	if full == 4 {
		theirs = 2
	}
	cols, cell := fit(theirs)
	if c, s := fit(videoPage); s*4 > cell*5 || cell < least && s > cell { // the window is too low for two rows, or high enough for more
		cols, cell = c, s
	}
	rows := (n + cols - 1) / cols
	y := r.Min.Y + (r.Dy()-rows*cell+gap)/2
	out := make([]image.Rectangle, n)
	for i := range out {
		row, col := i/cols, i%cols
		of := min(cols, n-row*cols)
		x := r.Min.X + (r.Dx()-of*cell+gap)/2 + col*cell
		out[i] = image.Rect(x, y+row*cell, x+cell-gap, y+(row+1)*cell-gap)
	}
	return out
}

// videoPane draws them, with the page's buttons.
func (w *window) videoPane(gtx C, g gallery, r image.Rectangle) {
	n := len(g.ps) + len(g.st.Invites)
	full := min(n, videoPage)
	if full == 0 {
		return
	}
	page := w.pageOf(full, n)
	first := page * full
	rad := gtx.Dp(videoRadius)
	for i, tr := range videoTiles(gtx, r, min(full, n-first), full) {
		if i += first; i < len(g.ps) {
			w.tileR(gtx, g.s, g.ps[i], g.cams[g.ps[i].AttendeeID], tr, g.now, rad)
		} else {
			w.inviteTileR(gtx, g.st.Invites[i-len(g.ps)], tr, rad)
		}
	}
	if page > 0 {
		w.pageButton(gtx, "page-prev", nsHuddles.T("Go to previous page"), first, nil, r, -full)
	}
	if after := n - first - full; after > 0 {
		w.pageButton(gtx, "page-next", nsHuddles.T("Go to next page"), after, nil, r, full)
	}
}

// pageLook is a page button's text, by whether faces are beside it.
func pageLook(faces int) font.Weight {
	if faces == 0 {
		return theme.Bold
	}
	return theme.Regular
}

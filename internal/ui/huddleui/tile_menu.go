package huddleui

import (
	"context"
	"errors"
	"image"
	"image/color"
	"log"
	"slices"
	"time"

	"gioui.org/op/clip"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// What a participant's tile does under the pointer (boot-render M149,
// HuddlePeerTileMenu and HuddlePeerTilePinButton, build 1798548199):
//
//   - "More actions" (ellipsis-vertical-filled, 32px, black on white, 8px in from
//     the top right; 28px and 4px in on a tile of up to 80px), whose menu opens to
//     its right:
//     somebody else's: View profile · Mute microphone (greyed while they are
//     muted) · Pin participant | Unpin participant · Remove from huddle (red);
//     yours: Mute microphone | Unmute microphone · Hide self-view;
//   - pinned, a white pill at the top left (32px tall) with the pin, which says
//     "Pinned" while the pointer is on the tile, and unpins: tooltip "Unpin". The
//     reaction or the sticker goes after it;
//   - a click on the tile opens the profile, in the main window;
//   - a click on your own name mutes or unmutes you.
//
// Slack's snowballs and gifts aren't drawn, nor the video effects, which are in
// Preferences.

// pinned are the people pinned in the huddle, in the order they were.
type pinned struct {
	room string
	ids  []string
}

func (c *Controller) isPinned(room, user string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pins.room == room && slices.Contains(c.pins.ids, user)
}

func (c *Controller) pin(room, user string, on bool) {
	c.mu.Lock()
	if c.pins.room != room {
		c.pins = pinned{room: room}
	}
	c.pins.ids = slices.DeleteFunc(slices.Clone(c.pins.ids), func(id string) bool { return id == user })
	if on {
		c.pins.ids = append(c.pins.ids, user)
	}
	c.mu.Unlock()
	c.changed()
}

// pinnedFirst puts the pinned people first, and says how many they are.
func (c *Controller) pinnedFirst(room string, ps []huddle.Participant) ([]huddle.Participant, int) {
	c.mu.Lock()
	var ids []string
	if c.pins.room == room {
		ids = c.pins.ids
	}
	c.mu.Unlock()
	if len(ids) == 0 {
		return ps, 0
	}
	out := slices.Clone(ps)
	at := func(p huddle.Participant) int {
		if i := slices.Index(ids, p.UserID); i >= 0 && !p.Self {
			return i
		}
		return len(ids)
	}
	slices.SortStableFunc(out, func(x, y huddle.Participant) int { return at(x) - at(y) })
	n := 0
	for n < len(out) && at(out[n]) < len(ids) {
		n++
	}
	return out, n
}

// tileMenu is HuddlePeerTileMenu's rows for p.
func (w *window) tileMenu(s *huddle.Session, st huddle.State, p huddle.Participant) []popups.MenuItem {
	if p.Self {
		label := nsHuddles.T("Mute microphone")
		if p.Muted {
			label = nsHuddles.T("Unmute microphone")
		}
		items := []popups.MenuItem{{Key: "mute", Label: label, Do: func() {
			if now := s.State(); now.Muted == p.Muted { // else it is as they want already
				w.c.micClick(s, now, winHost{w})
			}
		}}}
		if len(st.Participants) > 1 {
			items = append(items, w.c.hideSelfItem())
		}
		return items
	}
	items := []popups.MenuItem{{Key: "view-profile", Label: nsHuddles.T("View profile"), Do: func() { w.openProfile(p.UserID) }}}
	if s.CanMutePeople() && !w.c.selfExternalGuest() { // canCurrentUserMuteHuddlePeers
		items = append(items, popups.MenuItem{Key: "mute", Label: nsHuddles.T("Mute microphone"), Disabled: p.Muted, Do: func() { w.c.mutePerson(s, p) }})
	}
	if w.c.isPinned(st.RoomID, p.UserID) {
		items = append(items, popups.MenuItem{Key: "unpin", Label: nsHuddles.T("Unpin participant"), Do: func() { w.c.pin(st.RoomID, p.UserID, false) }})
	} else {
		items = append(items, popups.MenuItem{Key: "pin", Label: nsHuddles.T("Pin participant"), Do: func() { w.c.pin(st.RoomID, p.UserID, true) }})
	}
	if s.CanRemovePeople() {
		items = append(items, popups.MenuItem{Key: "remove", Label: nsHuddles.T("Remove from huddle"), Danger: true, Do: func() { w.c.removePerson(s, p.UserID) }})
	}
	return items
}

func (w *window) openProfile(user string) { chatHost{winHost{w}}.OpenProfile(image.Point{}, user) }

// doing runs what is asked of the call about somebody, away from the frame.
func (c *Controller) doing(what string, do func(context.Context) error, after func(error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := do(ctx)
		if err != nil {
			log.Printf("huddle: %s: %v", what, err)
		}
		if after != nil {
			after(err)
		}
	}()
}

func (c *Controller) mutePerson(s *huddle.Session, p huddle.Participant) {
	name := c.displayName(p.UserID)
	c.doing("mute somebody", func(ctx context.Context) error { return s.MutePerson(ctx, p) }, func(err error) {
		if err != nil {
			c.say(nsHuddles.T("Couldn’t mute {userName}. Try again.", "userName", name))
		}
	})
}

func (c *Controller) removePerson(s *huddle.Session, user string) {
	name := c.displayName(user)
	c.doing("remove somebody", func(ctx context.Context) error { return s.RemovePerson(ctx, user) }, func(err error) {
		if errors.Is(err, huddle.ErrAsked) {
			return
		}
		if err != nil {
			c.say(nsHuddles.T("Couldn’t remove {userName} from the huddle. Try again.", "userName", name))
			return
		}
		c.say(nsHuddles.T("{userName} was removed from the huddle.", "userName", name))
	})
}

// say shows a notice where the huddle is looked at: its window, else the main one.
func (c *Controller) say(text string) {
	c.mu.Lock()
	w := c.win
	c.mu.Unlock()
	if w == nil {
		c.toast(text, "")
		return
	}
	winHost{w}.post(func() { w.note(text) })
}

const (
	tileBtn      = 32 // c-icon_button--size_smedium
	tileBtnSmall = 28 // .p-huddle_peer_tile__actions_button--small-tile
)

// tileInput takes the clicks on p's tile, in r, and on what is over it, and reports
// whether the pointer is on any of them. All are asked before anything is drawn: what
// shows only under the pointer would go as the pointer gets to it.
func (w *window) tileInput(gtx C, s *huddle.Session, p huddle.Participant, key string, r image.Rectangle) bool {
	if w.click(key).Clicked(gtx) {
		w.openProfile(p.UserID)
	}
	if w.click(key + ":menu").Clicked(gtx) {
		w.togglePerson(s, w.st, p, key, w.personPlace(gtx, r))
	}
	on := []string{key, key + ":menu"}
	if p.Self {
		if w.click(key + ":name").Clicked(gtx) {
			w.c.micClick(s, w.st, winHost{w})
		}
		if w.click("sticker:self").Clicked(gtx) { // "Click to remove sticker"
			go func() { _ = w.c.ToggleHand() }()
		}
		on = append(on, key+":name", "sticker:self")
	} else {
		if w.click(key + ":pin").Clicked(gtx) {
			w.c.pin(w.st.RoomID, p.UserID, false)
		}
		on = append(on, key+":pin")
	}
	return slices.ContainsFunc(on, func(id string) bool { return w.click(id).Hovered() })
}

// personPlace is where the ⋮ of the tile in r goes.
func (w *window) personPlace(gtx C, r image.Rectangle) image.Rectangle {
	b, in := gtx.Dp(tileBtn), gtx.Dp(8)
	if r.Dx() <= gtx.Dp(80) {
		b, in = gtx.Dp(tileBtnSmall), gtx.Dp(4)
	}
	return image.Rect(r.Max.X-in-b, r.Min.Y+in, r.Max.X-in, r.Min.Y+in+b)
}

// tileOver draws what goes over p's tile, in r; hov is tileInput's.
func (w *window) tileOver(gtx C, st huddle.State, p huddle.Participant, r image.Rectangle, key string, hov bool, now time.Time) {
	sz := r.Size()
	x := 0 // what is at the top left takes the place from here
	if !p.Self && w.c.isPinned(st.RoomID, p.UserID) {
		x = w.pinPill(gtx, r, key+":pin", hov) + gtx.Dp(8)
	}
	at(gtx, r.Min.Add(image.Pt(x, 0)), sz, func(gtx C) D {
		left := sz.Sub(image.Pt(x, 0))
		if p.Reaction != "" && now.Sub(p.ReactedAt) < 4*time.Second {
			w.reactionPill(gtx, p.Reaction, left, now.Sub(p.ReactedAt))
		} else if p.Sticker != "" && left.X > gtx.Dp(40) {
			w.stickerPill(gtx, p, left)
		}
		return D{Size: sz}
	})
	open := w.person != nil && w.personKey == key
	if open {
		w.personSeen = gtx.Now
	}
	if !hov && !open {
		return
	}
	br := w.personPlace(gtx, r)
	w.personBtn = br
	if open && br != w.personAt { // the pictures moved from under it
		w.person.Dismiss()
	}
	cl := w.click(key + ":menu")
	if cl.Hovered() {
		w.hint(nsHuddles.T("More actions"), br)
	}
	at(gtx, br.Min, br.Size(), func(gtx C) D {
		return button(gtx, cl, br.Size(), func(gtx C, hov bool) {
			box := image.Rectangle{Max: br.Size()}
			o := max(1, gtx.Dp(1))
			theme.RRect(gtx, box.Inset(-o), gtx.Dp(8)+o, tileRing)
			bg := hudWhite
			if hov || open {
				bg = color.NRGBA{R: 0xf8, G: 0xf8, B: 0xf8, A: 0xff}
			}
			theme.RRect(gtx, box, gtx.Dp(8), bg)
		}, func(gtx C) D {
			iconAt(gtx, br.Size(), "ellipsis-vertical-filled", 20, color.NRGBA{A: 0xff})
			aloud.Stands(gtx.Ops, br.Size(), nsHuddles.T("More actions"))
			return D{}
		})
	})
}

// pinPill is HuddlePeerTilePinButton: the pin, and "Pinned" while the tile is
// hovered. It returns how far from the tile's edge it goes.
func (w *window) pinPill(gtx C, r image.Rectangle, key string, hov bool) int {
	h, pw, in := gtx.Dp(32), gtx.Dp(40), gtx.Dp(8)
	small := r.Dx() <= gtx.Dp(100)
	if small {
		h, pw, in = gtx.Dp(28), gtx.Dp(32), gtx.Dp(4)
	}
	label := i18n.Own("Pinned", "Fixado") // not the pins, which the table has
	ls := labelSize(gtx, w.th, 13, theme.Bold, label)
	full := pw + ls.X + gtx.Dp(12)
	says := hov && !small && in+full <= r.Dx()-gtx.Dp(8+tileBtn+8)
	if says {
		pw = full
	}
	pr := image.Rect(r.Min.X+in, r.Min.Y+in, r.Min.X+in+pw, r.Min.Y+in+h)
	cl := w.click(key)
	if cl.Hovered() {
		w.hint(nsHuddles.T("Unpin"), pr)
	}
	at(gtx, pr.Min, pr.Size(), func(gtx C) D {
		return button(gtx, cl, pr.Size(), func(gtx C, _ bool) {
			box := image.Rectangle{Max: pr.Size()}
			pillShadow(gtx, box)
			theme.RRect(gtx, box, h/2, hudWhite)
		}, func(gtx C) D {
			iw := gtx.Dp(40)
			if small {
				iw = pr.Dx()
			}
			iconAt(gtx, image.Pt(iw, h), "pin", 20, color.NRGBA{A: 0xff})
			if says {
				defer clip.Rect{Max: pr.Size()}.Push(gtx.Ops).Pop()
				at(gtx, image.Pt(iw, (h-ls.Y)/2), ls, func(gtx C) D { return w.th.Label(gtx, 13, theme.Bold, color.NRGBA{A: 0xff}, label) })
			}
			aloud.Part(gtx.Ops, pr.Size(), nsHuddles.T("Unpin"))
			return D{}
		})
	})
	return in + pw - gtx.Dp(8)
}

// hint shows a tooltip over a, which is in the window.
func (w *window) hint(text string, a image.Rectangle) {
	w.cam.tip, w.cam.tipAnchor = text, a.Sub(image.Pt(0, w.barTop))
}

// hintBelow is hint, under a.
func (w *window) hintBelow(text string, a image.Rectangle) {
	w.hint(text, a)
	w.cam.tipBelow = true
}

// togglePerson opens (or closes) somebody's menu beside its button.
func (w *window) togglePerson(s *huddle.Session, st huddle.State, p huddle.Participant, key string, btn image.Rectangle) {
	same := w.person != nil && w.personKey == key
	w.closeMenus()
	if same {
		return
	}
	w.personKey, w.personAt, w.personSeen = key, btn, time.Time{}
	w.person = popups.NewMenuOpts(winHost{w}, w.tileMenu(s, st, p), popups.MenuOpts{Anchor: btn, Side: popups.Right,
		MenuClass: "p-huddle_peer_tile__menu"})
}

// pinnedTiles gives the pinned people the stage, in area, the others in a column of
// col at its right where there are any (aside).
func (w *window) pinnedTiles(gtx C, s *huddle.Session, ps []huddle.Participant, cams map[string]string, area image.Rectangle, col int, aside bool, now time.Time) {
	if aside {
		area.Max.X -= col + gtx.Dp(10)
	}
	n, gap := len(ps), gtx.Dp(8)
	// a camera is 16:9, and a picture square
	size := func(p huddle.Participant, cell image.Point) image.Point {
		if cams[p.AttendeeID] == "" {
			d := min(cell.X, cell.Y, gtx.Dp(320))
			return image.Pt(d, d)
		}
		if cell.X*9 > cell.Y*16 {
			return image.Pt(cell.Y*16/9, cell.Y)
		}
		return image.Pt(cell.X, cell.X*9/16)
	}
	best, cols := 0, 1
	for k := 1; k <= n; k++ {
		rows := (n + k - 1) / k
		cell := image.Pt((area.Dx()-gap*(k-1))/k, (area.Dy()-gap*(rows-1))/rows)
		if a := min(cell.X*9, cell.Y*16); a > best {
			best, cols = a, k
		}
	}
	rows := (n + cols - 1) / cols
	cell := image.Pt((area.Dx()-gap*(cols-1))/cols, (area.Dy()-gap*(rows-1))/rows)
	if cell.X <= 0 || cell.Y <= 0 {
		return
	}
	for i, p := range ps {
		at := area.Min.Add(image.Pt(i%cols*(cell.X+gap), i/cols*(cell.Y+gap)))
		sz := size(p, cell)
		at = at.Add(cell.Sub(sz).Div(2))
		w.tile(gtx, s, p, cams[p.AttendeeID], image.Rectangle{Min: at, Max: at.Add(sz)}, now)
	}
}

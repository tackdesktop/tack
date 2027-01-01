package huddleui

import (
	"context"
	"errors"
	"image"
	"image/color"
	"slices"

	"gioui.org/font"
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
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// People who ask to come in (boot-render, build 1798548199):
//
//   - the banner over the huddle, HuddlesTemporaryControlBannerRequesters, before
//     any other: user-add, "{userName} is requesting access to this huddle. View
//     request." or "{n} people are requesting access to this huddle. View
//     requests.", and a close button, which hides it until somebody else asks;
//   - on the docked bar, a green pill (.requestAlert) left of its buttons: the user
//     icon and "{n} people are requesting to join", or the number alone where the bar
//     is under 1220px;
//   - both open HuddleParticipantsMenu, a card over the toolbar with the tabs
//     "Requests {n}" and "People {n}". It closes once nobody asks any more.
//     A request: the picture (36px), the name over the e-mail, "Decline" (Slack's
//     "Ignore" where the viewer isn't the host) and "Accept", and under more than one
//     "Accept All Requests". The people: "Invite people" ("They’ll receive a
//     notification to join.") first, then each with "Remove" where they may be, and
//     those invited, dimmed, with what became of it.
//
// Slack says there how long a request lasts and that who comes in won't see the
// thread. That is Slack's, and only a call of another service has a door here, so
// neither is drawn.

const (
	ppW     = 460 // .p-huddle_participants_menu_panel__container--requests
	ppRowH  = 52  // c-base_list_entity--medium: 36px and 8px over and under
	ppListH = 220
	ppTabH  = 40
	ppSide  = 24
)

// peoplePanel is HuddleParticipantsMenu in its popover.
type peoplePanel struct {
	w     *window
	s     *huddle.Session
	tab   int // 0 requests, 1 people
	tabs  [2]widget.Clickable
	lists [2]widget.List
	all   widget.Clickable
	asked bool // somebody was asking
	focus bool // took the keyboard's (Escape closes it)
	scrim int
	card  image.Rectangle
	done  bool
}

func (w *window) openPeople(s *huddle.Session) {
	w.closeMenus()
	p := &peoplePanel{w: w, s: s}
	for i := range p.lists {
		p.lists[i].Axis = layout.Vertical
	}
	w.people = p
	w.invalidate()
}

func (p *peoplePanel) Dismiss()              { p.done = true }
func (p *peoplePanel) Dismissed() bool       { return p.done }
func (p *peoplePanel) Rect() image.Rectangle { return p.card }

// admit lets people in, and says of those it couldn't.
func (p *peoplePanel) admit(users []string) {
	c, s, h := p.w.c, p.s, winHost{p.w}
	var ask []string
	for _, u := range users {
		if !p.w.letIn[u] {
			if p.w.letIn == nil {
				p.w.letIn = map[string]bool{}
			}
			p.w.letIn[u] = true
			ask = append(ask, u)
		}
	}
	if len(ask) == 0 {
		return
	}
	left, failed := len(ask), []string{}
	for _, u := range ask {
		c.doing("let somebody in", func(ctx context.Context) error { return s.Admit(ctx, u) }, func(err error) {
			h.post(func() {
				delete(p.w.letIn, u)
				if err != nil {
					failed = append(failed, u)
				}
				if left--; left > 0 || len(failed) == 0 {
					return
				}
				if len(failed) == 1 {
					p.w.note(nsHuddles.T("Couldn’t let {userName} into the huddle. They may have left.", "userName", c.displayName(failed[0])))
					return
				}
				p.w.note(nsHuddles.T("Couldn’t let {count, plural, =1 {# person} other {# people}} into the huddle. They may have left.", "count", len(failed)))
			})
		})
	}
}

func (p *peoplePanel) decline(user string) {
	s, c := p.s, p.w.c
	c.doing("turn somebody away", func(ctx context.Context) error { return s.Decline(ctx, user) }, func(err error) {
		if err != nil && !errors.Is(err, huddle.ErrAsked) {
			c.say(nsHuddles.T("Couldn’t remove {userName} from the huddle. Try again.", "userName", c.displayName(user)))
		}
	})
}

// Layout draws the card over the whole window. A press outside closes it.
func (p *peoplePanel) Layout(gtx C, st huddle.State) {
	asks := st.Knocking
	if len(asks) > 0 {
		p.asked = true
	} else if p.asked {
		p.done = true
	}
	if p.done {
		return
	}
	win := gtx.Constraints.Max
	for {
		e, ok := gtx.Event(pointer.Filter{Target: &p.scrim, Kinds: pointer.Press}, key.FocusFilter{Target: &p.scrim}, key.Filter{Focus: &p.scrim, Name: key.NameEscape})
		if !ok {
			break
		}
		switch e := e.(type) {
		case pointer.Event:
			p.done = p.done || !image.Pt(int(e.Position.X), int(e.Position.Y)).In(p.card)
		case key.Event:
			p.done = p.done || e.State == key.Press
		}
	}
	if p.done {
		return
	}
	func() {
		defer clip.Rect{Max: win}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &p.scrim)
	}()
	if !p.focus {
		p.focus = true
		gtx.Execute(key.FocusCmd{Tag: &p.scrim})
	}
	for i := range p.tabs {
		if p.tabs[i].Clicked(gtx) {
			p.tab = i
		}
	}
	tab := p.tab
	if len(asks) == 0 {
		tab = 1
	}
	if p.all.Clicked(gtx) {
		p.admit(asks)
	}
	th := p.w.th
	width := min(gtx.Dp(ppW), win.X-2*gtx.Dp(8))
	m := op.Record(gtx.Ops)
	h := 0
	if len(asks) > 0 {
		h = p.tabRow(gtx, th, width, tab, len(asks), len(st.Participants))
	}
	room := p.w.barTop - gtx.Dp(8+8+16) - h // over the toolbar
	if tab == 0 && len(asks) > 1 {
		room -= gtx.Dp(28 + 24)
	}
	h += p.rows(gtx, th, st, tab, image.Pt(0, h), width, min(gtx.Dp(ppListH), max(gtx.Dp(ppRowH), room)))
	if tab == 0 && len(asks) > 1 {
		h += p.acceptAll(gtx, th, h, width)
	}
	call := m.Stop()
	sz := image.Pt(width, h)
	at0 := image.Pt((win.X-width)/2, max(gtx.Dp(8), p.w.barTop-gtx.Dp(8)-h))
	p.card = image.Rectangle{Min: at0, Max: at0.Add(sz)}
	at(gtx, at0, sz, func(gtx C) D {
		box := image.Rectangle{Max: sz}
		theme.RRect(gtx, box.Inset(-max(1, gtx.Dp(1))), gtx.Dp(9), theme.WithAlpha(th.C.Fg, 0x21))
		theme.RRect(gtx, box, gtx.Dp(8), th.C.Bg)
		defer clip.UniformRRect(box, gtx.Dp(8)).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
		return D{Size: sz}
	})
}

// tabRow is "Requests 2 · People 3", 13px bold with the count after each.
func (p *peoplePanel) tabRow(gtx C, th *theme.Theme, width, tab, asks, people int) int {
	h := gtx.Dp(ppTabH)
	theme.Fill(gtx, image.Rect(0, h-max(1, gtx.Dp(1)), width, h), th.C.Border)
	x := gtx.Dp(12 + 8)
	for i, label := range [2]string{nsHuddles.T("Requests"), nsHuddles.T("People")} {
		n := [2]int{asks, people}[i]
		col := th.C.FgMuted
		if i == tab || p.tabs[i].Hovered() {
			col = th.C.Fg
		}
		txt := label + "  " + itoa(n)
		ls := labelSize(gtx, th, 13, theme.Bold, txt)
		at(gtx, image.Pt(x, 0), image.Pt(ls.X, h), func(gtx C) D {
			return button(gtx, &p.tabs[i], image.Pt(ls.X, h), nil, func(gtx C) D {
				return at(gtx, image.Pt(0, (h-ls.Y)/2), ls, func(gtx C) D { return th.Label(gtx, 13, theme.Bold, col, txt) })
			})
		})
		if i == tab {
			theme.Fill(gtx, image.Rect(x, h-gtx.Dp(2), x+ls.X, h), popups.ColorsOf(th).Aubergine)
		}
		x += ls.X + gtx.Dp(20)
	}
	return h
}

func (p *peoplePanel) acceptAll(gtx C, th *theme.Theme, y, width int) int {
	theme.Fill(gtx, image.Rect(0, y, width, y+max(1, gtx.Dp(1))), th.C.Border)
	pad := gtx.Dp(12)
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(width, 1<<16)}
	d := popups.Button(g, th, &p.all, popups.BtnOutline, popups.BtnSmall, nsHuddles.T("Accept All Requests"), "", 0)
	call := m.Stop()
	at(gtx, image.Pt(width-gtx.Dp(ppSide)-d.Size.X, y+pad), d.Size, func(gtx C) D { call.Add(gtx.Ops); return d })
	return d.Size.Y + 2*pad
}

// ppRow is one row of the card.
type ppRow struct {
	user   string // "" is Invite people
	status string // an invitation's
	self   bool
}

func (p *peoplePanel) rows(gtx C, th *theme.Theme, st huddle.State, tab int, from image.Point, width, most int) int {
	var rows []ppRow
	if tab == 0 {
		for _, u := range st.Knocking {
			rows = append(rows, ppRow{user: u})
		}
	} else {
		if p.s.CanInvite() {
			rows = append(rows, ppRow{})
		}
		for _, q := range st.Participants {
			rows = append(rows, ppRow{user: q.UserID, self: q.Self})
		}
		for _, v := range st.Invites {
			rows = append(rows, ppRow{user: v.UserID, status: v.Status})
		}
	}
	rh, pad := gtx.Dp(ppRowH), gtx.Dp(8)
	h := min(rh*len(rows), most)
	at(gtx, from.Add(image.Pt(0, pad)), image.Pt(width, h), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(width, h))
		return p.lists[tab].Layout(gtx, len(rows), func(gtx C, i int) D {
			p.row(gtx, th, rows[i], tab, image.Pt(width, rh))
			return D{Size: image.Pt(width, rh)}
		})
	})
	return h + 2*pad
}

func (p *peoplePanel) row(gtx C, th *theme.Theme, r ppRow, tab int, sz image.Point) {
	c, w := p.w.c, p.w
	side, av := gtx.Dp(ppSide), gtx.Dp(36)
	key := "people:" + itoa(tab) + ":" + r.user + ":" + r.status
	cl := w.click(key)
	if cl.Clicked(gtx) {
		p.done = true
		if r.user == "" {
			c.invitePeople(p.s, winHost{w})
		} else {
			w.openProfile(r.user)
		}
		return
	}
	button(gtx, cl, sz, func(gtx C, hov bool) {
		if hov && tab == 1 {
			theme.Fill(gtx, image.Rectangle{Max: sz}, th.C.BgHover)
		}
	}, nil)
	if r.status != "" { // .p-huddle_participants_menu_item__pending
		defer paint.PushOpacity(gtx.Ops, .5).Pop()
	}
	right := sz.X - side
	// what is at the right is over the row, whose click is another
	put := func(d func(gtx C) D, gap int) {
		m := op.Record(gtx.Ops)
		g := gtx
		g.Constraints = layout.Constraints{Max: sz}
		dim := d(g)
		call := m.Stop()
		right -= dim.Size.X
		at(gtx, image.Pt(right, (sz.Y-dim.Size.Y)/2), dim.Size, func(gtx C) D { call.Add(gtx.Ops); return dim })
		right -= gap
	}
	var name, sub string
	if r.user == "" {
		name, sub = nsHuddles.T("Invite people"), nsHuddles.T("They’ll receive a notification to join.")
	} else {
		name = c.displayName(r.user)
	}
	switch {
	case tab == 0:
		yes, no := w.click(key+":yes"), w.click(key+":no")
		if yes.Clicked(gtx) {
			p.admit([]string{r.user})
		}
		if no.Clicked(gtx) && !p.w.letIn[r.user] {
			p.decline(r.user)
		}
		kind := popups.BtnPrimary
		if p.w.letIn[r.user] {
			kind = popups.BtnDisabled
		}
		put(func(gtx C) D {
			return popups.Button(gtx, th, yes, kind, popups.BtnMedium, nsHuddles.T("Accept"), "", 80)
		}, gtx.Dp(4))
		if p.s.CanRemovePeople() {
			away := popups.BtnOutline
			if p.w.letIn[r.user] {
				away = popups.BtnDisabled
			}
			put(func(gtx C) D {
				return popups.Button(gtx, th, no, away, popups.BtnMedium, nsHuddles.T("Decline"), "", 80)
			}, gtx.Dp(8))
		}
		if u, ok := c.user(r.user); ok {
			sub = u.Email
		}
	case r.status != "":
		icon, says := "paper-plane", nsHuddles.T("Invited")
		switch r.status {
		case "joining_soon":
			icon, says = "clock", nsHuddles.T("Joining soon")
		case "declined":
			icon, says = "warning", nsHuddles.T("Invite Declined")
		}
		put(func(gtx C) D {
			ls := labelSize(gtx, th, 13, theme.Bold, says)
			is := gtx.Dp(20)
			iconAt(gtx, image.Pt(is, is), icon, 20, th.C.FgMuted)
			at(gtx, image.Pt(is+gtx.Dp(4), (is-ls.Y)/2), ls, func(gtx C) D { return th.Label(gtx, 13, theme.Bold, th.C.FgMuted, says) })
			return D{Size: image.Pt(is+gtx.Dp(4)+ls.X, is)}
		}, gtx.Dp(8))
	case r.user != "" && !r.self && p.s.CanRemovePeople():
		out := w.click(key + ":out")
		if out.Clicked(gtx) {
			c.removePerson(p.s, r.user)
		}
		put(func(gtx C) D {
			label := nsHuddles.T("Remove")
			ls := labelSize(gtx, th, 15, theme.Regular, label)
			return button(gtx, out, ls, nil, func(gtx C) D {
				d := th.Label(gtx, 15, theme.Regular, hudLeave, label)
				if out.Hovered() {
					underline(gtx, d, ls.X, hudLeave)
				}
				return d
			})
		}, gtx.Dp(8))
	}
	at(gtx, image.Pt(side, (sz.Y-av)/2), image.Pt(av, av), func(gtx C) D {
		if r.user != "" {
			avatar(gtx, th, c.h.Images(), c.avatarURL(r.user, av), image.Pt(av, av), gtx.Dp(6))
			return D{Size: image.Pt(av, av)}
		}
		bg, ink := color.NRGBA{R: 0xe8, G: 0xf5, B: 0xfa, A: 0xff}, color.NRGBA{R: 0x12, G: 0x64, B: 0xa3, A: 0xff}
		theme.RRect(gtx, image.Rectangle{Max: image.Pt(av, av)}, gtx.Dp(4), bg)
		iconAt(gtx, image.Pt(av, av), "user-add", 20, ink)
		return D{Size: image.Pt(av, av)}
	})
	x := side + av + gtx.Dp(8)
	line := func(size unit.Sp, y int, bold bool, col color.NRGBA, s string) int {
		wt := theme.Regular
		if bold {
			wt = theme.Bold
		}
		s = ellipsize(gtx, th, size, wt, s, max(0, right-x))
		ls := labelSize(gtx, th, size, wt, s)
		at(gtx, image.Pt(x, y-ls.Y/2), ls, func(gtx C) D { return th.Label(gtx, size, wt, col, s) })
		return ls.X
	}
	if sub == "" {
		line(15, sz.Y/2, true, th.C.Fg, name)
		return
	}
	line(15, sz.Y/2-gtx.Dp(9), true, th.C.Fg, name)
	line(13, sz.Y/2+gtx.Dp(10), false, th.C.FgMuted, sub)
}

// layoutKnocks is the banner of who asks to come in, in r. It returns the height it
// took, 0 for none.
func (w *window) layoutKnocks(gtx C, s *huddle.Session, st huddle.State, r image.Rectangle) int {
	asks := st.Knocking
	w.hushed = slices.DeleteFunc(w.hushed, func(u string) bool { return !slices.Contains(asks, u) })
	if len(asks) == 0 || r.Dx() <= 0 || len(w.hushed) == len(asks) {
		return 0
	}
	if w.click("knocks-close").Clicked(gtx) {
		w.hushed = slices.Clone(asks)
		return 0
	}
	if w.click("knocks-view").Clicked(gtx) {
		w.openPeople(s)
	}
	h, is, bs := r.Dy(), gtx.Dp(20), gtx.Dp(28)
	theme.RRect(gtx, r, gtx.Dp(8), bannerBg)
	x := r.Min.X + gtx.Dp(16)
	at(gtx, image.Pt(x, r.Min.Y+(h-is)/2), image.Pt(is, is), func(gtx C) D { iconAt(gtx, image.Pt(is, is), "user-add", 20, hudWhite); return D{} })
	x += is + gtx.Dp(8)
	who, says, link := w.c.displayName(asks[0]), nsHuddles.T("is requesting access to this huddle."), nsHuddles.T("View request")
	if len(asks) > 1 {
		who = nsHuddles.T("{count, plural, =1 {# person} other {# people}}", "count", len(asks))
		says, link = nsHuddles.T("are requesting access to this huddle."), nsHuddles.T("View requests")
	}
	put := func(wt font.Weight, s string, most int) {
		s = ellipsize(gtx, w.th, 15, wt, s, max(0, most))
		ls := labelSize(gtx, w.th, 15, wt, s)
		at(gtx, image.Pt(x, r.Min.Y+(h-ls.Y)/2), ls, func(gtx C) D { return w.th.Label(gtx, 15, wt, hudWhite, s) })
		x += ls.X + gtx.Dp(4)
	}
	ls := labelSize(gtx, w.th, 15, theme.Bold, link)
	end := r.Max.X - bs - gtx.Dp(10) - gtx.Dp(8)
	rest := labelSize(gtx, w.th, 15, theme.Regular, says).X + gtx.Dp(4)
	put(theme.Bold, who, max(gtx.Dp(80), end-x-ls.X-gtx.Dp(8)-rest))
	put(theme.Regular, says, end-x-ls.X-gtx.Dp(8))
	at(gtx, image.Pt(x, r.Min.Y+(h-ls.Y)/2), ls, func(gtx C) D {
		cl := w.click("knocks-view")
		return button(gtx, cl, ls, nil, func(gtx C) D {
			d := w.th.Label(gtx, 15, theme.Bold, hudWhite, link)
			underline(gtx, d, ls.X, hudWhite)
			return d
		})
	})
	at(gtx, image.Pt(r.Max.X-bs-gtx.Dp(10), r.Min.Y+(h-bs)/2), image.Pt(bs, bs), func(gtx C) D {
		return button(gtx, w.click("knocks-close"), image.Pt(bs, bs), func(gtx C, hov bool) {
			if hov {
				theme.RRect(gtx, image.Rectangle{Max: image.Pt(bs, bs)}, gtx.Dp(6), hudBtnHover)
			}
		}, func(gtx C) D { iconAt(gtx, image.Pt(bs, bs), "close", 16, hudWhite); return D{} })
	})
	return h
}

// .requestAlert, by theme: base-hgl-2, otl-hgl-2 and content-hgl-2
var knockInks = [2][3]color.NRGBA{
	{{R: 0xe3, G: 0xff, B: 0xf3, A: 0xff}, {G: 0x7a, B: 0x5a, A: 0xff}, {G: 0x7a, B: 0x5a, A: 0xff}},
	{{R: 0x05, G: 0x24, B: 0x1b, A: 0xff}, {R: 0x25, G: 0x9b, B: 0x69, A: 0xff}, {R: 0x3d, G: 0xaa, B: 0x7c, A: 0xff}},
}

// dockKnocks is the docked bar's .requestAlert, its right edge at right. It returns
// where it begins.
func (c *Controller) dockKnocks(gtx C, th *theme.Theme, st huddle.State, right, mid int, wide bool) int {
	n := len(st.Knocking)
	if n == 0 {
		return right
	}
	d := &c.dock
	cl := d.click("knocks")
	if cl.Clicked(gtx) {
		c.showPeople()
	}
	says := nsHuddles.T("{count, plural, =1 {# person is} other {# people are}} requesting to join", "count", n)
	txt := says
	if !wide {
		txt = itoa(n)
	}
	ink := knockInks[0]
	if th.Dark {
		ink = knockInks[1]
	}
	ls := labelSize(gtx, th, 15, theme.Bold, txt)
	is := gtx.Dp(18)
	sz := image.Pt(gtx.Dp(8)+is+gtx.Dp(8)+ls.X+gtx.Dp(8), gtx.Dp(36))
	left := right - sz.X
	at(gtx, image.Pt(left, mid-sz.Y/2), sz, func(gtx C) D {
		dd := button(gtx, cl, sz, func(gtx C, _ bool) {
			box := image.Rectangle{Max: sz}
			theme.RRect(gtx, box, gtx.Dp(12), ink[0])
			theme.Border(gtx, box, gtx.Dp(12), max(1, gtx.Dp(1)), ink[1])
		}, func(gtx C) D {
			at(gtx, image.Pt(gtx.Dp(8), (sz.Y-is)/2), image.Pt(is, is), func(gtx C) D { iconAt(gtx, image.Pt(is, is), "user", 18, ink[2]); return D{} })
			at(gtx, image.Pt(gtx.Dp(8)+is+gtx.Dp(8), (sz.Y-ls.Y)/2), ls, func(gtx C) D { return th.Label(gtx, 15, theme.Bold, ink[2], txt) })
			return D{}
		})
		popups.Tooltip(gtx, th, d.tip("knocks"), cl.Hovered(), sz, popups.Above, nsHuddles.T("View {count, plural, =1 {join request} other {join requests}}", "count", n), "")
		return dd
	})
	return left - gtx.Dp(8)
}

// showPeople brings the huddle's window with its people open.
func (c *Controller) showPeople() {
	c.mu.Lock()
	c.wantPeople = true
	c.mu.Unlock()
	c.openOrRaise()
	c.changed()
}

func (c *Controller) takePeople() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	want := c.wantPeople
	c.wantPeople = false
	return want
}

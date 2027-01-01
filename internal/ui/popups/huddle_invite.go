package popups

import (
	"context"
	"image"
	"log"
	"slices"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// "Invite people to your huddle" (boot-shared HuddleInviteChannelOrStart and,
// for a group conversation, HuddleInviteMpim):
//
//   - the title over a line of what an invitation is: "You can invite whomever
//     you’d like to the huddle, and they’ll receive a notification to join.",
//     or from a private conversation "You can invite people from outside this
//     private conversation, but they may have restricted access to messages.";
//   - who is in it: up to three pictures and "{a}, {b}, and you are in this
//     huddle.";
//   - the people picker ("Find someone to invite…");
//   - HuddleInviteSuggestionTabs: "Suggested", the conversation's people who
//     aren't in it and then five one talks to often, at most 25, and "Invited",
//     each with "Invited" (paper-plane) or "Joining soon" (clock). Rows are 60px
//     and the list at most 240px;
//   - "Copy Huddle Link" at the left, "Cancel" and "Send Invite" ("Send
//     Invites" for more than one), which is inviteMembers: rooms.notifyMember
//     for each.

var nsHuddles = i18n.NS("huddles")

// HuddleInvite is what the dialog needs to know of the huddle.
type HuddleInvite struct {
	Private bool
	Note    string // what inviting somebody here brings with it
	// State is who is in it besides the viewer, and who was invited, with
	// Slack's status ("pending", "joining_soon").
	State func() (in []string, invited map[string]string)
	// Suggest are people to offer, the closest first. It is asked every frame.
	Suggest func() []core.User
	Send    func(ctx context.Context, users []string) error
	// Whose is who Send's error is about; "" where it doesn't say.
	Whose func(error) string
	Link  func() // copies the huddle's link; nil where it has none
}

const (
	hiRowH    = 60  // a suggestion's row
	hiListH   = 240 // and the most of them that show at once
	hiAvatar  = 36
	hiSuggest = 25
)

// NewHuddleInviteModal opens it over h.
func NewHuddleInviteModal(h Host, o HuddleInvite) *AddPeopleModal {
	p := NewAddPeopleModal(h, core.Conv{})
	p.huddle, p.sugBtn = &o, map[string]*widget.Clickable{}
	p.people.Axis = layout.Vertical
	p.add.Enabled = func() bool { return !p.adding && len(p.picked) > 0 }
	p.modal.o.Title, p.modal.o.TitleIcon, p.modal.o.TitleAfter = nsHuddles.T("Invite people to your huddle"), "", ""
	p.modal.o.Buttons = nil
	if o.Link != nil {
		p.modal.o.Buttons = append(p.modal.o.Buttons, &ModalButton{Label: nsHuddles.T("Copy Huddle Link"), Kind: BtnOutline, Left: true, Do: func() bool { o.Link(); return false }})
	}
	p.modal.o.Buttons = append(p.modal.o.Buttons, &ModalButton{Label: nsHuddles.T("Cancel"), Kind: BtnOutline}, p.add)
	p.present()
	p.sync()
	return p
}

// present keeps those who are in it, or were invited, out of the search.
func (p *AddPeopleModal) present() {
	in, invited := p.huddle.State()
	p.in = map[string]bool{}
	for _, id := range in {
		p.in[id] = true
	}
	for id := range invited {
		p.in[id] = true
	}
	n := len(p.picked)
	if p.picked = slices.DeleteFunc(p.picked, func(u core.User) bool { return p.in[u.ID] && !p.adding }); len(p.picked) != n {
		p.sync()
	}
}

// ring sends the invitations.
func (p *AddPeopleModal) ring(ids []string) {
	send := p.huddle.Send
	runFor(p.h, asyncTimeout*2, func(ctx context.Context) (struct{}, error) { return struct{}{}, send(ctx, ids) }, func(_ struct{}, err error) {
		p.adding = false
		if err != nil {
			log.Printf("popups: huddle invite: %v", err)
			name := ""
			for i, u := range p.picked {
				if i == 0 || p.huddle.Whose != nil && u.ID == p.huddle.Whose(err) {
					name = userName(u)
				}
			}
			p.h.Toast(nsHuddles.T("{userName} could not be invited to the Huddle.", "userName", name))
			return
		}
		p.modal.Dismiss()
	})
}

// whoIsHere draws the lines over the field, and says how tall they are.
func (p *AddPeopleModal) whoIsHere(gtx layout.Context, th *theme.Theme, cl *Colors, w int) int {
	says := nsHuddles.T("You can invite whomever you’d like to the huddle, and they’ll receive a notification to join.")
	if p.huddle.Private {
		says = nsHuddles.T("You can invite people from outside this private conversation, but they may have restricted access to messages.")
	}
	y := 0
	d := at(gtx, image.Point{}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
		return para(gtx, th, 15, 22, theme.Regular, cl.Fg2, says, 0)
	})
	y += d.Size.Y + dp(gtx, 16)
	in, _ := p.huddle.State()
	if len(in) == 0 {
		return y
	}
	name := func(i int) string {
		if i >= len(in) {
			return ""
		}
		u, _ := lookupUser(p.h, in[i])
		return userName(u)
	}
	here := i18n.Plain(nsHuddles.RT("{participants, plural, =0 {{firstParticipant} and <b>you</b> are} =1 {{firstParticipant}, {secondParticipant}, and <b>you</b> are} other {{firstParticipant}, {secondParticipant}, <a>and # others</a> are}} in this huddle.",
		"participants", len(in)-1, "firstParticipant", name(0), "secondParticipant", name(1)))
	rh := dp(gtx, 22)
	pile := at(gtx, image.Pt(0, y+dp(gtx, 1)), func(gtx layout.Context) layout.Dimensions {
		return facepile(gtx, p.h, in[:min(3, len(in))], 20, 3, cl.Bg)
	})
	x := pile.Size.X + dp(gtx, 8)
	d = at(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(w-x, 1<<20)}
		return para(gtx, th, 15, 22, theme.Regular, cl.Fg, here, 0)
	})
	return y + max(rh, d.Size.Y) + dp(gtx, 12)
}

// suggestions draws the two tabs at y, and says how tall they are.
func (p *AddPeopleModal) suggestions(gtx layout.Context, th *theme.Theme, cl *Colors, w, y int) int {
	_, invited := p.huddle.State()
	type row struct {
		u    core.User
		says string // Slack's status of an invitation, "" for a suggestion
	}
	var lists [2][]row
	for _, u := range p.huddle.Suggest() {
		if len(lists[0]) < hiSuggest && !p.in[u.ID] && !u.IsBot && !slices.ContainsFunc(p.picked, func(q core.User) bool { return q.ID == u.ID }) {
			lists[0] = append(lists[0], row{u: u})
		}
	}
	var asked []string
	for id := range invited {
		asked = append(asked, id)
	}
	slices.Sort(asked)
	for _, id := range asked {
		u, _ := lookupUser(p.h, id)
		lists[1] = append(lists[1], row{u, invited[id]})
	}
	if p.tabs[0].Clicked(gtx) {
		p.tab = 0
	}
	if p.tabs[1].Clicked(gtx) {
		p.tab = 1
	}
	if len(lists[p.tab]) == 0 {
		p.tab = 1 - p.tab
	}
	if len(lists[p.tab]) == 0 {
		return 0
	}
	top := y
	y += dp(gtx, 16)
	x, th32 := 0, dp(gtx, 32)
	fill(gtx, image.Rect(0, y+th32-1, w, y+th32), cl.Divider)
	for i, label := range [2]string{nsHuddles.T("Suggested"), nsHuddles.T("Invited")} {
		if len(lists[i]) == 0 {
			continue
		}
		tw := textW(gtx, th, 13, theme.Bold, label)
		col := cl.Fg2
		if p.tab == i || p.tabs[i].Hovered() {
			col = cl.Fg
		}
		at(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(tw, th32))
			return clickBox(gtx, &p.tabs[i], nil, func(gtx layout.Context) layout.Dimensions {
				return vcenter(gtx, th32, func(gtx layout.Context) layout.Dimensions { return text(gtx, th, 13, theme.Bold, col, label) })
			})
		})
		if p.tab == i {
			fill(gtx, image.Rect(x, y+th32-dp(gtx, 2), x+tw, y+th32), cl.Aubergine)
		}
		x += tw + dp(gtx, 28)
	}
	y += th32
	rows, rh := lists[p.tab], dp(gtx, hiRowH)
	h := min(rh*len(rows), dp(gtx, hiListH))
	at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		return p.people.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			r := rows[i]
			b := p.sugBtn[r.u.ID]
			if b == nil {
				b = new(widget.Clickable)
				p.sugBtn[r.u.ID] = b
			}
			if r.says == "" && b.Clicked(gtx) {
				p.Pick(r.u)
			}
			draw := func(gtx layout.Context) layout.Dimensions {
				at(gtx, image.Pt(dp(gtx, 8), (rh-dp(gtx, hiAvatar))/2), func(gtx layout.Context) layout.Dimensions { return avatar(gtx, p.h, r.u.Avatar, hiAvatar) })
				tx, name := dp(gtx, 8+hiAvatar+12), userName(r.u)
				line := func(y int, size float32, bold bool, col int, s string) {
					wt, c := theme.Regular, cl.Fg2
					if bold {
						wt, c = theme.Bold, cl.Fg
					}
					at(gtx, image.Pt(tx+col, y), func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Constraints{Max: image.Pt(max(1, w-tx-col), dp(gtx, 22))}
						return text(gtx, th, size, wt, c, s)
					})
				}
				if r.says == "" && r.u.Title == "" {
					line((rh-dp(gtx, 20))/2, 15, true, 0, name)
					return layout.Dimensions{Size: image.Pt(w, rh)}
				}
				line(dp(gtx, 11), 15, true, 0, name)
				if r.says == "" {
					line(dp(gtx, 33), 13, false, 0, r.u.Title)
					return layout.Dimensions{Size: image.Pt(w, rh)}
				}
				ic, says := "paper-plane", nsHuddles.T("Invited")
				if r.says == "joining_soon" {
					ic, says = "clock", nsHuddles.T("Joining soon")
				}
				at(gtx, image.Pt(tx, dp(gtx, 32)), func(gtx layout.Context) layout.Dimensions { return icon(gtx, ic, 16, cl.Fg2) })
				line(dp(gtx, 33), 13, false, dp(gtx, 20), says)
				return layout.Dimensions{Size: image.Pt(w, rh)}
			}
			if r.says != "" {
				return draw(gtx)
			}
			return clickBox(gtx, b, func(gtx layout.Context, s image.Point, hovered bool) {
				if hovered {
					rrect(gtx, image.Rectangle{Max: s}, dp(gtx, 6), cl.BgHover)
				}
			}, draw)
		})
	})
	return y + h - top
}

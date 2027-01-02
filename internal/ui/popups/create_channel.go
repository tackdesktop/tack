package popups

import (
	"context"
	"gioui.org/io/event"
	"image"
	"image/color"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// Slack's "Create a channel" modal (boot-shared Gznj CreateChannelModal,
// build a84662d2d135, 2026-11-08) and the "Add people" step after it
// (EtJj onCreateChannelComplete → L3vL channel invite modal, isFromCreate).
//
// Steps (uihW useSteps): "workspace" (Grid accounts in several
// workspaces; Clack signs in to one, so it never shows), "name",
// "visibility". The footer reads "Step N of M" with Back from step 2 and
// Next, then Create on the last step. While the name has an error (even a
// hidden one), is empty or is still being checked, Next is disabled.
//
//   - Name (LwQ5 + 45Rv): label "Name", a 44px input with the channel
//     icon, placeholder "e.g. plan-budget" and an 80-character countdown;
//     the hint "Channels are where conversations happen around a topic. Use
//     a name that is easy to find and understand." Each edit is lowercased,
//     leading "#"s dropped and whitespace turned into "-"
//     (core.NormalizeChannelName), then checked with
//     conversations.validateName 500 ms later. Errors (PvOQ strings)
//     replace the hint, but only once a second has passed since the first
//     edit (the modal's suppressInlineError).
//   - Visibility (yqBD): "Visibility", radios "Public — anyone in
//     <b>{workspace}</b>" and "Private — only specific people" with
//     "Can only be viewed or joined by invitation". The header adds the
//     channel name under the title with a # or lock icon.
//   - Create: conversations.create. An error replaces the content with its
//     message and the footer with one "Okay" button that closes.
//   - Then Slack opens the new channel and the invite modal: "Add people
//     to #name", a people search ("ex. Nathalie, or @nathalie": Clack
//     adds members by name, not email), and "Skip for now" until someone
//     is picked, when the button becomes "Add".

// CreateChannelOpts open the modal.
type CreateChannelOpts struct {
	// Section is the sidebar section it was opened from (a custom section
	// or Starred keeps the new channel; see core.CreateChannel).
	Section string
	// Name prefills the name; Private starts on Private.
	Name    string
	Private bool
}

// Create-channel strings (create_channel_modal / channel_modal /
// channel_invite namespaces).
const (
	ccTitle        = "Create a channel"
	ccNameLabel    = "Name"
	ccPlaceholder  = "e.g. plan-budget"
	ccHint         = "Channels are where conversations happen around a topic. Use a name that is easy to find and understand."
	ccVisibility   = "Visibility"
	ccPublicPre    = "Public — anyone in "
	ccPrivate      = "Private — only specific people"
	ccPrivateSub   = "Can only be viewed or joined by invitation"
	ccInviteTitle  = "Add people to "
	ccInviteSearch = "ex. Nathalie, or @nathalie"
	ccSkip         = "Skip for now"
	ccAdd          = "Add"
)

// ccDebounce is 45Rv's validateName debounce; ccRevealErr is how long the
// modal keeps name errors hidden after the first edit.
var (
	ccDebounce  = 500 * time.Millisecond
	ccRevealErr = time.Second
)

// CreateChannelModal is the open modal.
type CreateChannelModal struct {
	h     Host
	o     CreateChannelOpts
	modal *Modal

	step      int                 // 0 name, 1 visibility; stepPlace comes between them
	places    []core.ChannelPlace // Tack: the teams to choose from
	place     int                 // in places
	placeBtn  []widget.Clickable
	asksPlace bool // several places and none implied
	ed        widget.Editor
	focused   bool
	name      string
	gen       int    // bumped by every edit: stale checks are dropped
	checking  bool   // a validateName is pending for name
	code      string // its verdict ("" ok)
	edited    bool
	showErr   bool
	private   bool
	pubBtn    widget.Clickable
	privBtn   widget.Clickable
	creating  bool
	createErr string
	workspace string

	next, back, create, okay *ModalButton
	// OnCreated runs after the channel exists (tests; the shell navigates
	// through the Host).
	OnCreated func(core.Conv)
}

// NewCreateChannelModal builds the modal; show it with h.ShowOverlay.
func NewCreateChannelModal(h Host, o CreateChannelOpts) *CreateChannelModal {
	c := &CreateChannelModal{h: h, o: o, private: o.Private}
	c.ed.SingleLine = true
	c.ed.Submit = true
	c.workspace = "this workspace"
	if a := h.Core(); a != nil {
		select {
		case <-a.DataReady():
			if n := strings.TrimSpace(a.RecentSnapshot().Team.Name); n != "" {
				c.workspace = n
			}
		default:
		}
	}
	c.pickPlaces()
	c.next = &ModalButton{Label: nsCreateCh.T("Next"), Kind: BtnPrimary, Enabled: c.canNext, Do: func() bool { c.Next(); return false }}
	c.back = &ModalButton{Label: nsCreateCh.T("Back"), Kind: BtnOutline, Do: func() bool { c.Back(); return false }}
	c.create = &ModalButton{Label: nsCreateCh.T("Create"), Kind: BtnPrimary, Enabled: func() bool { return !c.creating }, Do: func() bool { c.Create(); return false }}
	c.okay = &ModalButton{Label: nsCreateCh.T("Okay"), Kind: BtnPrimary}
	c.modal = NewModal(h, ModalOpts{Title: nsCreateCh.T(ccTitle), Body: c.layout, FocusStops: func() []event.Tag {
		if c.step == 0 {
			return []event.Tag{&c.ed}
		}
		if c.step == stepPlace {
			return []event.Tag{&c.placeBtn[c.place]}
		}
		if c.private { // a radio group is one tab stop: the checked radio
			return []event.Tag{&c.privBtn}
		}
		return []event.Tag{&c.pubBtn}
	}})
	if o.Name != "" {
		c.SetName(o.Name)
	}
	c.sync()
	return c
}

// Layout and Dismissed make it an Overlay.
func (c *CreateChannelModal) Layout(gtx layout.Context) layout.Dimensions { return c.modal.Layout(gtx) }
func (c *CreateChannelModal) Dismissed() bool                             { return c.modal.Dismissed() }

// Dismiss closes it.
func (c *CreateChannelModal) Dismiss() { c.modal.Dismiss() }

// Step is "name" or "visibility".
func (c *CreateChannelModal) Step() string {
	switch c.step {
	case 1:
		return "visibility"
	case stepPlace:
		return "place"
	}
	return "name"
}

// Name is the (normalized) name typed so far.
func (c *CreateChannelModal) Name() string { return c.name }

// NameError is the message under the name input ("" for none or while
// still hidden).
func (c *CreateChannelModal) NameError() string {
	if !c.showErr {
		return ""
	}
	return channelNameError(c.h, c.code, c.workspaceName())
}

// CreateError is the error that replaced the content after Create.
func (c *CreateChannelModal) CreateError() string { return c.createErr }

func (c *CreateChannelModal) workspaceName() string {
	if c.workspace == "this workspace" {
		return ""
	}
	return c.workspace
}

// SetName replaces the name as if typed (normalized and checked).
func (c *CreateChannelModal) SetName(s string) {
	c.ed.SetText(s)
	c.onEdit()
}

// SetPrivate picks the visibility.
func (c *CreateChannelModal) SetPrivate(p bool) { c.private = p; c.sync() }

// CanNext reports whether Next would leave the name step: a name whose
// validateName check came back clean (tests wait on it; NameError alone
// reads "" while the check is still pending or its error still hidden).
func (c *CreateChannelModal) CanNext() bool { return c.canNext() }

func (c *CreateChannelModal) canNext() bool {
	return c.step == stepPlace || c.step == 0 && !c.checking && c.code == "" && c.name != ""
}

// Next leaves the name step.
func (c *CreateChannelModal) Next() {
	if !c.canNext() {
		return
	}
	if c.step == 0 && c.asksPlace {
		c.step = stepPlace
	} else {
		c.step = 1
		c.fitPlace()
	}
	c.sync()
}

// Back returns to the name step.
func (c *CreateChannelModal) Back() {
	if c.step == 1 && c.asksPlace {
		c.step = stepPlace
	} else {
		c.step = 0
	}
	c.sync()
}

// Create makes the channel (conversations.create); on success the shell
// opens it and the "Add people" step follows.
func (c *CreateChannelModal) Create() {
	if c.creating || c.step != 1 {
		return
	}
	c.creating = true
	o := core.CreateChannelOpts{Name: c.name, Private: c.private, Section: c.o.Section}
	if len(c.places) > 0 {
		o.Place = c.places[c.place].ID
	}
	run(c.h, func(ctx context.Context) (core.Conv, error) {
		a := c.h.Core()
		if a == nil {
			return core.Conv{}, context.Canceled
		}
		return a.CreateChannel(ctx, o)
	}, func(v core.Conv, err error) {
		c.creating = false
		if err != nil {
			c.createErr = channelNameError(c.h, core.ChannelNameCode(err), c.workspaceName())
			c.sync()
			return
		}
		c.modal.Dismiss()
		c.h.Navigate("c/" + v.ID)
		if c.OnCreated != nil {
			c.OnCreated(v)
		}
		if len(c.places) == 0 { // a team's channel has the team's people
			c.h.ShowOverlay(NewAddPeopleModal(c.h, v))
		}
	})
	c.h.Invalidate()
}

// sync points the modal's header and footer at the current step.
func (c *CreateChannelModal) sync() {
	o := &c.modal.o
	o.Subtitle, o.SubtitleIcon = "", ""
	total := 2
	if c.asksPlace {
		total = 3
	}
	switch {
	case c.createErr != "":
		o.Buttons, o.FooterNote = []*ModalButton{c.okay}, ""
	case c.step == 0:
		o.Buttons, o.FooterNote = []*ModalButton{c.next}, nsCreateCh.T("Step {currentStepIndex} of {totalSteps}", "currentStepIndex", 1, "totalSteps", total)
	case c.step == stepPlace:
		o.Buttons, o.FooterNote = []*ModalButton{c.back, c.next}, nsCreateCh.T("Step {currentStepIndex} of {totalSteps}", "currentStepIndex", 2, "totalSteps", total)
		o.Subtitle, o.SubtitleIcon = c.name, "hash"
	default:
		o.Buttons, o.FooterNote = []*ModalButton{c.back, c.create}, nsCreateCh.T("Step {currentStepIndex} of {totalSteps}", "currentStepIndex", total, "totalSteps", total)
		o.Subtitle, o.SubtitleIcon = c.name, "hash"
		if c.private {
			o.SubtitleIcon = "lock"
		}
	}
}

// onEdit normalizes the input like Slack's and schedules the check.
func (c *CreateChannelModal) onEdit() {
	raw := c.ed.Text()
	norm := core.NormalizeChannelName(raw)
	if norm != raw {
		caret, _ := c.ed.Selection()
		prefix := string([]rune(raw)[:min(caret, utf8.RuneCountInString(raw))])
		n := utf8.RuneCountInString(core.NormalizeChannelName(prefix))
		c.ed.SetText(norm)
		c.ed.SetCaret(n, n)
	}
	if norm == c.name && c.edited {
		return
	}
	c.name = norm
	c.gen++
	gen := c.gen
	c.checking = true
	if !c.edited {
		c.edited = true
		time.AfterFunc(ccRevealErr, func() { post(c.h, func() { c.showErr = true }) })
	}
	app := c.h.Core()
	time.AfterFunc(ccDebounce, func() {
		postTo(c.h, app, func() {
			if gen != c.gen || c.modal.Dismissed() {
				return
			}
			name := c.name
			run(c.h, func(ctx context.Context) (string, error) {
				a := c.h.Core()
				if a == nil {
					return "", context.Canceled
				}
				return a.ValidateChannelName(ctx, name)
			}, func(_ string, err error) {
				if gen != c.gen {
					return
				}
				c.checking = false
				c.code = core.ChannelNameCode(err)
			})
		})
	})
}

func (c *CreateChannelModal) events(gtx layout.Context) {
	if !c.focused && c.step == 0 && c.createErr == "" {
		gtx.Execute(key.FocusCmd{Tag: &c.ed})
		c.focused = true
	}
	for {
		e, ok := c.ed.Update(gtx)
		if !ok {
			break
		}
		switch e.(type) {
		case widget.ChangeEvent:
			c.onEdit()
		case widget.SubmitEvent:
			c.Next()
		}
	}
	for i := range c.placeBtn {
		if c.placeBtn[i].Clicked(gtx) {
			c.place = i
		}
	}
	if c.pubBtn.Clicked(gtx) {
		c.private = false
		c.sync()
	}
	if c.privBtn.Clicked(gtx) {
		c.private = true
		c.sync()
	}
}

func (c *CreateChannelModal) layout(gtx layout.Context) layout.Dimensions {
	c.events(gtx)
	th := c.h.Theme()
	cl := colorsOf(th)
	w := gtx.Constraints.Max.X
	if c.createErr != "" {
		d := para(loose(gtx, image.Pt(w, 1<<20)), th, 15, 22, theme.Regular, cl.Fg, c.createErr, 0)
		return layout.Dimensions{Size: image.Pt(w, d.Size.Y+dp(gtx, 4))}
	}
	switch c.step {
	case 1:
		return c.layoutVisibility(gtx, th, cl, w)
	case stepPlace:
		return c.layoutPlace(gtx, th, cl, w)
	}
	return c.layoutName(gtx, th, cl, w)
}

func ccErrColor(th *theme.Theme, cl *Colors) color.NRGBA {
	if th.Dark {
		return cl.Danger
	}
	return rgb(0xe01e5a) // --dt_color-content-imp
}

func (c *CreateChannelModal) layoutName(gtx layout.Context, th *theme.Theme, cl *Colors, w int) layout.Dimensions {
	y := 0
	lh := dp(gtx, 22)
	at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, lh)}
		return vcenter(gtx, lh, func(gtx layout.Context) layout.Dimensions {
			return text(gtx, th, 15, theme.Bold, cl.Fg, nsCreateCh.T(ccNameLabel))
		})
	})
	y += lh + dp(gtx, 8) // .p-channel_name_input__input margin-top 8
	ih := dp(gtx, 44)    // c-input_text--large
	errText := c.NameError()
	at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(w, ih))
		d := field(gtx, th, &c.ed, nsCreateCh.T(ccPlaceholder), "hash", 44, 18)
		if errText != "" {
			stroke(gtx, image.Rect(0, 0, w, ih), dp(gtx, 8), border1(gtx), ccErrColor(th, cl))
		}
		// .c-input_character_count--large: the characters left, 18px,
		// content-sec (content-imp when negative), on the input's bg
		left := c.h.Core().MaxChannelName() - utf8.RuneCountInString(c.name)
		num := strconv.Itoa(left)
		col := cl.Fg3
		if left < 0 {
			col = ccErrColor(th, cl)
		}
		nw := textW(gtx, th, 18, theme.Regular, num)
		bx := w - dp(gtx, 12) - nw
		rrect(gtx, image.Rect(bx-dp(gtx, 6), dp(gtx, 2), w-dp(gtx, 2), ih-dp(gtx, 2)), dp(gtx, 6), cl.Bg)
		at(gtx, image.Pt(bx, 0), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(nw+dp(gtx, 2), ih)}
			return vcenter(gtx, ih, func(gtx layout.Context) layout.Dimensions {
				return text(gtx, th, 18, theme.Regular, col, num)
			})
		})
		return d
	})
	y += ih
	if errText != "" {
		// c-inline_alert: 13px content-imp with the warning icon, margin 4 0
		y += dp(gtx, 4)
		d := at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
			ec := ccErrColor(th, cl)
			at(gtx, image.Pt(0, dp(gtx, 2)), func(gtx layout.Context) layout.Dimensions {
				return icon(gtx, "warning", 14, ec)
			})
			return at(gtx, image.Pt(dp(gtx, 20), 0), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Constraints{Max: image.Pt(w-dp(gtx, 20), 1<<20)}
				return para(gtx, th, 13, 18, theme.Regular, ec, errText, 0)
			})
		})
		y += d.Size.Y + dp(gtx, 4)
	} else {
		// .c-input hint: 13px, #1d1c1db3, padding-top 4
		y += dp(gtx, 4)
		d := at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
			return para(gtx, th, 13, 18, theme.Regular, cl.Fg2, nsCreateCh.T(ccHint), 0)
		})
		y += d.Size.Y
	}
	y += dp(gtx, 20) // margin-bottom 20
	return layout.Dimensions{Size: image.Pt(w, y)}
}

// radio draws Slack's 18px radio (c-input_radio).
func radio(gtx layout.Context, cl *Colors, on bool) layout.Dimensions {
	sz := dp(gtx, 18)
	aloud.Chosen(gtx.Ops, image.Pt(sz, sz), on)
	c := image.Pt(sz/2, sz/2)
	if on {
		theme.Circle(gtx, c, sz, cl.Highlight)
		theme.Circle(gtx, c, dp(gtx, 8), rgb(0xffffff))
	} else {
		theme.Circle(gtx, c, sz, theme.WithAlpha(cl.Fg, 0x80))
		theme.Circle(gtx, c, sz-2*border1(gtx), cl.Bg)
	}
	return layout.Dimensions{Size: image.Pt(sz, sz)}
}

func (c *CreateChannelModal) layoutVisibility(gtx layout.Context, th *theme.Theme, cl *Colors, w int) layout.Dimensions {
	y := 0
	lh := dp(gtx, 22)
	at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, lh)}
		return vcenter(gtx, lh, func(gtx layout.Context) layout.Dimensions {
			return text(gtx, th, 15, theme.Bold, cl.Fg, nsCreateCh.T(ccVisibility))
		})
	})
	y += lh + dp(gtx, 8)
	row := func(btn *widget.Clickable, on bool, label func(gtx layout.Context) layout.Dimensions, sub string) {
		d := at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
			return clickBox(gtx, btn, nil, func(gtx layout.Context) layout.Dimensions {
				at(gtx, image.Pt(0, dp(gtx, 2)), func(gtx layout.Context) layout.Dimensions { return radio(gtx, cl, on) })
				tx := dp(gtx, 28)
				ld := at(gtx, image.Pt(tx, 0), label)
				hgt := ld.Size.Y
				if sub != "" {
					sd := at(gtx, image.Pt(tx, hgt), func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Constraints{Max: image.Pt(w-tx, 1<<20)}
						return para(gtx, th, 13, 18, theme.Regular, cl.Fg2, sub, 0)
					})
					hgt += sd.Size.Y
				}
				return layout.Dimensions{Size: image.Pt(w, maxInt(hgt, dp(gtx, 22)))}
			})
		})
		y += d.Size.Y + dp(gtx, 12)
	}
	public, private, where := true, true, c.workspace
	if len(c.places) > 0 {
		p := c.places[c.place]
		public, private, where = p.Public, p.Private, p.Name
	}
	if public {
		row(&c.pubBtn, !c.private, func(gtx layout.Context) layout.Dimensions {
			// "Public — anyone in <b>{workspace}</b>" (create_channel_modal),
			// its parts in the locale's order
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, lh)}
			px := 0
			for _, p := range nsCreateCh.RT("Public — anyone in <b>{workspace}</b>", "workspace", where) {
				wt := theme.Regular
				if p.Tag == "b" {
					wt = theme.Bold
				}
				txt := p.Text
				at(gtx, image.Pt(px, 0), func(gtx layout.Context) layout.Dimensions {
					return vcenter(gtx, lh, func(gtx layout.Context) layout.Dimensions {
						return text(gtx, th, 15, wt, cl.Fg, txt)
					})
				})
				px += textW(gtx, th, 15, wt, txt)
			}
			return layout.Dimensions{Size: image.Pt(w, lh)}
		}, "")
	}
	if private {
		row(&c.privBtn, c.private, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, lh)}
			vcenter(gtx, lh, func(gtx layout.Context) layout.Dimensions {
				return text(gtx, th, 15, theme.Regular, cl.Fg, nsCreateCh.T(ccPrivate))
			})
			return layout.Dimensions{Size: image.Pt(w, lh)}
		}, nsCreateCh.T(ccPrivateSub))
	}
	y += dp(gtx, 8)
	return layout.Dimensions{Size: image.Pt(w, y)}
}

// stepPlace is Tack's step between the two: which team the channel is in.
const stepPlace = 2

// pickPlaces reads where the channel may be. The section the modal was
// opened from answers it, and so does having one place only.
func (c *CreateChannelModal) pickPlaces() {
	a := c.h.Core()
	if a == nil {
		return
	}
	c.places = a.ChannelPlaces()
	c.placeBtn = make([]widget.Clickable, len(c.places))
	c.asksPlace = len(c.places) > 1
	for i, p := range c.places {
		if p.ID == c.o.Section {
			c.place, c.asksPlace = i, false
		}
	}
}

// SetPlace picks the i-th place.
func (c *CreateChannelModal) SetPlace(i int) { c.place = i; c.sync() }

// fitPlace keeps the visibility among those the place allows.
func (c *CreateChannelModal) fitPlace() {
	if len(c.places) == 0 {
		return
	}
	p := c.places[c.place]
	c.private = p.Private && (c.private || !p.Public)
}

func (c *CreateChannelModal) layoutPlace(gtx layout.Context, th *theme.Theme, cl *Colors, w int) layout.Dimensions {
	lh, y := dp(gtx, 22), 0
	line := func(x int, wt font.Weight, s string) {
		at(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w-x, lh)}
			return vcenter(gtx, lh, func(gtx layout.Context) layout.Dimensions { return text(gtx, th, 15, wt, cl.Fg, s) })
		})
	}
	line(0, theme.Bold, "Team")
	y += lh + dp(gtx, 8)
	for i, p := range c.places {
		at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
			return clickBox(gtx, &c.placeBtn[i], nil, func(gtx layout.Context) layout.Dimensions {
				at(gtx, image.Pt(0, dp(gtx, 2)), func(gtx layout.Context) layout.Dimensions { return radio(gtx, cl, i == c.place) })
				return layout.Dimensions{Size: image.Pt(w, lh)}
			})
		})
		line(dp(gtx, 28), theme.Regular, p.Name)
		y += lh + dp(gtx, 12)
	}
	return layout.Dimensions{Size: image.Pt(w, y+dp(gtx, 8))}
}

// ---- Add people (the channel invite modal, isFromCreate) ----

// AddPeopleModal is "Add people to #channel" after a create.
type AddPeopleModal struct {
	h       Host
	of      *core.App // the workspace it was opened in
	ch      core.Conv
	modal   *Modal
	ed      widget.Editor
	focused bool
	query   string
	gen     int
	found   []core.User                  // who the search brought
	results []core.User                  // who of them is shown
	cant    map[string]string            // of found, who can't be added, and why
	rowBtn  map[string]*widget.Clickable // by user: a row may change places under the pointer
	picked  []core.User
	chipBtn []widget.Clickable
	adding  bool
	skip    *ModalButton
	add     *ModalButton
	in      map[string]bool // who is in it already
	huddle  *HuddleInvite   // it rings people into a huddle instead
	tabs    [2]widget.Clickable
	tab     int
	people  layout.List
	sugBtn  map[string]*widget.Clickable
}

// NewInviteModal is it for a conversation there was already, with users
// picked: where there is no Slack, everything that adds people opens it.
func NewInviteModal(h Host, ch core.Conv, users []string) *AddPeopleModal {
	p := NewAddPeopleModal(h, ch)
	p.skip.Label = nsCreateCh.T("Cancel")
	if ch.Kind == "im" || ch.Kind == "mpim" {
		p.modal.o.Title, p.modal.o.TitleIcon, p.modal.o.TitleAfter = i18n.L("Add people to this conversation"), "", ""
		p.in = map[string]bool{ch.User: true}
		for _, id := range ch.Members {
			p.in[id] = true
		}
	}
	if a := h.Core(); a != nil {
		for _, id := range users {
			if u, ok := a.User(id); ok && !p.in[id] {
				p.picked = append(p.picked, u)
			}
		}
	}
	p.sync()
	return p
}

// note says what adding somebody means there, "" when it is only that.
func (p *AddPeopleModal) note() string {
	if p.huddle != nil {
		return p.huddle.Note
	}
	a := p.h.Core()
	if a == nil || !a.NotSlack {
		return ""
	}
	switch p.ch.Kind {
	case "im":
		return i18n.L("A new conversation starts, with everyone in it. What you two said stays here.")
	case "mpim":
		return i18n.L("They see what is said from now on, not what was said before.")
	}
	whole, may := a.InviteTeam(p.ch.ID)
	switch team := a.ChannelTeam(p.ch.ID); {
	case !may:
		return NobodyToAdd(a, p.ch)
	case whole != "":
		return i18n.F("Everyone in {team} is already in it. Who you add joins the whole team, with all its open channels.", "team", team)
	case team != "":
		return i18n.F("Only people of {team} can be in this channel.", "team", team)
	}
	return ""
}

// warns reports whether note is of what comes with adding somebody, and not
// only of who can be.
func (p *AddPeopleModal) warns() bool {
	return p.huddle == nil && p.ch.Kind != "private" && p.note() != ""
}

// may reports whether the viewer can add anybody there.
func (p *AddPeopleModal) may() bool {
	a := p.h.Core()
	if p.huddle != nil || a == nil || !a.NotSlack || p.ch.Kind == "im" || p.ch.Kind == "mpim" {
		return true
	}
	_, may := a.InviteTeam(p.ch.ID)
	return may
}

// NobodyToAdd says who adds people to a channel where the viewer doesn't.
func NobodyToAdd(a *core.App, ch core.Conv) string {
	whole, _ := a.InviteTeam(ch.ID)
	switch {
	case whole != "":
		return i18n.F("Only an owner of {team} can add people to it.", "team", whole)
	case ch.Kind == "private":
		return i18n.L("Only a Channel Manager can add people to this channel.")
	}
	return i18n.L("People can’t be added to this channel from here.")
}

// NewAddPeopleModal builds the invite step for a channel just created.
func NewAddPeopleModal(h Host, ch core.Conv) *AddPeopleModal {
	p := &AddPeopleModal{h: h, ch: ch, of: h.Core()}
	p.ed.SingleLine = true
	p.ed.Submit = true
	ic := "hash"
	if ch.Kind == "private" {
		ic = "lock"
	}
	p.skip = &ModalButton{Label: nsCreateCh.T(ccSkip), Kind: BtnOutline}
	p.add = &ModalButton{Label: nsCreateCh.T(ccAdd), Kind: BtnPrimary, Enabled: func() bool { return !p.adding && p.may() }, Do: func() bool { p.Add(); return false }}
	// "Add people to {channelName}" (channel_invite): the text around the
	// channel entity (icon and name)
	pre, post := "", ""
	seen := false
	for _, part := range nsCreateCh.RT("Add people to {channelName}", "channelName", "#") {
		switch {
		case part.Arg == "channelName":
			seen = true
		case seen:
			post += part.Text
		default:
			pre += part.Text
		}
	}
	p.whoCant(p.gen)
	p.modal = NewModal(h, ModalOpts{Title: pre, TitleIcon: ic, TitleAfter: ch.Name + post, Body: p.layout,
		Buttons: []*ModalButton{p.skip}, FocusStops: func() []event.Tag { return []event.Tag{&p.ed} }})
	return p
}

// Layout and Dismissed make it an Overlay.
func (p *AddPeopleModal) Layout(gtx layout.Context) layout.Dimensions { return p.modal.Layout(gtx) }
func (p *AddPeopleModal) Dismissed() bool                             { return p.modal.Dismissed() }

// Dismiss closes it ("Skip for now").
func (p *AddPeopleModal) Dismiss() { p.modal.Dismiss() }

// Channel is the channel people are added to.
func (p *AddPeopleModal) Channel() core.Conv { return p.ch }

// Buttons are the footer's labels.
func (p *AddPeopleModal) Buttons() []string {
	var out []string
	for _, b := range p.modal.o.Buttons {
		out = append(out, b.Label)
	}
	return out
}

// Pick adds u to the people to add.
func (p *AddPeopleModal) Pick(u core.User) {
	for _, q := range p.picked {
		if q.ID == u.ID {
			return
		}
	}
	p.picked = append(p.picked, u)
	p.ed.SetText("")
	p.search("") // invalidate any outstanding invitee lookup
	p.sync()
}

// Picked are the people chosen so far.
func (p *AddPeopleModal) Picked() []core.User { return p.picked }

func (p *AddPeopleModal) unpick(i int) {
	p.picked = append(p.picked[:i:i], p.picked[i+1:]...)
	p.sync()
}

func (p *AddPeopleModal) sync() {
	if p.huddle != nil {
		p.add.Label = nsHuddles.T("Send Invite")
		if len(p.picked) > 1 {
			p.add.Label = nsHuddles.T("Send Invites")
		}
		return
	}
	if len(p.picked) > 0 {
		p.modal.o.Buttons = []*ModalButton{p.add}
	} else {
		p.modal.o.Buttons = []*ModalButton{p.skip}
	}
}

// Add invites the picked people (conversations.invite) and closes.
func (p *AddPeopleModal) Add() {
	if p.adding || len(p.picked) == 0 || !p.may() {
		return
	}
	p.adding = true
	ids := make([]string, len(p.picked))
	for i, u := range p.picked {
		ids[i] = u.ID
	}
	if p.huddle != nil {
		p.ring(ids)
		return
	}
	a := p.h.Core()
	if !sameWorkspace(a, p.of) { // another came up under the dialog: its people are others
		p.modal.Dismiss()
		p.h.Toast(i18n.L("Nobody was added: another workspace is open now."))
		return
	}
	runFor(p.h, writeTimeout(a), func(ctx context.Context) (core.Conv, error) {
		if a == nil {
			return core.Conv{}, context.Canceled
		}
		if a.NotSlack {
			return a.AddPeople(ctx, p.ch.ID, ids...)
		}
		return core.Conv{}, a.Invite(ctx, p.ch.ID, ids...)
	}, func(cv core.Conv, err error) {
		p.adding = false
		if err != nil {
			// the add people modal's SUBMIT_ERROR fallback, the modal kept
			// open (its getInviteErrorMessage table isn't ported)
			log.Printf("popups: conversations.invite: %v", err)
			if left := core.RefusedPeople(err); len(left) > 0 { // the others are in
				p.picked = slices.DeleteFunc(p.picked, func(u core.User) bool {
					in := !slices.Contains(left, u.ID)
					if in && p.in != nil {
						p.in[u.ID] = true
					}
					return in
				})
				p.sync()
				ids = left
			}
			if why := a.PeopleRefusal(err, p.ch.ID, ids...); why != "" {
				p.h.Toast(why)
				return
			}
			p.h.Toast(i18n.T("channel_invite", "Couldn’t add {erroredCount, plural, =1 {# person} other {# people}} to the channel. Please try again.", "erroredCount", len(ids)))
			return
		}
		p.modal.Dismiss()
		if cv.ID != "" && cv.ID != p.ch.ID && p.h.Core() == a { // a new one, with everybody
			p.h.Navigate("c/" + cv.ID)
		}
	})
}

// sameWorkspace: a workspace that connected again is another App of the same.
func sameWorkspace(x, y *core.App) bool {
	if x == y || x == nil || y == nil || x.C == nil || y.C == nil {
		return x == y
	}
	return x.C.Creds.Team == y.C.Creds.Team && x.C.Creds.UserID == y.C.Creds.UserID && x.NotSlack == y.NotSlack
}

func (p *AddPeopleModal) search(q string) {
	p.query = q
	p.gen++
	gen := p.gen
	p.found, p.results, p.cant = nil, nil, nil // Enter must never accept a match for the previous query
	if strings.TrimSpace(q) == "" {
		return
	}
	a := p.h.Core()
	run(p.h, func(ctx context.Context) ([]core.User, error) {
		if a == nil {
			return nil, context.Canceled
		}
		return a.SearchUsers(ctx, q, 20)
	}, func(us []core.User, err error) {
		if gen != p.gen || err != nil || p.Dismissed() || p.h.Core() != a {
			return
		}
		self := ""
		if a := p.h.Core(); a != nil {
			self = a.C.Creds.UserID
		}
		out := us[:0:0]
		for _, u := range us {
			if u.ID == self || u.IsBot || p.huddle != nil && p.in[u.ID] {
				continue
			}
			out = append(out, u)
		}
		p.found, p.cant = out, map[string]string{}
		for _, u := range out {
			if p.in[u.ID] {
				p.cant[u.ID] = i18n.T("channel_invite", "Already in this conversation")
			}
		}
		p.arrange()
		p.whoCant(gen)
	})
}

// arrange picks who is shown, six at most and in the search's order: who can't be
// added only takes the room that who can leaves.
func (p *AddPeopleModal) arrange() {
	const most = 6
	can := 0
	for _, u := range p.found {
		if p.cant[u.ID] == "" {
			can++
		}
	}
	can = min(can, most)
	cant := most - can
	p.results = nil
	for _, u := range p.found {
		left := &can
		if p.cant[u.ID] != "" {
			left = &cant
		}
		if *left > 0 {
			*left--
			p.results = append(p.results, u)
		}
	}
}

// whoCant asks which of those found can't be added (inviteExceptionReason).
// With none, it only has the answer at hand for the first search.
func (p *AddPeopleModal) whoCant(gen int) {
	a := p.h.Core()
	if p.huddle != nil || a == nil || a.CantJoin == nil || p.ch.Kind == "im" || p.ch.Kind == "mpim" {
		return
	}
	ids := make([]string, len(p.found))
	for i, u := range p.found {
		ids[i] = u.ID
	}
	run(p.h, func(ctx context.Context) (map[string]string, error) { return a.CantJoin(ctx, p.ch.ID, ids), nil }, func(codes map[string]string, _ error) {
		if gen != p.gen || p.h.Core() != a {
			return
		}
		for id, code := range codes {
			if why := a.WhyNotJoin(code, p.ch.ID); why != "" && p.cant != nil {
				p.cant[id] = why
			}
		}
		p.arrange()
	})
}

// first is who Enter picks.
func (p *AddPeopleModal) first() int {
	return slices.IndexFunc(p.results, func(u core.User) bool { return p.cant[u.ID] == "" })
}

func (p *AddPeopleModal) events(gtx layout.Context) {
	if !p.focused {
		gtx.Execute(key.FocusCmd{Tag: &p.ed})
		p.focused = true
	}
	for {
		e, ok := p.ed.Update(gtx)
		if !ok {
			break
		}
		switch e.(type) {
		case widget.ChangeEvent:
			if t := p.ed.Text(); t != p.query {
				p.search(t)
			}
		case widget.SubmitEvent:
			if i := p.first(); i >= 0 {
				p.Pick(p.results[i])
			} else if len(p.picked) > 0 && strings.TrimSpace(p.ed.Text()) == "" && !p.warns() {
				p.Add() // with something to read first, only the button adds
			}
		}
	}
	for _, u := range p.results {
		if c := p.rowBtn[u.ID]; c != nil && c.Clicked(gtx) && p.cant[u.ID] == "" {
			p.Pick(u)
			break
		}
	}
	for i := range p.chipBtn {
		if i < len(p.picked) && p.chipBtn[i].Clicked(gtx) {
			p.unpick(i)
			break
		}
	}
}

func (p *AddPeopleModal) layout(gtx layout.Context) layout.Dimensions {
	if p.huddle != nil {
		p.present()
	}
	p.events(gtx)
	th := p.h.Theme()
	cl := colorsOf(th)
	w := gtx.Constraints.Max.X
	y := 0
	if p.huddle != nil {
		y = p.whoIsHere(gtx, th, cl, w)
	}
	if note := p.note(); note != "" {
		d := at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
			return para(gtx, th, 13, 18, theme.Regular, cl.Muted, note, 3)
		})
		y += d.Size.Y + dp(gtx, 12)
	}
	if !p.may() { // it has said who does; a field would take names for nothing
		p.skip.Label = i18n.L("Close")
		return layout.Dimensions{Size: image.Pt(w, y)}
	}
	// picked people: chips (name + ×), wrapping
	if len(p.picked) > 0 {
		for len(p.chipBtn) < len(p.picked) {
			p.chipBtn = append(p.chipBtn, widget.Clickable{})
		}
		x, rowH := 0, dp(gtx, 28)
		for i, u := range p.picked {
			name := userName(u)
			cw := dp(gtx, 4) + dp(gtx, 20) + dp(gtx, 6) + textW(gtx, th, 15, theme.Bold, name) + dp(gtx, 6) + dp(gtx, 16) + dp(gtx, 6)
			if x > 0 && x+cw > w {
				x, y = 0, y+rowH+dp(gtx, 6)
			}
			at(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
				return clickBox(gtx, &p.chipBtn[i], func(gtx layout.Context, sz image.Point, hovered bool) {
					bg := theme.WithAlpha(cl.Link, 0x1a)
					if hovered {
						bg = theme.WithAlpha(cl.Link, 0x2a)
					}
					rrect(gtx, image.Rectangle{Max: sz}, dp(gtx, 4), bg)
				}, func(gtx layout.Context) layout.Dimensions {
					at(gtx, image.Pt(dp(gtx, 4), dp(gtx, 4)), func(gtx layout.Context) layout.Dimensions {
						return avatar(gtx, p.h, u.Avatar, 20)
					})
					tx := dp(gtx, 30)
					at(gtx, image.Pt(tx, 0), func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Constraints{Max: image.Pt(cw, rowH)}
						return vcenter(gtx, rowH, func(gtx layout.Context) layout.Dimensions {
							return text(gtx, th, 15, theme.Bold, cl.Link, name)
						})
					})
					at(gtx, image.Pt(cw-dp(gtx, 22), (rowH-dp(gtx, 16))/2), func(gtx layout.Context) layout.Dimensions {
						return icon(gtx, "close", 16, cl.Link)
					})
					return layout.Dimensions{Size: image.Pt(cw, rowH)}
				})
			})
			x += cw + dp(gtx, 6)
		}
		y += rowH + dp(gtx, 12)
	}
	ih := dp(gtx, 44)
	at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(w, ih))
		hint := nsCreateCh.T(ccInviteSearch)
		if p.huddle != nil {
			hint = nsHuddles.T("Find someone to invite…")
		}
		return field(gtx, th, &p.ed, hint, "", 44, 18)
	})
	y += ih
	if len(p.results) > 0 {
		if p.rowBtn == nil {
			p.rowBtn = map[string]*widget.Clickable{}
		}
		y += dp(gtx, 4)
		rh := dp(gtx, 36)
		box := image.Rect(0, y, w, y+rh*len(p.results)+dp(gtx, 12))
		card(gtx, cl, box, dp(gtx, 8))
		ry := y + dp(gtx, 6)
		first := p.first()
		for i, u := range p.results {
			cant, row := p.cant[u.ID], p.rowBtn[u.ID]
			if row == nil {
				row = &widget.Clickable{}
				p.rowBtn[u.ID] = row
			}
			at(gtx, image.Pt(0, ry), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(w, rh))
				return clickBox(gtx, row, func(gtx layout.Context, sz image.Point, hovered bool) {
					if cant == "" && (hovered || i == first) {
						fill(gtx, image.Rectangle{Max: sz}, cl.Highlight)
					}
				}, func(gtx layout.Context) layout.Dimensions {
					fg, fg2, more := cl.Fg, cl.Fg3, u.RealName
					switch {
					case cant != "": // isDisabled: dimmed, with its reason beside the name
						fg, fg2, more = cl.Muted, cl.Muted, cant
					case row.Hovered() || i == first:
						fg, fg2 = cl.HighText, cl.HighText
					}
					at(gtx, image.Pt(dp(gtx, 16), (rh-dp(gtx, 20))/2), func(gtx layout.Context) layout.Dimensions {
						if cant != "" {
							defer paint.PushOpacity(gtx.Ops, .5).Pop()
						}
						return avatar(gtx, p.h, u.Avatar, 20)
					})
					name := userName(u)
					nx := dp(gtx, 44)
					nw := textW(gtx, th, 15, theme.Bold, name)
					at(gtx, image.Pt(nx, 0), func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Constraints{Max: image.Pt(w-nx, rh)}
						return vcenter(gtx, rh, func(gtx layout.Context) layout.Dimensions {
							return text(gtx, th, 15, theme.Bold, fg, name)
						})
					})
					if more != "" && more != name {
						rx := nx + nw + dp(gtx, 8)
						at(gtx, image.Pt(rx, 0), func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints = layout.Constraints{Max: image.Pt(maxInt(1, w-rx-dp(gtx, 16)), rh)}
							return vcenter(gtx, rh, func(gtx layout.Context) layout.Dimensions {
								return text(gtx, th, 15, theme.Regular, fg2, more)
							})
						})
					}
					return layout.Dimensions{Size: image.Pt(w, rh)}
				})
			})
			ry += rh
		}
		y = box.Max.Y
	} else if p.huddle != nil {
		y += p.suggestions(gtx, th, cl, w, y)
	}
	y += dp(gtx, 20)
	return layout.Dimensions{Size: image.Pt(w, y)}
}

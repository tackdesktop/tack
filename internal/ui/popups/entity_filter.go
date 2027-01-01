package popups

import (
	"context"
	"image"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"

	"github.com/some-du6e/clack/internal/acrank"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// The filters whose values are people or conversations: From, In, With and
// Created by of a search, With and In of the Huddles page (SearchFilterFrom,
// SearchFilterIn, SearchFilterWith). They are SearchFilterSearchSelect too
// (srFacetSelect, search_view_tabfilters.go), with the Searcher in place of the
// facets and no row for the query itself: the picked ones, "Clear all" past
// one, "Suggestions", and with a query who and what the Searcher finds, here
// at once and then with what the server knows. Any number can be picked.

// EntityFilter is one of them.
type EntityFilter struct {
	Anchor      image.Rectangle // the pill (window coords)
	Placeholder string
	Chosen      func() []string // ids, the picked ones
	Suggested   func() []string // ids, the best first
	Toggle      func(id string, on bool)
	Clear       func()
	Places      bool // conversations, and the people of those of two
	NoPeople    bool // conversations alone
	NoBots      bool
}

// OpenEntityFilter opens the list under its pill.
func OpenEntityFilter(h Host, o EntityFilter) {
	f := &entityFinder{h: h, o: o, users: map[string]map[string]core.User{}, chans: map[string][]core.ChannelHit{},
		asked: map[string]bool{}, opts: map[string]ugOption{}}
	s := newSRFacetSelect(h, o.Anchor, o.Placeholder, o.Chosen, func() []core.Facet {
		var out []core.Facet
		for _, id := range o.Suggested() {
			if id != "" && !slices.Contains(o.Chosen(), id) {
				out = append(out, core.Facet{Value: id})
			}
		}
		return out
	}, o.Toggle, o.Clear)
	s.who = f
	h.ShowOverlay(s)
}

// entityFinder finds and draws the rows of an EntityFilter.
type entityFinder struct {
	h  Host
	o  EntityFilter
	rk *srACRanker
	// what the server answered, by query
	users map[string]map[string]core.User
	chans map[string][]core.ChannelHit
	asked map[string]bool
	opts  map[string]ugOption // the rows seen, by id
}

// find is the Searcher over q.
func (f *entityFinder) find(q string) []string {
	if f.rk == nil {
		f.rk = newSRACRanker(f.h)
	}
	if f.rk == nil {
		return nil
	}
	its := f.rk.rank(q, f.users[q], !f.o.NoPeople, f.o.Places, f.chans[q])
	if f.o.Places {
		its = append(its, f.rk.mpims(q)...)
	}
	var out []string
	for _, it := range its {
		if f.o.NoBots && it.bot {
			continue
		}
		if o, ok := acOption(it); ok {
			f.opts[o.ID] = o
			out = append(out, o.ID)
		}
	}
	return out
}

// ask asks the server for q once, and then is called when there is more.
func (f *entityFinder) ask(q string, then func()) {
	c := f.h.Core()
	sq := acrank.SearcherQuery(q)
	if c == nil || f.asked[q] || strings.TrimSpace(sq) == "" {
		return
	}
	f.asked[q] = true
	if !f.o.NoPeople {
		run(f.h, func(ctx context.Context) ([]core.User, error) { return c.AutocompleteUsers(ctx, sq, "") }, func(us []core.User, err error) {
			if err != nil {
				delete(f.asked, q)
				return
			}
			f.users[q] = make(map[string]core.User, len(us))
			for _, u := range us {
				f.users[q][u.ID] = u
			}
			then()
		})
	}
	if f.o.Places {
		run(f.h, func(ctx context.Context) ([]core.ChannelHit, error) { return c.AutocompleteChannels(ctx, sq) }, func(hs []core.ChannelHit, err error) {
			if err == nil {
				f.chans[q] = hs
				then()
			}
		})
	}
}

// option is the row of id.
func (f *entityFinder) option(id string) ugOption {
	o, ok := f.opts[id]
	if !ok {
		o = ffOption(f.h, id)
		if o.Label != o.ID { // else it may still arrive
			f.opts[id] = o
		}
	}
	return o
}

// name is what the row of id says.
func (f *entityFinder) name(id string) string {
	o := f.option(id)
	if c := f.h.Core(); o.User && c != nil && id == c.Self().ID {
		return i18n.F("{name} (you)", "name", o.Label)
	}
	return o.Label
}

// picture draws what goes before the name, 20dp, and returns the name's x.
func (f *entityFinder) picture(gtx layout.Context, cl *Colors, id string, x, rh int, act bool) int {
	o := f.option(id)
	sz := dp(gtx, 20)
	if o.User {
		at(gtx, image.Pt(x, (rh-sz)/2), func(gtx layout.Context) layout.Dimensions { return avatar(gtx, f.h, o.Avatar, 20) })
		return x + sz + dp(gtx, 8)
	}
	fg := cl.Fg
	if act {
		fg = cl.HighText
	}
	at(gtx, image.Pt(x+dp(gtx, 2), (rh-dp(gtx, 16))/2), func(gtx layout.Context) layout.Dimensions {
		return icon(gtx, convIcon(o.Conv.Kind), 16, fg)
	})
	return x + sz + dp(gtx, 8)
}

// nothing draws "Nothing found".
func (f *entityFinder) nothing(gtx layout.Context, th *theme.Theme, cl *Colors, rh int) {
	at(gtx, image.Pt(dp(gtx, 24), 0), func(gtx layout.Context) layout.Dimensions {
		return vcenter(gtx, rh, func(gtx layout.Context) layout.Dimensions {
			return text(gtx, th, 15, theme.Regular, cl.Fg2, nsSearch.T("Nothing found"))
		})
	})
}

// acOption is a Searcher's hit as a row; not those of apps' workflows and the
// like, nor Slackbot, which no filter takes.
func acOption(it srACItem) (ugOption, bool) {
	switch it.kind {
	case srAIMember:
		return ugOption{ID: it.id, Label: it.label, Sub: it.alt, Avatar: it.avatar, User: true}, it.id != "USLACKBOT"
	case srAIChannel:
		kind := "channel"
		if it.private {
			kind = "private"
		}
		return ugOption{ID: it.id, Label: it.label, Conv: core.Conv{ID: it.id, Name: it.label, Kind: kind}}, true
	case srAIMpim:
		return ugOption{ID: it.id, Label: it.label, Conv: core.Conv{ID: it.id, Name: it.label, Kind: "mpim"}}, true
	}
	return ugOption{}, false
}

// ---- the search's own ----

// refID is the person or the conversation a modifier's value names: a
// reference's id, you for "me", and for what was typed who has that handle or
// which channel has that name; the value itself when there is none.
func (v *SearchView) refID(key, val string) string {
	if id := srRefID(val); id != "" {
		return id
	}
	c := v.h.Core()
	if c == nil {
		return val
	}
	if strings.EqualFold(val, "me") {
		return c.Self().ID
	}
	k := [2]string{key, val}
	if r, ok := v.refs[k]; ok && time.Since(r.at) < time.Second {
		return r.id
	}
	id := whoIs(c, key, val)
	if v.refs == nil {
		v.refs = map[[2]string]foundRef{}
	}
	v.refs[k] = foundRef{id, time.Now()}
	return id
}

// foundRef is who or what a typed value named, and when that was looked up: it is asked
// for in every frame, and names come and change.
type foundRef struct {
	id string
	at time.Time
}

func whoIs(c *core.App, key, val string) string {
	name := strings.TrimLeft(val, "@#")
	if key == "in" && !strings.HasPrefix(val, "@") {
		for _, cv := range c.RecentSnapshot().Convs {
			if cv.Name == name {
				return cv.ID
			}
		}
		if strings.HasPrefix(val, "#") {
			return val
		}
	}
	for _, u := range c.KnownUsersRaw() {
		if u.Handle == name {
			return u.ID
		}
	}
	return val
}

// entityMenu is the list of a pill whose values are people or places.
func (v *SearchView) entityMenu(gtx layout.Context, key string, slot int, suggested []core.FilterSuggestion) {
	anchor := v.pillR[slot]
	if anchor.Empty() {
		anchor = v.pillR[srPMore]
	}
	places := key == "in"
	hint := nsSearch.T("Ex. Zoe Maxwell")
	if places {
		hint = nsSearch.T("Ex. #project-unicorn")
	}
	ref := func(id string) string {
		if strings.HasPrefix(id, "U") || strings.HasPrefix(id, "W") {
			return "<@" + id + ">"
		}
		return "<#" + id + ">"
	}
	chosen := func() []string {
		var out []string
		for _, x := range v.values(key) {
			if id := v.refID(key, x); !strings.EqualFold(id, "activity") && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		return out
	}
	suggest := v.suggestions(places, suggested)
	OpenEntityFilter(v.h, EntityFilter{Anchor: v.win(gtx, anchor), Placeholder: hint, Places: places, Chosen: chosen,
		Suggested: func() []string { return suggest },
		Toggle: func(id string, on bool) {
			q := v.q
			for _, x := range v.values(key) {
				if v.refID(key, x) == id {
					q = q.Toggle(key, x)
				}
			}
			if on {
				q = q.Toggle(key, ref(id))
			}
			v.setQuery(q)
		},
		Clear: func() {
			q := v.q
			for _, x := range v.values(key) {
				if !strings.EqualFold(x, "activity") {
					q = q.Toggle(key, x)
				}
			}
			v.setQuery(q)
		}})
}

// suggestions are who the results are from, or where they are, then you, or
// the conversations opened last: five.
func (v *SearchView) suggestions(places bool, from []core.FilterSuggestion) []string {
	var out []string
	add := func(id string) {
		if id != "" && len(out) < 5 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, f := range from {
		add(f.ID)
	}
	if places {
		for _, c := range v.inChannels() {
			add(c.ID)
		}
		return out
	}
	if c := v.h.Core(); c != nil {
		if self := c.Self().ID; len(out) == 5 && !slices.Contains(out, self) {
			out[4] = self
		} else {
			add(self)
		}
	}
	if ids, _ := srRecents(); len(out) < 5 {
		for _, id := range ids {
			if c, ok := v.h.Core().Conv(id); ok && c.Kind == "im" {
				add(c.User)
			}
		}
	}
	return out
}

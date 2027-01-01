package core

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"sync"

	"github.com/some-du6e/clack/internal/slack"
)

// What dragging does in the sidebar: where a section may go, and which
// sections take a conversation (client-boot-render GOFw r, boot +/e6 Eh).

// SectionFixed reports a section that stands for something of the service's
// own (FixedSection): it isn't renamed, deleted or filled by hand.
func (a *App) SectionFixed(id string) bool { return a.FixedSection != nil && a.FixedSection(id) }

// SectionMoves is canChannelSectionBeReordered: Slack's own sections and the
// viewer's move, the ones only the client has don't.
func (a *App) SectionMoves(id string) bool {
	_, ok := a.rawSection(id)
	return ok && !clientLocalSection(id)
}

// SectionTakes is canDropChannelInSection: the viewer's sections and Starred
// take every conversation, any other only what belongs in it.
func (a *App) SectionTakes(id, typ, ch string) bool {
	c, ok := a.Conv(ch)
	if !ok || c.File {
		return false
	}
	home := ""
	if a.HomeSection != nil {
		if home, ok = a.HomeSection(ch); !ok {
			return false
		}
	}
	if a.SectionFixed(id) {
		return id == home
	}
	switch typ {
	case "standard", "stars":
		return !clientLocalSection(id)
	case "apps":
		typ = "recent_apps"
	}
	return home == "" && typ == a.ownSectionType(c)
}

// ownSectionType is getDefaultSectionType: where c is while no section of the
// viewer's has it.
func (a *App) ownSectionType(c Conv) string {
	dm := c.Kind == "im" || c.Kind == "mpim"
	a.S.RLock()
	secs := slices.Clone(a.S.Sections)
	a.S.RUnlock()
	switch {
	case c.Code != nil && hasSectionType(secs, "coding_channels"):
		return "coding_channels"
	case a.connectSectionOn(secs) && a.extShared(c.ID):
		return "slack_connect"
	case dm && a.isAppDM(c.ID) && !a.AgentInDMSidebar(c.ID):
		return "recent_apps"
	case dm:
		return "direct_messages"
	}
	return "channels"
}

// placed is secs in order, with id right before by, or right after it, and
// each one's next with it; nil when that changes nothing.
func placed(secs []slack.Section, id, by string, after bool) ([]slack.Section, error) {
	at := func(l []slack.Section, id string) int {
		return slices.IndexFunc(l, func(s slack.Section) bool { return s.ID == id })
	}
	was := orderSections(secs)
	from := at(was, id)
	if from < 0 || at(was, by) < 0 {
		return nil, errors.New("core: no such section")
	}
	if id == by {
		return nil, nil
	}
	s := was[from]
	l := slices.Delete(slices.Clone(was), from, from+1)
	to := at(l, by)
	if after {
		to++
	}
	if to == from {
		return nil, nil
	}
	l = slices.Insert(l, to, s)
	for i := range l {
		l[i].Next = ""
		if i+1 < len(l) {
			l[i].Next = l[i+1].ID
		}
	}
	return l, nil
}

// PlaceSection is a section dropped before (or after) section by:
// updateChannelSection's users.channelSections.set {channel_section_id,
// next_channel_section_id}. The sidebar has it at once, and back where it was
// when it is refused.
func (a *App) PlaceSection(ctx context.Context, id, by string, after bool) (err error) {
	a.holdSections()
	defer func() { a.letSections(ctx, err) }()
	a.S.RLock()
	was := slices.Clone(a.S.Sections)
	a.S.RUnlock()
	l, err := placed(was, id, by, after)
	if err != nil || l == nil {
		return err
	}
	next := ""
	for _, s := range l {
		if s.ID == id {
			next = s.Next
		}
	}
	a.S.SetSections(l)
	a.emit(Event{Type: "sidebar_changed"})
	if err := a.C.Call(ctx, "users.channelSections.set", url.Values{"channel_section_id": {id}, "next_channel_section_id": {next}}, nil); err != nil {
		a.S.RLock()
		now := slices.Clone(a.S.Sections)
		a.S.RUnlock()
		if l := putBack(now, was, id); l != nil {
			a.S.SetSections(l)
			a.emit(Event{Type: "sidebar_changed"})
		}
		return err
	}
	a.refreshSections(ctx)
	return nil
}

// putBack is secs with id by the one it was next to in was.
func putBack(secs, was []slack.Section, id string) []slack.Section {
	old := orderSections(was)
	i := slices.IndexFunc(old, func(s slack.Section) bool { return s.ID == id })
	if i < 0 || len(old) < 2 {
		return nil
	}
	by, after := old[max(i-1, 0)].ID, true
	if i == 0 {
		by, after = old[1].ID, false
	}
	l, _ := placed(secs, id, by, after)
	return l
}

// moveHere has the sidebar show a move before the service has it
// (moveManyChannels' optimistic update), and returns what puts back the part
// that wasn't made.
func (a *App) moveHere(star, unstar []string, ins, rem []SectionItems) (back func(SectionMove)) {
	for _, ch := range unstar {
		a.setStarred(ch, false)
	}
	for _, ch := range star {
		a.setStarred(ch, true)
	}
	a.S.RLock()
	was := slices.Clone(a.S.Sections)
	a.S.RUnlock()
	now := slices.Clone(was)
	for i := range now {
		s := &now[i]
		if s.Type != "standard" {
			continue
		}
		ids := slices.Clone(s.ChannelIDsPage.ChannelIDs)
		drop := func(items []SectionItems, of func(SectionItems) bool) {
			for _, it := range items {
				if of(it) {
					ids = slices.DeleteFunc(ids, func(id string) bool { return slices.Contains(it.Channels, id) })
				}
			}
		}
		drop(ins, func(SectionItems) bool { return true }) // a conversation is in one of them
		drop(rem, func(it SectionItems) bool { return it.Section == s.ID })
		for _, it := range ins {
			if it.Section == s.ID {
				ids = append(slices.Clone(it.Channels), ids...)
			}
		}
		for _, it := range rem {
			if it.Section == s.ID || a.HomeSection == nil {
				continue
			}
			for _, ch := range it.Channels { // back where it belongs
				taken := slices.ContainsFunc(ins, func(x SectionItems) bool { return slices.Contains(x.Channels, ch) })
				if home, _ := a.HomeSection(ch); home == s.ID && !taken && !slices.Contains(ids, ch) {
					ids = append(ids, ch)
				}
			}
		}
		s.ChannelIDsPage.ChannelIDs, s.ChannelIDsPage.Count = ids, len(ids)
	}
	moves := len(ins)+len(rem) > 0
	if moves {
		a.S.SetSections(now)
	}
	a.emit(Event{Type: "sidebar_changed"})
	return func(done SectionMove) {
		for _, ch := range unstar {
			if !slices.Contains(done.Unstarred, ch) {
				a.setStarred(ch, true)
			}
		}
		for _, ch := range star {
			if !slices.Contains(done.Starred, ch) {
				a.setStarred(ch, false)
			}
		}
		if moves {
			a.S.RLock()
			secs := slices.Clone(a.S.Sections)
			a.S.RUnlock()
			a.S.SetSections(asBefore(secs, was, (SectionMove{Insert: ins, Remove: rem}).Channels()))
		}
		a.emit(Event{Type: "sidebar_changed"})
	}
}

// asBefore is secs with chs, and only them, in the sections where was has them:
// the rest may have changed since.
func asBefore(secs, was []slack.Section, chs []string) []slack.Section {
	for i := range secs {
		s := &secs[i]
		at := slices.IndexFunc(was, func(o slack.Section) bool { return o.ID == s.ID })
		if s.Type != "standard" || at < 0 {
			continue
		}
		old := was[at].ChannelIDsPage.ChannelIDs
		ids := slices.DeleteFunc(slices.Clone(s.ChannelIDsPage.ChannelIDs), func(id string) bool { return slices.Contains(chs, id) })
		for n, id := range old {
			if slices.Contains(chs, id) {
				ids = slices.Insert(ids, min(n, len(ids)), id)
			}
		}
		s.ChannelIDsPage.ChannelIDs, s.ChannelIDsPage.Count = ids, len(ids)
	}
	return secs
}

// sectionsHeld counts the changes that the sidebar shows and the service doesn't
// have yet. A list read meanwhile lacks some of them, so none is: it is read
// after the last one.
type sectionsHeld struct {
	mu   sync.Mutex
	n    int
	late bool // somebody wanted it meanwhile
}

func (a *App) holdSections() {
	a.held.mu.Lock()
	a.held.n++
	a.held.mu.Unlock()
}

// letSections ends a holdSections. After a change that failed the list is read
// whoever wanted it: part of it may have been made.
func (a *App) letSections(ctx context.Context, err error) {
	a.held.mu.Lock()
	a.held.n--
	a.held.late = a.held.late || err != nil
	read := a.held.n == 0 && a.held.late
	if read {
		a.held.late = false
	}
	a.held.mu.Unlock()
	switch {
	case read && err != nil: // ctx may be over, and the failure is to be told now
		go a.refreshSections(a.bg)
	case read:
		a.refreshSections(ctx)
	}
}

// sectionsLater reports that the list isn't to be read now.
func (a *App) sectionsLater() bool {
	a.held.mu.Lock()
	defer a.held.mu.Unlock()
	a.held.late = a.held.late || a.held.n > 0
	return a.held.n > 0
}

// sectionsMissed is a list that couldn't be read: the next change reads it.
func (a *App) sectionsMissed() {
	a.held.mu.Lock()
	a.held.late = true
	a.held.mu.Unlock()
}

// The three below are what the service has already done, in the sidebar before
// the list that says so is read.

func (a *App) changeSections(f func([]slack.Section) []slack.Section) {
	a.S.RLock()
	secs := slices.Clone(a.S.Sections)
	a.S.RUnlock()
	if secs = f(secs); secs != nil {
		a.S.SetSections(secs)
		a.emit(Event{Type: "sidebar_changed"})
	}
}

// sectionMade has s before s.Next, or where a new section goes without one:
// over the first that isn't Starred.
func (a *App) sectionMade(s slack.Section) {
	a.changeSections(func(secs []slack.Section) []slack.Section {
		at := func(id string) int { return slices.IndexFunc(secs, func(o slack.Section) bool { return o.ID == id }) }
		if at(s.ID) >= 0 {
			return nil
		}
		if at(s.Next) < 0 {
			s.Next = ""
			for _, o := range orderSections(secs) {
				if o.Type != "stars" {
					s.Next = o.ID
					break
				}
			}
		}
		for i := range secs {
			if secs[i].Next == s.Next {
				secs[i].Next = s.ID
			}
		}
		return append(secs, s)
	})
}

func (a *App) sectionRenamed(id, name, emoji string) {
	a.changeSections(func(secs []slack.Section) []slack.Section {
		i := slices.IndexFunc(secs, func(s slack.Section) bool { return s.ID == id })
		if i < 0 {
			return nil
		}
		secs[i].Name, secs[i].Emoji = name, emoji
		return secs
	})
}

// sectionGone takes a section out, and its conversations to where they belong.
func (a *App) sectionGone(id string) {
	a.changeSections(func(secs []slack.Section) []slack.Section {
		i := slices.IndexFunc(secs, func(s slack.Section) bool { return s.ID == id })
		if i < 0 {
			return nil
		}
		gone := secs[i]
		secs = slices.Delete(secs, i, i+1)
		for i := range secs {
			s := &secs[i]
			if s.Next == id {
				s.Next = gone.Next
			}
			if a.HomeSection == nil {
				continue
			}
			ids := slices.Clone(s.ChannelIDsPage.ChannelIDs)
			for _, ch := range gone.ChannelIDsPage.ChannelIDs {
				if home, _ := a.HomeSection(ch); home == s.ID && !slices.Contains(ids, ch) {
					ids = append(ids, ch)
				}
			}
			s.ChannelIDsPage.ChannelIDs, s.ChannelIDsPage.Count = ids, len(ids)
		}
		return secs
	})
}

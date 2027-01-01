package core

import (
	"context"
	"errors"
	"net/url"
	"slices"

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
func (a *App) PlaceSection(ctx context.Context, id, by string, after bool) error {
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
		a.S.SetSections(was)
		a.emit(Event{Type: "sidebar_changed"})
		return err
	}
	a.refreshSections(ctx)
	return nil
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
			a.S.SetSections(was)
		}
		a.emit(Event{Type: "sidebar_changed"})
	}
}

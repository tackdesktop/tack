package ui

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/views"
)

// People are added to a group, which has no limit of nine there, and to a
// conversation between two, which becomes a new one with everybody.
func TestTackAddPeople(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	c := e.a.data.core
	if c.MaxDM() < 200 {
		t.Errorf("a conversation holds %d", c.MaxDM())
	}
	var group, direct core.Conv
	for _, id := range c.S.ConvIDs() {
		switch cv, _ := c.Conv(id); {
		case cv.Kind == "mpim" && len(cv.Members) == 3 && group.ID == "":
			group = cv
		case cv.Kind == "im" && cv.User != c.Self().ID && direct.ID == "":
			direct = cv
		}
	}
	person := func(out ...string) core.User {
		for _, u := range c.KnownUsers() {
			if !u.IsBot && u.ID != c.Self().ID && !slices.Contains(out, u.ID) {
				return u
			}
		}
		t.Fatal("nobody")
		return core.User{}
	}
	// opened from the details, as from the command
	asked := func(ch string, users ...string) *popups.AddPeopleModal {
		t.Helper()
		e.a.closeOverlays()
		if len(users) == 0 {
			d := views.NewChannelDetails(e.a, ch)
			d.InviteOnOpen(nil)
			e.a.ShowOverlay(detailsOverlay{d: d, a: e.a})
		} else {
			e.a.OpenInviteToChannel(ch, users)
		}
		var m *popups.AddPeopleModal
		e.until("the dialog", 5*time.Second, func() bool {
			var ok bool
			m, ok = topOverlay[*popups.AddPeopleModal](e.a)
			return ok
		})
		return m
	}
	who := person(group.Members...)
	m := asked(group.ID)
	m.Pick(who)
	m.Add()
	e.until("they are in the group", 5*time.Second, func() bool {
		cv, _ := c.Conv(group.ID)
		return m.Dismissed() && slices.Contains(cv.Members, who.ID)
	})

	who = person(direct.User)
	if m = asked(direct.ID, who.ID); len(m.Picked()) != 1 {
		t.Fatalf("picked: %v", m.Picked())
	}
	e.settle(100 * time.Millisecond)
	at := e.a.router.Current()
	e.press(key.NameReturn, 0) // the second Enter of the command: the note wasn't read yet
	e.settle(300 * time.Millisecond)
	if m.Dismissed() || e.a.router.Current() != at {
		t.Fatal("Enter added them before anybody could read what it means")
	}
	m.Add()
	e.until("a new conversation with everybody", 5*time.Second, func() bool {
		cv, _ := c.Conv(strings.TrimPrefix(string(e.a.router.Current()), "c/"))
		return m.Dismissed() && cv.Kind == "mpim" && slices.Contains(cv.Members, who.ID) && slices.Contains(cv.Members, direct.User)
	})

	ch := ids["engenharia-geral"]
	if m = asked(ch, who.ID); m.Channel().ID != ch || len(m.Picked()) != 1 {
		t.Errorf("a channel: %+v", m.Channel())
	}
}

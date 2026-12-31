package huddleui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/op"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// Invite people, in Slack: the ⋯ menu's first row opens the dialog over the
// huddle, which offers people who aren't in it, and rings those picked.
func TestInvitePeople(t *testing.T) {
	e, s := windowShotEnv(t, false, 2)
	menu := e.c.moreMenu(s, s.State(), e.w)
	if menu[0].Label != "Invite people" {
		t.Fatalf("first row %+v", menu[0])
	}
	menu[0].Do()
	if len(e.w.overlays) != 1 {
		t.Fatalf("%d dialogs", len(e.w.overlays))
	}
	d := e.w.overlays[0].(*popups.AddPeopleModal)
	if got := d.Buttons(); !slices.Equal(got, []string{"Copy Huddle Link", "Cancel", "Send Invite"}) {
		t.Errorf("buttons %q", got)
	}
	strs := strings.Join(hudStrings(hudSurface{w: 700, h: 640, draw: func(gtx C) { e.w.layout(gtx) }}), "\n")
	for _, want := range []string{"Invite people to your huddle", "Find someone to invite…", "in this huddle."} {
		if !strings.Contains(strs, want) {
			t.Errorf("the dialog didn't draw %q: %q", want, strs)
		}
	}
	render(t, "invite-people", 700, 640, func(gtx C) { e.w.layout(gtx) })
	third, _ := e.h.app.User("U0THIRD001")
	fourth, _ := e.h.app.User("U0FOURTH01")
	d.Pick(third)
	d.Pick(fourth)
	if got := d.Buttons(); got[len(got)-1] != "Send Invites" {
		t.Errorf("two people: %q", got)
	}
	render(t, "invite-people-two", 700, 640, func(gtx C) { e.w.layout(gtx) })
	d.Add()
	var ops op.Ops
	waitFor(t, "both rung", func() bool {
		ops.Reset()
		e.w.layout(shotCtx(&ops, 700, 640))
		return len(fakeCalls(e.fk, "rooms.notifyMember")) == 2 && d.Dismissed()
	})
	for i, c := range fakeCalls(e.fk, "rooms.notifyMember") {
		if c.Params.Get("channel_id") != hcChannel || c.Params.Get("user_id") != []string{"U0THIRD001", "U0FOURTH01"}[i] {
			t.Errorf("%v", c.Params)
		}
	}
}

type inviteLine struct {
	handLine
	mu    sync.Mutex
	takes bool
	rang  []string
}

func (l *inviteLine) Invites() bool { return l.takes }
func (l *inviteLine) Invite(_ context.Context, users []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rang = append(l.rang, users...)
	return nil
}

// A call of another service offers it once the call takes more people, without
// Slack's link.
func TestInvitePeopleToALine(t *testing.T) {
	e, _ := windowShotEnv(t, false, 2)
	l := &inviteLine{handLine: handLine{up: make(chan *huddle.Leg, 1)}}
	s, err := huddle.Join(context.Background(), huddle.Options{Client: lineRoom{}, SelfID: huddle.FakeSelfUser, Logf: t.Logf,
		Device: huddle.NewToneDevice(440), Line: func(string) huddle.Line { return l }}, hcChannel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	<-l.up
	has := func() bool {
		return slices.ContainsFunc(e.c.moreMenu(s, s.State(), e.w), func(it popups.MenuItem) bool { return it.Label == "Invite people" })
	}
	if has() {
		t.Error("offered by a call that takes nobody else")
	}
	l.takes = true
	if !has() {
		t.Error("not offered")
	}
	if err := s.Invite(context.Background(), []string{"U0THIRD001"}); err != nil || !slices.Equal(l.rang, []string{"U0THIRD001"}) {
		t.Errorf("%v %v", err, l.rang)
	}
}

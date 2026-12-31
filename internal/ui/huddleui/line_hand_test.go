package huddleui

import (
	"context"
	"encoding/json"
	"image"
	"net/url"
	"slices"
	"sync"
	"testing"

	"gioui.org/op"

	"github.com/some-du6e/clack/internal/huddle"
)

// lineRoom answers rooms.join with a call of another service.
type lineRoom struct{}

func (lineRoom) Call(_ context.Context, method string, _ url.Values, out any) error {
	return json.Unmarshal([]byte(`{"ok":true,"call":{"call_id":"R1","free_willy":{"meeting":{"MeetingId":"R1","MediaPlacement":{"AudioHostUrl":"line:D1","SignalingUrl":"line:D1"}},"attendee":{"AttendeeId":"a1","JoinToken":"x"}}},"huddle":{"id":"R1"}}`), out)
}

type handLine struct {
	up     chan *huddle.Leg
	mu     sync.Mutex
	hand   bool
	react  bool
	raised []bool
	sent   []string
}

func (l *handLine) Run(ctx context.Context, leg *huddle.Leg) error {
	leg.Connected()
	leg.People([]huddle.LinePerson{{User: huddle.FakeRemoteUser, Hand: 1}})
	l.up <- leg
	<-ctx.Done()
	return nil
}
func (l *handLine) SetMuted(bool) {}
func (l *handLine) Carries() (bool, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.hand, l.react
}
func (l *handLine) RaiseHand(up bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.raised = append(l.raised, up)
	return nil
}
func (l *handLine) React(e string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, e)
	return nil
}
func (l *handLine) Reacts(e string) bool { return e != "pizza" }

// The toolbar of a call of another service has the hand and the reactions the
// call takes, and none of Slack's stickers, in the window and in the docked bar.
func TestToolbarOffersWhatTheCallCarries(t *testing.T) {
	e, _ := windowShotEnv(t, false, 2)
	l := &handLine{up: make(chan *huddle.Leg, 1), hand: true, react: true}
	s, err := huddle.Join(context.Background(), huddle.Options{Client: lineRoom{}, SelfID: huddle.FakeSelfUser, Logf: t.Logf, OnChange: e.c.onSession,
		Device: huddle.NewToneDevice(440), Line: func(string) huddle.Line { return l }}, hcChannel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	leg := <-l.up
	e.c.mu.Lock()
	e.c.s = s
	e.c.mu.Unlock()

	var ops op.Ops
	draw := func() { ops.Reset(); e.w.layout(shotCtx(&ops, 589, 351)) }
	ids := func() (out []string) {
		for _, group := range e.c.dockComps(s.State()) {
			for _, k := range group {
				out = append(out, k.id)
			}
		}
		return out
	}
	render(t, "line-hand", 589, 351, func(gtx C) { e.w.layout(gtx) })
	if !e.w.stickBtn.Empty() || e.w.reactBtn.Empty() {
		t.Errorf("sticker caret %v, reactions %v", e.w.stickBtn, e.w.reactBtn)
	}
	if got := ids(); slices.Contains(got, "stickers") || !slices.Contains(got, "hand") || !slices.Contains(got, "react") {
		t.Errorf("docked: %v", got)
	}
	for _, it := range e.c.moreMenu(s, s.State(), e.w) {
		if it.Key == "huddle-edit-topic-menu-item" {
			t.Error("a topic the others never see")
		}
	}

	if err := e.c.ToggleHand(); err != nil || !isHand(s.Sticker()) {
		t.Errorf("%v, %q", err, s.Sticker())
	}
	leg.HandLowered()
	if s.Sticker() != "" {
		t.Error("our hand stayed up after somebody lowered it")
	}
	e.w.click("react").Click()
	draw()
	draw()
	if e.w.quick == nil {
		t.Fatal("no picker")
	}
	names := map[string]bool{}
	for _, s := range hudStrings(hudSurface{w: 589, h: 351, draw: func(gtx C) { e.w.layout(gtx) }}) {
		names[s] = true
	}
	if !names["Search all emoji"] {
		t.Error("the picker isn't drawn")
	}
	e.w.quick.react("tada")
	waitFor(t, "the reaction sent", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return slices.Equal(l.sent, []string{"tada"})
	})
	e.w.quick.close.Click()
	draw()

	l.mu.Lock()
	l.hand, l.react = false, false
	l.mu.Unlock()
	e.w.reactBtn = image.Rectangle{}
	draw()
	if !e.w.reactBtn.Empty() {
		t.Error("reactions in a call that has none")
	}
	if got := ids(); slices.Contains(got, "react") || slices.Contains(got, "hand") {
		t.Errorf("docked, a call that carries neither: %v", got)
	}
}

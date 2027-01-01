package teams

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"
)

// Teams knows more ways of being here than Slack's active and away. Standing
// is the viewer's choice among them, kept the same as Teams has it whoever
// changed it, this app or another.

// Standing is an availability the viewer chose and where they work from.
type Standing struct {
	State string    // one of standings; "" leaves it to Teams
	Until time.Time // when Teams takes it back
	Place string    // "office", "remote" or ""
}

var standings = []string{"Available", "Busy", "DoNotDisturb", "BeRightBack", "Away", "Offline"}

// lasts is how long a choice holds when the viewer doesn't say, as in Teams:
// a day for the ones that quiet or claim attention, a week for the others.
// One without an end would outlive the reason for it.
func lasts(state string) time.Duration {
	if state == "Busy" || state == "DoNotDisturb" {
		return 24 * time.Hour
	}
	return 7 * 24 * time.Hour
}

func (s Standing) away() bool {
	return s.State == "Away" || s.State == "Offline" || s.State == "BeRightBack"
}

// Standing is the viewer's, now.
func (b *Bridge) Standing() Standing {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.own.Standing
	if s.State != "" && !s.Until.IsZero() && time.Until(s.Until) <= 0 {
		s.State, s.Until = "", time.Time{}
	}
	return s
}

// Stand chooses an availability until a time (zero: as long as Teams would);
// "" gives it back to Teams.
func (b *Bridge) Stand(state string, until time.Time) error {
	if state != "" && !slices.Contains(standings, state) {
		return logged(errors.New("teams: disponibilidade desconhecida"))
	}
	var body any
	if state != "" {
		if until.IsZero() {
			until = time.Now().Add(lasts(state))
		}
		o := obj{"availability": state, "desiredExpirationTime": until.UTC().Format(teamsTime)}
		if state == "Offline" {
			o["activity"] = "OffWork"
		}
		body = o
	} else {
		until = time.Time{}
	}
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.putMe(ctx, "disponibilidade", "forceavailability/", body)); err != nil {
		return err
	}
	b.mu.Lock()
	b.own.State, b.own.Until = state, until
	b.own.chosen++
	b.own.last = time.Now()
	b.mu.Unlock()
	b.stands()
	return nil
}

// Away is Slack's own switch.
func (b *Bridge) Away(on bool) error {
	now := b.Standing()
	switch {
	case on && now.State == "DoNotDisturb": // the pause stays, and this comes after it
		b.mu.Lock()
		b.own.under = Standing{State: "Away"}
		b.mu.Unlock()
		return nil
	case on:
		return b.Stand("Away", time.Time{})
	case now.away():
		return b.Stand("", time.Time{})
	}
	b.mu.Lock()
	b.own.under = Standing{}
	b.mu.Unlock()
	return nil
}

// Snooze pauses notifications, which in Teams is asking not to be disturbed.
func (b *Bridge) Snooze(until time.Time) error {
	now := b.Standing()
	if time.Until(until) > 0 {
		if now.State != "DoNotDisturb" {
			b.mu.Lock()
			b.own.under = now
			b.mu.Unlock()
		}
		return b.Stand("DoNotDisturb", until)
	}
	if now.State != "DoNotDisturb" {
		return nil
	}
	b.mu.Lock()
	back := b.own.under
	b.own.under = Standing{}
	b.mu.Unlock()
	if back.State != "" && !back.Until.IsZero() && time.Until(back.Until) <= 0 {
		back = Standing{}
	}
	return b.Stand(back.State, back.Until)
}

// WorkFrom says where the viewer works today; "" says nothing.
func (b *Bridge) WorkFrom(place string) error {
	code := map[string]int{"": 0, "office": 1, "remote": 2}
	n, ok := code[place]
	if !ok {
		return logged(errors.New("teams: local de trabalho desconhecido"))
	}
	body := obj{"location": n}
	if n > 0 {
		y, m, d := time.Now().Date()
		body["expirationTime"] = time.Date(y, m, d, 23, 59, 59, 0, time.Local).UTC().Format(teamsTime)
	}
	ctx, cancel := b.writing()
	defer cancel()
	if err := logged(b.remote.putMe(ctx, "local de trabalho", "workLocation/", body)); err != nil {
		return err
	}
	b.mu.Lock()
	b.own.Place = place
	b.mu.Unlock()
	return nil
}

// stands shows the viewer's standing in Slack's terms.
func (b *Bridge) stands() {
	s := b.Standing()
	b.sess.World.Stand(s.away(), s.quiet())
}

// quiet is until when the viewer chose not to be disturbed; zero: they didn't.
func (s Standing) quiet() time.Time {
	switch {
	case s.State != "DoNotDisturb":
		return time.Time{}
	case s.Until.IsZero():
		return time.Now().Add(lasts(s.State))
	}
	return s.Until
}

// readOwn learns the viewer's standing, chosen perhaps on another device or
// before this app started.
func (b *Bridge) readOwn(ctx context.Context) {
	self := b.tenant.Self
	b.mu.Lock()
	chosen := b.own.chosen
	b.mu.Unlock()
	got, err := b.remote.presence(ctx, []string{self})
	p, ok := got[self]
	if err != nil || !ok {
		if err != nil && ctx.Err() == nil {
			log.Printf("teams: o seu status: %v", err)
		}
		return
	}
	b.mu.Lock()
	if b.own.chosen != chosen { // the answer may be from before that
		b.mu.Unlock()
		return
	}
	moved := b.own.State != p.Own.State || !b.own.Until.Equal(p.Own.Until)
	b.own.Standing = p.Own
	fresh := time.Since(b.own.last) < time.Minute // what was asked here may not be told yet
	b.mu.Unlock()
	b.setNote(self, p)
	b.setPresence(self, p.State, p.Quiet)
	if moved {
		b.stands()
	}
	b.inFocusTime(ctx, p.Focus)
	if p.Focus && p.Own.State != "DoNotDisturb" && b.remote.write && !fresh {
		b.sess.World.NoOtherPause()
	}
	if !p.Focus && (p.Own.State != "DoNotDisturb" || b.sess.World.FocusIsAlong()) { // ended there, perhaps with Tack closed
		b.sess.World.FocusOver(p.Own.quiet())
	}
}

// ReadOwn is readOwn for what is about to be changed. What was just chosen here is known, and
// Teams may not tell it yet.
func (b *Bridge) ReadOwn() {
	b.mu.Lock()
	known := time.Since(b.own.last) < time.Minute
	b.mu.Unlock()
	if known {
		return
	}
	ctx, cancel := b.checking()
	defer cancel()
	b.readOwn(ctx)
}

// inFocusTime has focus mode come and go with the calendar's focus time, when the viewer asked
// for that. Teams is who says that it began: it is "Focusing" then, and disturbs nobody.
func (b *Bridge) inFocusTime(ctx context.Context, on bool) {
	b.mu.Lock()
	was := b.own.focus
	b.own.focus = on
	b.mu.Unlock()
	if on && !was && b.sess.World.FollowsFocus() {
		b.sess.World.FocusAlong(b.focusTimeEnds(ctx))
	}
}

// focusTimeEnds is when the event of the focus time that is on ends: one of the viewer's own,
// with nobody else in it. Zero when the calendar doesn't say.
func (b *Bridge) focusTimeEnds(ctx context.Context) (end time.Time) {
	now := time.Now()
	events, err := b.remote.calendar(ctx, now, now.Add(time.Minute), 50)
	if err != nil {
		return
	}
	for _, e := range settled(events, now.Location()) {
		s := e.shown(now.Location())
		if s.AllDay || s.Cancelled || !s.Mine || s.Invited > 1 || s.Start.After(now) || !s.End.After(now) {
			continue
		}
		if end.IsZero() || s.End.Before(end) {
			end = s.End
		}
	}
	return
}

// keepFocus asks for more of the pause of a focus mode without an end, well before it ends.
func (b *Bridge) keepFocus() {
	s := b.Standing()
	if s.State != "DoNotDisturb" || time.Until(s.Until) > 3*24*time.Hour || !b.sess.World.FocusForever() {
		return
	}
	until := time.Now().Add(7 * 24 * time.Hour)
	undo := b.sess.World.FocusAsks(until)
	if b.Stand("DoNotDisturb", until) != nil {
		undo()
	}
}

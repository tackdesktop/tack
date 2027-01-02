package teams

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// ringsFor is how long somebody asked into a call is rung.
const ringsFor = time.Minute

// rings is somebody being rung, and since when: asked again, they have the whole
// time again.
type rings struct {
	user  string
	since time.Time
}

// Invites implements huddle.InviteLine.
func (l *line) Invites() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.up && !l.echo && l.links["addParticipantAndModality"] != ""
}

// Invite implements huddle.InviteLine. A call between two becomes a group's, and
// as in Teams the group's conversation is made for it, with everybody. Who is
// called later is added to that one.
func (l *line) Invite(ctx context.Context, users []string) error {
	l.inviting.Lock() // two at once would make two
	defer l.inviting.Unlock()
	b := l.b
	l.mu.Lock()
	grown := l.grown
	var with []string
	in := map[string]bool{b.tenant.Self: true}
	for mri, p := range l.people {
		in[mri] = true
		with = append(with, p.User)
	}
	for mri := range l.asked {
		in[mri] = true
	}
	l.mu.Unlock()
	var to []obj
	var mris, new []string
	b.umu.RLock()
	for _, id := range users {
		if u := b.users[id]; strings.HasPrefix(u.MRI, "8:") && !in[u.MRI] {
			in[u.MRI] = true
			with, mris = append(with, id), append(mris, u.MRI)
			if !slices.Contains(b.members[grown], id) {
				new = append(new, id)
			}
			to = append(to, obj{"id": u.MRI, "displayName": u.Name, "participantId": uuid()})
		}
	}
	conv := b.convs[l.ch]
	b.umu.RUnlock()
	if len(to) == 0 {
		return errors.New("teams: ninguém novo para chamar")
	}
	message := any(nil)
	switch {
	case l.meet != nil:
		conv, message = l.meet.thread, l.meet.message
	case grown != "":
		if len(new) > 0 {
			if err := b.Invite(grown, new); err != nil {
				return err
			}
		}
		conv, _ = b.convOf(grown)
	case strings.HasPrefix(l.ch, "D"):
		ch, ok := b.Start(with)
		if !ok {
			return errors.New("teams: não deu para juntar todos numa conversa")
		}
		b.umu.RLock()
		conv = b.convs[ch]
		b.umu.RUnlock()
		var err error
		if conv, err = b.born(ctx, ch, conv); err != nil {
			return err
		}
		grown = ch
	}
	since := time.Now()
	l.calls(mris, since)
	err := l.post(ctx, "chamar mais gente", "POST", l.link("addParticipantAndModality"), obj{
		"disableUnmute": false, "participants": obj{"from": l.from, "to": to}, "participantInvitationData": obj{},
		"replacementDetails": nil, "groupContext": nil, "groupChat": obj{"threadId": conv, "messageId": message},
		"links": l.callbacks("conversation", "addParticipantSuccess", "addParticipantFailure")}, nil)
	if err != nil {
		l.quiet(mris, since)
		return err
	}
	l.mu.Lock()
	l.grown = grown
	l.mu.Unlock()
	time.AfterFunc(ringsFor, func() { l.quiet(mris, since) })
	return nil
}

// calls puts people among those being rung.
func (l *line) calls(mris []string, since time.Time) {
	l.ringing(func() bool {
		if l.asked == nil {
			l.asked = map[string]rings{}
		}
		for _, m := range mris {
			l.asked[m] = rings{l.b.userID(m), since}
		}
		return true
	})
}

// quiet takes out those rung since then: all of them, where it is zero.
func (l *line) quiet(mris []string, since time.Time) {
	l.ringing(func() bool {
		n := len(l.asked)
		for _, m := range mris {
			if since.IsZero() || l.asked[m].since.Equal(since) {
				delete(l.asked, m)
			}
		}
		return len(l.asked) != n
	})
}

// ringing changes who is being rung, and shows it.
func (l *line) ringing(change func() bool) {
	l.mu.Lock()
	news := change()
	over := l.over
	l.mu.Unlock()
	if news && !over {
		l.show("sh_room_update", false)
	}
}

// unanswered takes what Teams says of those who declined, or whom it couldn't
// ring.
func (l *line) unanswered(raw json.RawMessage) {
	mris := whom(raw)
	l.logf("%d pessoa(s) não vieram", len(mris))
	l.quiet(mris, time.Time{})
}

// rung are the people being rung, for the room's invites.
func (l *line) rung() map[string]string {
	out := map[string]string{}
	l.mu.Lock()
	defer l.mu.Unlock()
	for mri, r := range l.asked {
		if _, here := l.people[mri]; !here && r.user != demo.SelfID {
			out[r.user] = "pending"
		}
	}
	return out
}

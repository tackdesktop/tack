package teams

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// ringsFor is how long somebody asked into a call is rung.
const ringsFor = time.Minute

// Invites implements huddle.InviteLine.
func (l *line) Invites() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.up && l.links["addParticipantAndModality"] != ""
}

// Invite implements huddle.InviteLine. A call between two becomes a group's, and
// as in Teams the group's conversation is made for it, with everybody.
func (l *line) Invite(ctx context.Context, users []string) error {
	b := l.b
	l.mu.Lock()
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
	var mris []string
	b.umu.RLock()
	for _, id := range users {
		if u := b.users[id]; strings.HasPrefix(u.MRI, "8:") && !in[u.MRI] {
			in[u.MRI] = true
			with, mris = append(with, id), append(mris, u.MRI)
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
	}
	l.calls(mris, true)
	err := l.post(ctx, "chamar mais gente", "POST", l.link("addParticipantAndModality"), obj{
		"disableUnmute": false, "participants": obj{"from": l.from, "to": to}, "participantInvitationData": obj{},
		"replacementDetails": nil, "groupContext": nil, "groupChat": obj{"threadId": conv, "messageId": message},
		"links": l.callbacks("conversation", "addParticipantSuccess", "addParticipantFailure")}, nil)
	if err != nil {
		l.calls(mris, false)
		return err
	}
	time.AfterFunc(ringsFor, func() { l.calls(mris, false) })
	return nil
}

// calls puts people among those being rung, or takes them out.
func (l *line) calls(mris []string, rings bool) {
	l.mu.Lock()
	news := false
	for _, m := range mris {
		if _, was := l.asked[m]; was == rings {
			continue
		}
		news = true
		if rings {
			if l.asked == nil {
				l.asked = map[string]string{}
			}
			l.asked[m] = l.b.userID(m)
		} else {
			delete(l.asked, m)
		}
	}
	over := l.over
	l.mu.Unlock()
	if news && !over {
		l.show("sh_room_update", false)
	}
}

// unanswered takes what Teams says of those who declined, or whom it couldn't
// ring: by their ids, or with more about each.
func (l *line) unanswered(raw json.RawMessage) {
	var a struct {
		Infos []struct {
			ID string `json:"id"`
		} `json:"participantInfos"`
		People json.RawMessage `json:"participants"`
	}
	if json.Unmarshal(raw, &a) != nil {
		return
	}
	var mris []string
	for _, p := range a.Infos {
		mris = append(mris, p.ID)
	}
	var ids []string
	if json.Unmarshal(a.People, &ids) != nil {
		var by []struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(a.People, &by)
		for _, p := range by {
			ids = append(ids, p.ID)
		}
	}
	mris = append(mris, ids...)
	l.logf("%d pessoa(s) não vieram", len(mris))
	l.calls(mris, false)
}

// rung are the people being rung, for the room's invites.
func (l *line) rung() map[string]string {
	out := map[string]string{}
	l.mu.Lock()
	defer l.mu.Unlock()
	for mri, id := range l.asked {
		if _, here := l.people[mri]; !here && id != demo.SelfID {
			out[id] = "pending"
		}
	}
	return out
}

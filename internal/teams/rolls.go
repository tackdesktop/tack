package teams

import (
	"context"
	"log"
	"time"
)

// RefusedAlready is why somebody can't be added where they are already, and with
// RefusedNotInTeam all that is known of a person before asking Teams.
const RefusedAlready = "already_in_channel"

// roll is who is in a conversation, as Teams last said. whole: nobody is left out.
type roll struct {
	at    time.Time
	who   map[string]bool
	whole bool
}

const (
	rollFor  = time.Minute
	rollMost = 1000 // roster reads no more
)

func (b *Bridge) roll(ctx context.Context, conv string) (roll, error) {
	b.mu.Lock()
	r := b.rolls[conv]
	b.mu.Unlock()
	if time.Since(r.at) < rollFor {
		return r, nil
	}
	mris, err := b.remote.members(ctx, conv)
	if err != nil {
		return roll{}, err
	}
	r = roll{at: time.Now(), who: map[string]bool{}, whole: len(mris) > 0 && len(mris) < rollMost}
	for _, m := range mris {
		r.who[m] = true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rolls == nil {
		b.rolls = map[string]roll{}
	}
	b.rolls[conv] = r
	return r, nil
}

// forgetRolls has them asked again: somebody came or went.
func (b *Bridge) forgetRolls() {
	b.mu.Lock()
	b.rolls = nil
	b.mu.Unlock()
}

// CantJoin says of users which can't be added to ch, and why. Nothing is said of
// the others, nor when Teams doesn't answer: it is asked again when they are added.
func (b *Bridge) CantJoin(ctx context.Context, ch string, users []string) map[string]string {
	c, t, ok := b.channel(ch)
	if !ok || b.remote == nil {
		return nil
	}
	here := t.ID // adding somebody to an open channel is adding them to its team
	if c.Private || c.Shared {
		here = c.ID
	}
	in, err := b.roll(ctx, here)
	if err != nil {
		log.Printf("teams: %v", err)
		return nil
	}
	team := roll{}
	if c.Private && !c.Shared {
		if team, err = b.roll(ctx, t.ID); err != nil {
			log.Printf("teams: %v", err)
		}
	}
	out := map[string]string{}
	for _, id := range users {
		switch u, ok := b.person(id); {
		case !ok:
		case in.who[u.MRI]:
			out[id] = RefusedAlready
		case team.whole && !team.who[u.MRI]:
			out[id] = RefusedNotInTeam
		}
	}
	return out
}

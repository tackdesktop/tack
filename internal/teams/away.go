package teams

import (
	"context"
	"slices"
	"strings"
	"time"
)

// Until when somebody is out of the office. Teams says that they are, and
// their calendar says how long: Slack shows both.

// back is when somebody returns, zero when their calendar doesn't tell.
type back struct{ at, asked time.Time }

const (
	backAgain = 30 * time.Minute // a calendar isn't asked sooner than this again
	backMost  = 60               // people asked about at once
)

// findBacks looks up those of got who are out until nobody said when.
func (b *Bridge) findBacks(ctx context.Context, got map[string]presence) {
	now := time.Now()
	who := map[string]string{} // by address
	var unknown []string       // whose address isn't here yet
	for mri, p := range got {
		if !p.Out || p.Note != "" || !p.Back.IsZero() {
			continue
		}
		b.mu.Lock()
		old := b.backs[mri]
		b.mu.Unlock()
		if now.Sub(old.asked) < backAgain && (old.at.IsZero() || now.Before(old.at)) {
			continue
		}
		id := b.userID(mri)
		b.umu.RLock()
		mail := b.users[id].Email
		b.umu.RUnlock()
		if len(who)+len(unknown) == backMost {
			break
		}
		if mail == "" {
			unknown = append(unknown, mri)
		} else {
			who[strings.ToLower(mail)] = mri
		}
	}
	if len(unknown) > 0 {
		all, err := b.remote.someProfiles(ctx, unknown)
		_ = logged(err)
		for mri, u := range all {
			if u.Email != "" {
				who[strings.ToLower(u.Email)] = mri
			}
		}
	}
	var mails []string
	for m := range who {
		mails = append(mails, m)
	}
	for part := range slices.Chunk(mails, askMost) {
		all, err := b.calendarsOf(ctx, part, now, now.AddDate(0, 0, 30))
		if logged(err) != nil {
			return
		}
		found := map[string]time.Time{}
		for _, s := range all {
			found[strings.ToLower(s.ID)] = s.outUntil(now)
		}
		for _, m := range part {
			mri, at := who[m], found[m]
			b.mu.Lock()
			if b.backs == nil {
				b.backs = map[string]back{}
			}
			b.backs[mri] = back{at, now}
			b.mu.Unlock()
			if !at.IsZero() {
				b.setNote(mri, got[mri])
				b.setPresence(mri, got[mri].State)
			}
		}
	}
}

// outUntil is the end of the time away that goes on at now, together with what
// follows it without a break.
func (s whenBusy) outUntil(now time.Time) time.Time {
	end := now
	for more := true; more; {
		more = false
		for _, it := range s.Items {
			if from, to := it.Start.at(), it.End.at(); strings.EqualFold(it.Status, "oof") && !from.After(end) && to.After(end) {
				end, more = to, true
			}
		}
	}
	if end.Equal(now) {
		return time.Time{}
	}
	if l := end.Local(); l.Hour() == 0 && l.Minute() == 0 { // the last day, not the one after
		end = end.Add(-time.Minute)
	}
	return end
}

package teams

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// What time it is for the others: their calendars say when they work, and in
// which zone. Somebody whose zone isn't known shows no clock.

// zone is somebody's, "" when their calendar doesn't tell.
type zone struct {
	name  string
	asked time.Time
}

const (
	zoneAgain   = 12 * time.Hour
	zoneUnknown = time.Hour // until one that wasn't told is asked for again
)

// LookAt has what user's time is looked up, when somebody looks at them.
func (b *Bridge) LookAt(user string) {
	u, ok := b.person(user)
	if !ok || user == demo.SelfID || b.remote == nil || !strings.HasPrefix(u.MRI, "8:orgid:") || !b.remote.isOpen() {
		return
	}
	now := time.Now()
	old, _ := b.zoneOf(u.MRI)
	wait := zoneAgain
	if old.name == "" {
		wait = zoneUnknown
	}
	if now.Sub(old.asked) < wait {
		return
	}
	b.zones.Store(u.MRI, zone{old.name, now}) // now, so that nobody else asks meanwhile
	go func() {
		ctx, cancel := context.WithTimeout(b.ctx, 20*time.Second)
		defer cancel()
		for mail := range b.addressesOf(ctx, []string{u.MRI}) {
			all, err := b.calendarsOf(ctx, []string{mail}, now, now.Add(30*time.Minute))
			if logged(err) != nil || len(all) != 1 || all[0].Error != nil {
				return
			}
			name := all[0].zone(localZone())
			b.zones.Store(u.MRI, zone{name, now})
			if u, ok := b.person(user); ok && name != old.name {
				b.sess.World.PutUser(b.user(u))
			}
		}
	}()
}

// lookAtPartner is LookAt for whom a direct conversation is with.
func (b *Bridge) lookAtPartner(ch string) {
	if !strings.HasPrefix(ch, "D") {
		return
	}
	b.umu.RLock()
	who := slices.Clone(b.members[ch])
	b.umu.RUnlock()
	for _, user := range who {
		b.LookAt(user)
	}
}

func (b *Bridge) zoneOf(mri string) (zone, bool) {
	z, ok := b.zones.Load(mri)
	if !ok {
		return zone{}, false
	}
	return z.(zone), true
}

// theirClock is a person's zone and how far it is from UTC now.
func (b *Bridge) theirClock(mri string) (name string, offset int) {
	if mri == b.tenant.Self || b.remote == nil { // the test scenario's people are all here
		_, offset = time.Now().Zone()
		return localZone(), offset
	}
	z, _ := b.zoneOf(mri)
	l, err := time.LoadLocation(z.name)
	if z.name == "" || err != nil {
		return "", 0
	}
	_, offset = time.Now().In(l).Zone()
	return z.name, offset
}

// zone is the calendar's, for a viewer in mine.
func (s whenBusy) zone(mine string) string {
	name := s.Hours.Zone.Name
	const unset = "Pacific Standard Time"
	if name == unset && !sameClock(windowsZones[unset], mine) && strings.HasPrefix(s.Hours.Start, "08:00") && strings.HasPrefix(s.Hours.End, "17:00") && len(s.Hours.Days) == 5 {
		return "" // what a mailbox has before anybody chooses
	}
	z := windowsZones[name]
	if _, err := time.LoadLocation(name); z == "" && err == nil && strings.Contains(name, "/") {
		z = name
	}
	if sameClock(z, mine) {
		return mine // under another name, and who reads it compares names
	}
	return z // "" is one of their own making
}

// sameClock is whether two zones have the same time all year.
func sameClock(a, b string) bool {
	if a == b {
		return true
	}
	la, err := time.LoadLocation(a)
	lb, errB := time.LoadLocation(b)
	if a == "" || b == "" || err != nil || errB != nil {
		return false
	}
	now := time.Now()
	for month := range 12 {
		t := now.AddDate(0, month, 0)
		_, x := t.In(la).Zone()
		_, y := t.In(lb).Zone()
		if x != y {
			return false
		}
	}
	return true
}

// addressesOf are the people's, by address in lower case.
func (b *Bridge) addressesOf(ctx context.Context, mris []string) map[string]string {
	who := map[string]string{}
	var unknown []string // whose address isn't here yet
	for _, mri := range mris {
		id := b.userID(mri)
		b.umu.RLock()
		mail := b.users[id].Email
		b.umu.RUnlock()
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
			if u.Email != "" && slices.Contains(unknown, mri) {
				who[strings.ToLower(u.Email)] = mri
			}
		}
	}
	return who
}

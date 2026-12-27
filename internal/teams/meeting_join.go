package teams

import (
	"encoding/json"
	"net/url"
	"strings"
)

const meetingsHerePref = "tack_meetings_here"

// MeetingsHere is whether a meeting's call opens in the app, and not on
// Teams web.
func (b *Bridge) MeetingsHere() bool {
	on, _ := b.sess.World.Pref(meetingsHerePref).(bool)
	return on
}

func (b *Bridge) SetMeetingsHere(on bool) {
	b.sess.World.SetPrefs(map[string]any{meetingsHerePref: on})
}

// meetingAt is where a meeting's call is.
type meetingAt struct{ thread, message, tenant, organizer string }

// meetingOf reads a meeting's address. The short ones, with a code, say
// nothing of where it is.
func meetingOf(link string) (m meetingAt, ok bool) {
	u, err := url.Parse(link)
	if err != nil || !joinLink(link) {
		return m, false
	}
	p := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/l/meetup-join/"), "/")
	if len(p) != 2 {
		return m, false
	}
	m.thread, _ = url.PathUnescape(p[0])
	m.message, _ = url.PathUnescape(p[1])
	var c struct{ Tid, Oid string }
	if json.Unmarshal([]byte(u.Query().Get("context")), &c) != nil {
		return m, false
	}
	m.tenant, m.organizer = c.Tid, c.Oid
	return m, strings.HasPrefix(m.thread, "19:") && strings.Contains(m.thread, "@thread.") && m.message != "" && m.tenant != "" && m.organizer != ""
}

// meeting is the one of conversation ch, when its call opens in the app.
func (b *Bridge) meeting(ch string) (meetingAt, bool) {
	b.umu.RLock()
	link := b.joins[ch]
	b.umu.RUnlock()
	if link == "" || !b.MeetingsHere() {
		return meetingAt{}, false
	}
	return meetingOf(link)
}

// openMeeting opens the meeting link leads to: here when it is of a
// conversation of the viewer's and they chose so, else on Teams web.
func (b *Bridge) openMeeting(link string) {
	web := func() { b.OpenCall(link) }
	at, _ := meetingOf(link)
	ch, known := b.idOf(at.thread)
	if _, here := b.meeting(ch); known && here && b.StartCall != nil && b.callable(ch) {
		b.StartCall(ch, web)
		return
	}
	web()
}

package teams

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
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

// meetingAt is where a meeting's call is. One known only by its code has no
// thread until Teams tells it (Bridge.locate).
type meetingAt struct {
	thread, message, tenant, organizer string
	code                               meetingCode
}

// meetingCode is a short address: the meeting's number and its passcode.
type meetingCode struct{ number, pass, link string }

func (c meetingCode) data() any {
	if c.number == "" {
		return nil
	}
	var pass any
	if c.pass != "" {
		pass = c.pass
	}
	return obj{"meetingCode": c.number, "passcode": pass, "meetingUrl": c.link}
}

// meetingOf reads a meeting's address.
func meetingOf(link string) (m meetingAt, ok bool) {
	u, err := url.Parse(link)
	if err != nil || !joinLink(link) {
		return m, false
	}
	if n, short := strings.CutPrefix(u.Path, "/meet/"); short {
		n = strings.TrimSuffix(n, "/")
		if n == "" || strings.ContainsFunc(n, func(r rune) bool { return r != '-' && (r < '0' || r > '9') && (r|0x20 < 'a' || r|0x20 > 'z') }) {
			return m, false
		}
		m.code = meetingCode{n, u.Query().Get("p"), link}
		return m, true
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

// locate asks Teams where the meeting with m's code is. It enters the
// meeting's conversation without a call, which rings nobody, and leaves it.
func (b *Bridge) locate(ctx context.Context, m meetingAt) (meetingAt, error) {
	if m.thread != "" {
		return m, nil
	}
	b.umu.RLock()
	at, known := b.coded[m.code]
	b.umu.RUnlock()
	if known {
		return at, nil
	}
	l := b.newLine("")
	if err := b.lines.wait(ctx); err != nil {
		return m, err
	}
	if err := l.open(); err != nil {
		return m, err
	}
	defer l.close()
	req := l.conversationRequest()
	req["suppressDialout"] = true
	var a struct {
		conversationAnswer
		Tenant string `json:"tenantId"`
		Info   struct {
			Tenant    string `json:"tenantId"`
			Organizer string `json:"organizerId"`
		} `json:"meetingInfo"`
		Active struct {
			Chat struct {
				Thread  string `json:"threadId"`
				Message string `json:"messageId"`
			} `json:"groupChat"`
		} `json:"activeModalities"`
	}
	err := l.post(ctx, "localizar reunião", "POST", callService, obj{
		"conversationRequest": req, "participants": obj{"from": l.from}, "groupChat": nil, "meetingInfo": nil, "meetingData": m.code.data(),
		"meetingPreferences": obj{"shouldResurrect": "resurrect"}, "endpointState": endpointState(2, true)}, &a)
	if err != nil {
		return m, err
	}
	l.joined(a.conversationAnswer)
	defer l.hangup(context.WithoutCancel(ctx), false)
	at = meetingAt{a.Active.Chat.Thread, a.Active.Chat.Message, a.Info.Tenant, a.Info.Organizer, m.code}
	if at.tenant == "" {
		at.tenant = a.Tenant
	}
	if at.message == "" {
		at.message = "0"
	}
	if at.thread == "" || at.tenant == "" || at.organizer == "" {
		return m, errors.New("teams: reunião não encontrada pelo código")
	}
	b.umu.Lock()
	b.coded[m.code] = at
	b.umu.Unlock()
	return at, nil
}

// openMeeting opens the meeting link leads to: here when it is of a
// conversation of the viewer's and they chose so, else on Teams web.
func (b *Bridge) openMeeting(link string) {
	web := func() { b.OpenCall(link) }
	at, _ := meetingOf(link)
	if at.code.number != "" {
		if !b.MeetingsHere() || b.StartCall == nil || !b.remote.write {
			web()
			return
		}
		ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
		defer cancel()
		var err error
		if at, err = b.locate(ctx, at); err != nil {
			web()
			return
		}
	}
	ch, known := b.idOf(at.thread)
	if _, here := b.meeting(ch); known && here && b.StartCall != nil && b.callable(ch) {
		b.StartCall(ch, web)
		return
	}
	web()
}

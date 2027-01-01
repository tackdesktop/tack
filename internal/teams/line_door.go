package teams

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// A meeting may keep people in its lobby until somebody who runs it lets them in.
// Who does that may also mute the others and send them away; in a group's call
// anybody may. The call says who runs it, and where to ask.

// door is what the call last said of its door, and what the viewer was told.
type door struct {
	knocks     []string // who waits outside, the first first, by MRI
	role       string   // the viewer's in a meeting: "organizer", "presenter", "attendee"
	organizers bool     // only those let people in
	asked      map[string]doorAsk
	shown      []string // who the viewer was told asks to come in
	outside    int
}

// doorAsk is somebody the viewer let in or sent away, until the call shows it.
type doorAsk struct {
	in   bool
	done chan error
}

// doorWait is how long the call may take to show it; a var for tests.
var doorWait = 10 * time.Second

var errDoor = errors.New("teams: a chamada não deixou")

// meetingRules is what a meeting says of who lets people in.
type meetingRules struct {
	Can struct {
		Admit string `json:"usersCanAdmitFromLobby"`
	} `json:"meetingCapability"`
}

func (l *line) rules(m *meetingRules) {
	if m == nil || m.Can.Admit == "" {
		return
	}
	l.mu.Lock()
	l.door.organizers = m.Can.Admit == "OrganizerAndCoOrganizersOnly"
	l.mu.Unlock()
}

// opened takes the addresses a change of the call brings: who becomes a presenter
// gets the door's then.
func (l *line) opened(links map[string]any) {
	l.mu.Lock()
	for _, name := range []string{"admit", "removeParticipant", "mute", "unmute"} {
		if u := linkOf(links[name]); u != "" {
			l.links[name] = u
		}
	}
	l.mu.Unlock()
}

// standing takes the viewer's place in the meeting. mu is held.
func (l *line) standing(role string, roles []string) {
	switch {
	case slices.Contains(roles, "attendee"):
		l.door.role = "attendee"
	case role != "":
		l.door.role = strings.ToLower(role)
	case len(roles) > 0: // no longer one
		l.door.role = strings.ToLower(roles[0])
	}
}

// at takes where somebody is now: outside, in the call, or gone. mu is held.
func (l *line) at(mri string, outside, in bool) {
	d := &l.door
	a, asked := d.asked[mri]
	if i := slices.Index(d.knocks, mri); outside && i < 0 {
		if asked && !a.in { // being turned away
			return
		}
		d.knocks = append(slices.Clone(d.knocks), mri)
	} else if !outside && i >= 0 {
		d.knocks = slices.Delete(slices.Clone(d.knocks), i, i+1)
	}
	switch {
	case !asked || outside, in && !a.in:
		return
	case a.in && !in:
		a.done <- errors.New("teams: a pessoa desistiu")
	default:
		a.done <- nil
	}
	delete(d.asked, mri)
}

// knocking tells the viewer who asks to come in, where they may answer.
func (l *line) knocking(leg *huddle.Leg) {
	l.telling.Lock() // in the order things happened
	defer l.telling.Unlock()
	l.mu.Lock()
	n := len(l.door.knocks)
	may := l.links["admit"] != "" && l.door.role != "attendee" && (!l.door.organizers || l.door.role == "organizer" || l.door.role == "coorganizer")
	role := l.door.role
	var who []string
	if may {
		for _, mri := range l.door.knocks {
			who = append(who, l.b.userID(mri))
		}
	}
	news := !slices.Equal(who, l.door.shown) || n != l.door.outside
	l.door.shown, l.door.outside = who, n
	l.mu.Unlock()
	if news {
		l.logf("%d pessoa(s) na sala de espera (você é %q, pode deixar entrar: %v)", n, role, may)
		leg.Knocking(who)
	}
}

// Doors implements huddle.DoorLine. In a call between two nobody does either.
func (l *line) Doors() (mute, remove bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.up || l.door.role == "attendee" || l.meet == nil && strings.HasPrefix(l.ch, "D") && len(l.people) < 2 {
		return false, false
	}
	return l.links["mute"] != "", l.links["removeParticipant"] != ""
}

// person is somebody of the call or outside it, as Teams writes them.
func (l *line) person(user string) (obj, bool) {
	l.mu.Lock()
	var mri string
	for m := range l.people {
		if l.b.userID(m) == user {
			mri = m
		}
	}
	for _, m := range l.door.knocks {
		if l.b.userID(m) == user {
			mri = m
		}
	}
	l.mu.Unlock()
	return obj{"id": mri, "displayName": l.b.nameOf(user)}, mri != ""
}

// Admit implements huddle.DoorLine.
func (l *line) Admit(ctx context.Context, user string) error {
	return l.doorOf(ctx, user, true, "deixar entrar", "admit", obj{
		"admitSuccess": l.callback("conversation", "admitParticipantSuccess"), "admitFailure": l.callback("conversation", "admitParticipantFailure")})
}

// Remove implements huddle.DoorLine.
func (l *line) Remove(ctx context.Context, user string) error {
	return l.doorOf(ctx, user, false, "remover da chamada", "removeParticipant",
		l.callbacks("conversation", "removeParticipantSuccess", "removeParticipantFailure"))
}

func (l *line) doorOf(ctx context.Context, user string, in bool, what, link string, links obj) (err error) {
	who, ok := l.person(user)
	at := l.link(link)
	if !ok || at == "" {
		return errDoor
	}
	mri := who["id"].(string)
	a := doorAsk{in: in, done: make(chan error, 1)}
	l.mu.Lock()
	if _, twice := l.door.asked[mri]; twice {
		l.mu.Unlock()
		return huddle.ErrAsked
	}
	if l.door.asked == nil {
		l.door.asked = map[string]doorAsk{}
	}
	l.door.asked[mri] = a
	i := -1
	if !in { // whom the viewer turns away asks no more
		if i = slices.Index(l.door.knocks, mri); i >= 0 {
			l.door.knocks = slices.Delete(slices.Clone(l.door.knocks), i, i+1)
		}
	}
	leg := l.side
	l.mu.Unlock()
	if i >= 0 && leg != nil {
		l.knocking(leg)
	}
	defer func() {
		l.mu.Lock()
		select {
		case err = <-a.done: // the call said what became of them while this gave up
		default:
		}
		if l.door.asked[mri] == a {
			delete(l.door.asked, mri)
		}
		_, here := l.people[mri] // somebody else let them in
		back := err != nil && i >= 0 && !here && !slices.Contains(l.door.knocks, mri)
		if back { // they are there still
			l.door.knocks = append(slices.Clone(l.door.knocks), mri)
		}
		l.mu.Unlock()
		if back && leg != nil {
			l.knocking(leg)
		}
	}()
	if err = l.post(ctx, what, "POST", at, obj{"participants": obj{"from": l.from, "to": []obj{who}}, "links": links,
		"debugContent": obj{"causeId": newToken()[:8]}}, nil); err != nil {
		return err
	}
	select {
	case err = <-a.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(doorWait):
		l.logf("%s: a chamada não mostrou", what)
		return errDoor
	}
}

// doorShut takes what Teams says of those it couldn't let in or send away.
func (l *line) doorShut(raw json.RawMessage) {
	who := whom(raw)
	l.mu.Lock()
	if len(who) == 0 { // it doesn't say
		who = slices.Collect(maps.Keys(l.door.asked))
	}
	n := 0
	for _, mri := range who {
		if a, ok := l.door.asked[mri]; ok {
			a.done <- errDoor
			delete(l.door.asked, mri)
			n++
		}
	}
	l.mu.Unlock()
	l.logf("a porta não atendeu: %d pessoa(s)", n)
}

// Mute implements huddle.DoorLine.
func (l *line) Mute(ctx context.Context, user string) error {
	who, ok := l.person(user)
	at := l.link("mute")
	if !ok || at == "" {
		return errDoor
	}
	return l.post(ctx, "silenciar alguém", "POST", at, obj{"from": l.from, "scope": "specified",
		"muteParticipants": []obj{{"id": who["id"]}}, "mediaTypes": []string{"audio"}}, nil)
}

// whom are the people an answer of the call is about, however it writes them: by
// their ids, with more about each, or each under their own.
func whom(raw json.RawMessage) []string {
	type one struct {
		ID string `json:"id"`
	}
	var a struct {
		Infos  []one           `json:"participantInfos"`
		People json.RawMessage `json:"participants"`
	}
	if json.Unmarshal(raw, &a) != nil {
		return nil
	}
	var ids []string
	for _, p := range a.Infos {
		ids = append(ids, p.ID)
	}
	var plain []string
	var each []one
	var by map[string]json.RawMessage
	switch {
	case json.Unmarshal(a.People, &plain) == nil:
		ids = append(ids, plain...)
	case json.Unmarshal(a.People, &each) == nil:
		for _, p := range each {
			ids = append(ids, p.ID)
		}
	case json.Unmarshal(a.People, &by) == nil:
		ids = slices.AppendSeq(ids, maps.Keys(by))
	}
	return ids
}

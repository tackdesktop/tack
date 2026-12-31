package teams

import (
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/some-du6e/clack/internal/emoji"
	"github.com/some-du6e/clack/internal/huddle"
)

// A raised hand is something a person publishes about themselves in a call, and
// it stays until taken back. A reaction is a message to everybody in the call.

// callEmoji names the reactions Teams takes in a call, each with Slack's name.
//
//go:embed callemoji.txt
var callEmoji string

type callNames struct{ slack, teams map[string]string }

var callReactions = sync.OnceValue(func() callNames {
	t := callNames{slack: map[string]string{"love": "heart"}, teams: map[string]string{}}
	for _, line := range strings.Split(callEmoji, "\n") {
		if key, name, ok := strings.Cut(line, " "); ok {
			t.slack[key] = name
			if _, dup := t.teams[name]; !dup {
				t.teams[name] = key
			}
		}
	}
	for _, e := range emoji.StandardList() {
		if key, ok := t.teams[e.Names[0]]; ok {
			for _, n := range e.Names[1:] {
				t.teams[n] = key
			}
		}
	}
	return t
})

func callReaction(name string) (string, bool) {
	name, _, _ = strings.Cut(name, "::")
	key, ok := callReactions().teams[name]
	return key, ok
}

// Carries implements huddle.HandLine: Teams says what a call takes with the
// addresses it gives for it.
func (l *line) Carries() (hand, reactions bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.up {
		return true, true
	}
	return l.links["publishState"] != "" && l.links["removeState"] != "", l.links["sendMessage"] != ""
}

// Reacts implements huddle.HandLine.
func (l *line) Reacts(name string) bool {
	_, ok := callReaction(name)
	return ok
}

// React implements huddle.HandLine.
func (l *line) React(name string) error {
	key, ok := callReaction(name)
	if !ok {
		return errors.New("teams: reação que a chamada não aceita")
	}
	return l.post(l.b.ctx, "reagir", "POST", l.link("sendMessage"), obj{"from": l.from, "messageContent": []obj{{
		"operationId": uuid(), "type": "Reaction", "scope": "all", "to": []obj{},
		"payload": obj{"values": []obj{{"id": uuid(), "name": key, "count": 1}}},
		"links":   l.callbacks("conversation", "sendMessageStatus"),
	}}}, nil)
}

// RaiseHand implements huddle.HandLine.
func (l *line) RaiseHand(up bool) error {
	l.raising.Lock() // up and down again are told in that order
	defer l.raising.Unlock()
	l.mu.Lock()
	id := l.hand.id
	l.hand.seq++
	seq := l.hand.seq
	l.mu.Unlock()
	if up == (id != "") {
		return nil
	}
	if !up {
		if err := l.post(l.b.ctx, "abaixar a mão", "POST", l.link("removeState"), obj{"from": l.from, "sequenceNumber": seq, "scope": "specified", "stateIds": []string{id}}, nil); err != nil && !gone(err) {
			return err
		}
		l.mu.Lock()
		l.hand.id, l.hand.seen = "", false
		l.mu.Unlock()
		return nil
	}
	type state struct {
		ID string `json:"stateId"`
	}
	var a struct {
		Is struct {
			state
			Results []state `json:"results"`
		} `json:"publishStateResponse"`
	}
	if err := l.post(l.b.ctx, "levantar a mão", "POST", l.link("publishState"), obj{"from": l.from,
		"publishedState": obj{"content": obj{}, "level": "user", "stateType": raisedHands, "sequenceNumber": seq}}, &a); err != nil {
		return err
	}
	if a.Is.ID == "" && len(a.Is.Results) > 0 {
		a.Is.ID = a.Is.Results[0].ID
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if a.Is.ID != "" {
		l.hand.id = a.Is.ID
	}
	if l.hand.id == "" { // it has to be known to come down again
		return errors.New("teams: a mão levantada veio sem número")
	}
	return nil
}

const raisedHands = "raiseHands"

type publishedState struct {
	Type string  `json:"stateType"`
	ID   string  `json:"stateId"`
	Rank flexInt `json:"typeRank"`
}

// handOf finds the raised hand in what a person publishes: a list, or the same by
// number.
func handOf(raw json.RawMessage) (publishedState, bool) {
	var all []publishedState
	if json.Unmarshal(raw, &all) != nil {
		var by map[string]publishedState
		_ = json.Unmarshal(raw, &by)
		for _, s := range by {
			all = append(all, s)
		}
	}
	i := slices.IndexFunc(all, func(s publishedState) bool { return strings.EqualFold(s.Type, raisedHands) })
	if i < 0 {
		return publishedState{}, false
	}
	return all[i], true
}

// ownHand takes what the call says of the viewer's hand, and reports somebody
// having lowered it.
func (l *line) ownHand(raw json.RawMessage) (lowered bool) {
	is, up := handOf(raw)
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case up && is.ID != "":
		l.hand.id, l.hand.seen = is.ID, true
	case !up && l.hand.seen: // not one the call hasn't heard of yet
		l.hand.id, l.hand.seen = "", false
		return true
	}
	return false
}

// message takes one sent to the call: a reaction is the only one for us.
func (l *line) message(leg *huddle.Leg, raw json.RawMessage) {
	type message struct {
		Type string `json:"type"`
		From struct {
			ID string `json:"id"`
		} `json:"from"`
		Payload json.RawMessage `json:"payload"`
	}
	var in struct {
		message
		All []message `json:"messageContent"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	if in.All == nil {
		in.All = []message{in.message}
	}
	for _, m := range in.All {
		var p struct {
			Values []struct {
				Name string `json:"name"`
			} `json:"values"`
		}
		if m.Type != "Reaction" || m.From.ID == l.b.tenant.Self || json.Unmarshal(m.Payload, &p) != nil {
			continue
		}
		for _, v := range p.Values {
			if name, ok := callReactions().slack[v.Name]; ok {
				leg.Reacted(l.b.userID(m.From.ID), name)
			}
		}
	}
}

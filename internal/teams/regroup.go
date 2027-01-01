package teams

import (
	"html"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// What others, or the viewer on another device, do to a group while the app is
// open: its name, who is in it, and the viewer being out of it. The events that
// say so in the conversation have all of it.

// regrouped has ch follow the events of raws after the message since.
func (b *Bridge) regrouped(ch, conv string, raws []rawMessage, since string) {
	if strings.HasPrefix(ch, "C") {
		if slices.ContainsFunc(raws, func(m rawMessage) bool { return m.ID > since && b.ofTheTeam(m) }) {
			b.relist()
		}
		return
	}
	if !strings.HasPrefix(ch, "G") {
		return
	}
	var evs []rawMessage
	for _, m := range raws {
		if kind := strings.TrimPrefix(m.MessageType, "ThreadActivity/"); m.ID > since && (kind == "AddMember" || kind == "DeleteMember" || kind == "TopicUpdate") {
			evs = append(evs, m)
		}
	}
	if len(evs) == 0 {
		return
	}
	slices.SortStableFunc(evs, func(x, y rawMessage) int { return strings.Compare(x.ID, y.ID) })
	b.umu.Lock()
	i := slices.IndexFunc(b.tenant.Chats, func(c Chat) bool { return c.ID == conv })
	if i < 0 {
		b.umu.Unlock()
		return
	}
	c := b.tenant.Chats[i]
	c.Members = slices.Clone(c.Members)
	out := false
	var came []string
	for _, m := range evs {
		if strings.HasSuffix(m.MessageType, "TopicUpdate") {
			if v := value.FindStringSubmatch(m.Content); v != nil {
				c.Topic = strings.TrimSpace(html.UnescapeString(v[1]))
			}
			continue
		}
		for _, t := range target.FindAllStringSubmatch(m.Content, -1) {
			who := strings.TrimSpace(t[1])
			c.Members = slices.DeleteFunc(c.Members, func(x string) bool { return x == who })
			if strings.HasSuffix(m.MessageType, "AddMember") {
				c.Members, came = append(c.Members, who), append(came, who)
			}
			if who == b.tenant.Self {
				out = strings.HasSuffix(m.MessageType, "DeleteMember")
			}
		}
	}
	c.Open, c.Left = !out, out            // for the next start
	chats := slices.Clone(b.tenant.Chats) // others are going through this one
	chats[i] = c
	b.tenant.Chats = chats
	b.umu.Unlock()
	b.forgetRolls()
	if out {
		b.out(ch)
		return
	}
	b.introduce(came)
	g := b.conversation(c)
	b.sess.World.GroupIs(ch, g.Name, c.Topic != "", g.Members)
}

// out has the viewer not be in group ch any more.
func (b *Bridge) out(ch string) {
	b.regroup(ch, nil, demo.SelfID)
	b.sess.World.Left(ch)
}

// teamEvents are those of a channel after which the team's list is another.
var teamEvents = map[string]bool{"SpaceThreadChannelAdded": true, "SpaceThreadChannelDeleted": true, "SpaceThreadChannelRenamed": true, "SpaceTopicUpdated": true,
	"TopicTopicUpdated": true, "TopicDescriptionUpdated": true, "TopicDeleted": true, "ThreadArchivalUpdate": true}

func (b *Bridge) ofTheTeam(m rawMessage) bool {
	switch kind := strings.TrimPrefix(m.MessageType, "ThreadActivity/"); kind {
	case "AddMember", "DeleteMember", "RoleUpdate": // the viewer, in or out of it, or with other rights
		return strings.Contains(m.Content, b.tenant.Self)
	default:
		return teamEvents[kind]
	}
}

var relistSoon = 2 * time.Second // several channels may change together, and Teams' list takes a moment

// relist reads the teams' channels again.
func (b *Bridge) relist() {
	l := b.live
	l.mu.Lock()
	on := l.relisting
	l.relisting = true
	l.mu.Unlock()
	if on {
		return
	}
	go func() {
		ok := sleep(b.ctx, relistSoon)
		l.mu.Lock()
		l.relisting = false // what comes from here on isn't in what is read now
		l.mu.Unlock()
		if ok {
			b.refreshChannels(b.ctx)
		}
	}()
}

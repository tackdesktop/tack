package teams

import (
	"context"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
)

// Groups. A team's tag is Slack's user group: a name for several people that
// a message can call. Teams keeps tags by team, and only that team's channels
// can call one.

// Tag is a team's tag.
type Tag struct {
	ID, Name string
	Mine     bool     // the viewer is in it
	Members  []string // MRIs
}

type rawTag struct {
	ID      string   `json:"tagId"`
	Name    string   `json:"tagName"`
	Mine    bool     `json:"currentMemberIsPartOfTag"`
	Count   int      `json:"memberCount"`
	Members []string `json:"memberIds"` // the first few
}

const tagPages = 10

func (r *Remote) tags(ctx context.Context, team string) ([]Tag, error) {
	base := r.csa + "/api/v1/teams/" + url.PathEscape(team)
	var out []Tag
	for next, n := "", 0; n < tagPages; n++ {
		var page struct {
			Cards []rawTag `json:"tagCards"`
			Next  string   `json:"continuationToken"`
		}
		if err := r.ask(ctx, paged("grupos", base+"/tagCards?tagType=team", next), &page); err != nil {
			return nil, err
		}
		for _, c := range page.Cards {
			if c.ID == "" || strings.TrimSpace(c.Name) == "" {
				continue
			}
			t := Tag{ID: c.ID, Name: strings.TrimSpace(c.Name), Mine: c.Mine, Members: c.Members}
			if c.Count > len(c.Members) {
				if all, err := r.tagMembers(ctx, base, c.ID); err == nil {
					t.Members = all
				} else {
					log.Printf("teams: %v", err) // the first few still show
				}
			}
			out = append(out, t)
		}
		if next = page.Next; next == "" {
			break
		}
	}
	return out, nil
}

func (r *Remote) tagMembers(ctx context.Context, base, tag string) ([]string, error) {
	var out []string
	for next, n := "", 0; n < tagPages; n++ {
		var page struct {
			Members []struct {
				ID string `json:"memberId"`
			} `json:"members"`
			Next string `json:"continuationToken"`
		}
		if err := r.ask(ctx, paged("pessoas do grupo", base+"/tags/"+url.PathEscape(tag)+"/members", next), &page); err != nil {
			return nil, err
		}
		for _, m := range page.Members {
			out = append(out, m.ID)
		}
		if next = page.Next; next == "" {
			break
		}
	}
	return out, nil
}

func paged(what, target, next string) request {
	q := request{what: what, method: "GET", aud: audCSA, url: target}
	if next != "" {
		q.headers = obj{"x-ms-continuation": next}
	}
	return q
}

// Tags reads every team's tags and brings the workspace's groups up to date.
// A team whose tags don't come keeps the ones it had.
func (b *Bridge) Tags(ctx context.Context) {
	b.umu.RLock()
	teams := slices.Clone(b.tenant.Teams)
	b.umu.RUnlock()
	got := make([][]Tag, len(teams))
	ok := make([]bool, len(teams))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 3)
	for i, t := range teams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			tags, err := b.remote.tags(ctx, t.ID)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("teams: %v", err)
				}
				return
			}
			got[i], ok[i] = tags, true
		}()
	}
	wg.Wait()
	var people []string
	n := 0
	b.umu.Lock()
	for i, t := range teams {
		if j := slices.IndexFunc(b.tenant.Teams, func(x Team) bool { return x.ID == t.ID }); ok[i] && j >= 0 {
			b.tenant.Teams[j].Tags = got[i]
		}
		n += len(got[i])
		for _, g := range got[i] {
			people = append(people, g.Members...)
		}
	}
	b.umu.Unlock()
	log.Printf("teams: %d grupos", n)
	b.introduce(people)
	b.sess.World.SetUsergroups(b.groups())
}

func tagID(team, tag string) string { return slackID("S", team+"/"+tag) }

// groups are the tags as Slack's user groups. Two teams may have a tag with
// one name: the handle then says whose it is.
func (b *Bridge) groups() []fakeslack.UsergroupFixture {
	b.umu.RLock()
	defer b.umu.RUnlock()
	times := map[string]int{}
	for _, t := range b.tenant.Teams {
		for _, g := range t.Tags {
			times[slug(g.Name)]++
		}
	}
	out := []fakeslack.UsergroupFixture{} // not nil: that stands for the made-up ones
	for _, t := range b.tenant.Teams {
		for _, g := range t.Tags {
			handle := slug(g.Name)
			if handle == "" {
				continue
			}
			if times[handle] > 1 {
				handle += "-" + slug(t.Name)
			}
			members := b.userIDs(g.Members)
			if g.Mine && !slices.Contains(members, demo.SelfID) {
				members = append(members, demo.SelfID)
			}
			out = append(out, fakeslack.UsergroupFixture{Members: members,
				Group: slack.Usergroup{ID: tagID(t.ID, g.ID), Handle: handle, Name: g.Name, Description: "Tag do time " + t.Name, TeamID: demo.TeamID, UserCount: len(members)}})
		}
	}
	return out
}

// ---- mentions of more than one person ----

// The kinds of mention Teams has besides a person's.
const (
	kindTag, kindChannel, kindTeam, kindEveryone = "tag", "channel", "team", "everyone"
)

// whoIn is who a mention written in ch calls: Slack's id of a person, a group
// or a channel, or "!here", "!channel" and "!everyone".
func (b *Bridge) whoIn(ch string) func(string) (person, bool) {
	return func(id string) (person, bool) {
		switch {
		case id == "":
		case id[0] == '!':
			return b.everybody(ch, id[1:])
		case id[0] == 'S':
			return b.tagIn(ch, id)
		case id[0] == 'C' || id[0] == 'G' || id[0] == 'D':
			c, _, ok := b.channel(id)
			link := b.LinkOut("https://" + b.tenant.Domain + ".slack.com/archives/" + id)
			if !ok || strings.Contains(link, ".slack.com/") {
				return person{Name: c.Name}, false
			}
			return person{Name: "#" + c.Name, URL: link}, true
		}
		return b.who(id)
	}
}

// everybody is @here, @channel and @everyone. Teams has no @here: it calls
// the channel, or the whole chat. In a one-to-one there is nobody else.
func (b *Bridge) everybody(ch, which string) (person, bool) {
	conv, ok := b.convOf(ch)
	c, t, channel := b.channel(ch)
	switch {
	case !ok || which == "":
	case channel && which == "everyone" && strings.HasPrefix(t.ID, "19:"):
		return person{MRI: t.ID, Name: t.Name, Kind: kindTeam}, true
	case channel:
		return person{MRI: conv, Name: c.Name, Kind: kindChannel}, true
	case strings.HasPrefix(ch, "G"):
		return person{MRI: conv, Name: "Everyone", Kind: kindEveryone}, true
	}
	return person{}, false
}

// tagIn is a group as ch can call it. Outside its team's channels Teams
// doesn't know the tag: the people of it who are there are called instead.
func (b *Bridge) tagIn(ch, id string) (person, bool) {
	_, here, _ := b.channel(ch)
	b.umu.RLock()
	defer b.umu.RUnlock()
	for _, t := range b.tenant.Teams {
		for _, g := range t.Tags {
			if tagID(t.ID, g.ID) != id {
				continue
			}
			if t.ID == here.ID {
				return person{MRI: g.ID, Name: g.Name, Kind: kindTag}, true
			}
			p := person{Name: "@" + g.Name}
			for _, m := range g.Members {
				u := b.userID(m)
				if known, ok := b.users[u]; ok && m != b.tenant.Self && slices.Contains(b.members[ch], u) {
					p.Each = append(p.Each, person{MRI: m, Name: known.Name})
				}
			}
			return p, len(p.Each) > 0
		}
	}
	return person{}, false
}

var linkedConv = regexp.MustCompile(`/conversations/([^/;?]+)`)

// calls is a mention that isn't a person's as the client shows it, in a
// message of conversation conv: a group's id, a channel's, or "!channel".
func (b *Bridge) calls(m Mention, conv string) string {
	switch m.MentionType {
	case kindEveryone, kindTeam:
		return "!everyone"
	case kindChannel:
		if m.MRI == conv {
			return "!channel"
		}
		if id, ok := b.idOf(m.MRI); ok {
			return id
		}
	case kindTag:
		b.umu.RLock()
		defer b.umu.RUnlock()
		for _, t := range b.tenant.Teams {
			for _, g := range t.Tags {
				if g.ID == m.MRI {
					return tagID(t.ID, g.ID)
				}
			}
		}
	}
	return ""
}

func convIn(link string) string {
	m := linkedConv.FindStringSubmatch(link)
	if m == nil {
		return ""
	}
	if s, err := url.PathUnescape(m[1]); err == nil {
		return s
	}
	return m[1]
}

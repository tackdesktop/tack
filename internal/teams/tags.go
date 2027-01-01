package teams

import (
	"context"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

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
	About    string   `json:",omitempty"`
	Version  string   `json:",omitempty"` // what a change of it has to name
	Mine     bool     // the viewer is in it
	Members  []string // MRIs
	partial  bool     // there are more of them
	ended    time.Time
}

type rawTag struct {
	ID      string   `json:"tagId"`
	Name    string   `json:"tagName"`
	Mine    bool     `json:"currentMemberIsPartOfTag"`
	Count   int      `json:"memberCount"`
	Members []string `json:"memberIds"` // the first few
	About   string   `json:"tagDescription"`
	Version version  `json:"version"`
}

// version is a number or a text, as the service likes.
type version string

func (v *version) UnmarshalJSON(raw []byte) error {
	*v = version(strings.Trim(string(raw), `"`))
	if *v == "null" {
		*v = ""
	}
	return nil
}

func (c rawTag) tag() Tag {
	return Tag{ID: c.ID, Name: strings.TrimSpace(c.Name), About: strings.TrimSpace(c.About), Version: string(c.Version), Mine: c.Mine, Members: c.Members,
		partial: c.Count > len(c.Members)}
}

const tagPages = 10

func (r *Remote) tags(ctx context.Context, team string) ([]Tag, error) {
	out, err := r.tagCards(ctx, team)
	for i := range out {
		if err := r.fill(ctx, team, &out[i]); err != nil {
			log.Printf("teams: %v", err) // the first few still show
		}
	}
	return out, err
}

// fill has everybody in a tag that came with the first few.
func (r *Remote) fill(ctx context.Context, team string, t *Tag) error {
	if !t.partial {
		return nil
	}
	all, err := r.tagMembers(ctx, r.tagsOf(team), t.ID)
	if err == nil {
		t.Members, t.partial = all, false
	}
	return err
}

// tagCards are a team's tags with the first few people of each: a large team has too many
// to ask for everybody when it is about one.
func (r *Remote) tagCards(ctx context.Context, team string) ([]Tag, error) {
	base := r.tagsOf(team)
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
			t := c.tag()
			if t.ID == "" || t.Name == "" {
				continue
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
	var wg sync.WaitGroup
	slots := make(chan struct{}, 3)
	for i, t := range teams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			before := b.tagChanges(t.ID)
			tags, err := b.remote.tags(ctx, t.ID)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("teams: %v", err)
				}
				return
			}
			got[i] = tags
			b.putTags(t.ID, tags, before)
		}()
	}
	wg.Wait()
	var people []string
	n := 0
	for _, tags := range got {
		n += len(tags)
		for _, g := range tags {
			people = append(people, g.Members...)
		}
	}
	log.Printf("teams: %d grupos", n)
	b.introduce(people)
	b.tellGroups()
	b.readTagRules(ctx)
}

// handleOf is a tag's name as a handle. One with none of our letters is its own.
func handleOf(t Tag) string {
	if s := slug(t.Name); s != "" {
		return s
	}
	return strings.ToLower(strings.Join(strings.Fields(t.Name), "-"))
}

func tagID(team, tag string) string { return slackID("S", team+"/"+tag) }

// groups are the tags as Slack's user groups. Two teams may have a tag with
// one name: the handle then says whose it is.
func (b *Bridge) groups() []fakeslack.UsergroupFixture {
	byID := map[string][2]string{}
	defer func() {
		b.tagging.mu.Lock()
		b.tagging.byID = byID
		b.tagging.mu.Unlock()
	}()
	b.tagging.mu.Lock()
	ended := map[string][]Tag{}
	for team, tags := range b.tagging.ended {
		ended[team] = slices.Clone(tags)
	}
	b.tagging.mu.Unlock()
	b.umu.RLock()
	defer b.umu.RUnlock()
	times := map[string]int{}
	for _, t := range b.tenant.Teams {
		for _, g := range t.Tags {
			times[handleOf(g)]++
		}
	}
	out := []fakeslack.UsergroupFixture{} // not nil: that stands for the made-up ones
	for _, t := range b.tenant.Teams {
		for _, g := range slices.Concat(t.Tags, slices.DeleteFunc(ended[t.ID], func(g Tag) bool {
			return slices.ContainsFunc(t.Tags, sameTag(g.ID)) // it is back, and the list of those that ended is late
		})) {
			handle := handleOf(g)
			if n := times[handle]; n > 1 || n > 0 && !g.ended.IsZero() { // one that was deactivated leaves its name to the others
				handle += "-" + slug(t.Name)
			}
			members := b.userIDs(g.Members)
			if g.Mine && !slices.Contains(members, demo.SelfID) {
				members = append(members, demo.SelfID)
			}
			id, gone := tagID(t.ID, g.ID), int64(0)
			if !g.ended.IsZero() {
				gone = g.ended.Unix()
			}
			byID[id] = [2]string{t.ID, g.ID}
			out = append(out, fakeslack.UsergroupFixture{Members: members,
				Group: slack.Usergroup{ID: id, Handle: handle, Name: g.Name, Description: g.About, TeamID: demo.TeamID, UserCount: len(members), DateDelete: gone}})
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

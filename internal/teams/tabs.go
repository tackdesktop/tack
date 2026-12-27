package teams

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/some-du6e/clack/internal/demo"
)

// A channel's tabs (Planner, a site, a notebook) show as Slack's bookmarks.

type rawTab struct {
	ID         string                     `json:"id"`
	Name       string                     `json:"name"`
	Definition string                     `json:"definitionId"`
	Order      json.RawMessage            `json:"order"` // a number, or one in a string
	Settings   map[string]json.RawMessage `json:"settings"`
}

const tabWiki = "com.microsoft.teamspace.tab.wiki" // gone from Teams, still listed

func tabsOf(raw []rawTab) []Tab {
	order := func(t rawTab) int {
		n, err := strconv.Atoi(strings.Trim(string(t.Order), `" `))
		if err != nil {
			return 1 << 30
		}
		return n
	}
	raw = slices.DeleteFunc(slices.Clone(raw), func(t rawTab) bool {
		return t.ID == "" || strings.TrimSpace(t.Name) == "" || t.Definition == tabWiki
	})
	slices.SortStableFunc(raw, func(x, y rawTab) int { return order(x) - order(y) })
	var out []Tab
	for _, t := range raw {
		tab := Tab{ID: t.ID, Name: t.Name}
		if name, err := url.PathUnescape(t.Name); err == nil && strings.ToValidUTF8(name, "") == name {
			tab.Name = name
		}
		for _, k := range []string{"websiteUrl", "componentUrl", "url"} {
			var s string
			_ = json.Unmarshal(t.Settings[k], &s)
			// one with a {placeholder} is for Teams to fill in
			if u, err := url.Parse(strings.TrimSpace(s)); err == nil && u.Scheme == "https" && u.Host != "" && !strings.Contains(s, "{") {
				tab.Link = u.String()
				break
			}
		}
		out = append(out, tab)
	}
	return out
}

// tabMarks is a channel's bookmarks: what only Teams shows opens there.
// Callers hold umu.
func (b *Bridge) tabMarks(c channelInfo) []demo.Bookmark {
	var out []demo.Bookmark
	for _, t := range c.Tabs {
		link := t.Link
		if link == "" && c.team < len(b.tenant.Teams) {
			link = "https://teams.microsoft.com/l/channel/" + url.PathEscape(c.ID) + "/" + url.PathEscape("tab::"+t.ID)
			q := url.Values{"groupId": {b.tenant.Teams[c.team].Group}}
			if b.remote != nil && b.remote.me.Tenant != "" {
				q.Set("tenantId", b.remote.me.Tenant)
			}
			link += "?" + q.Encode()
		}
		if link != "" {
			out = append(out, demo.Bookmark{Title: t.Name, Link: link})
		}
	}
	return out
}

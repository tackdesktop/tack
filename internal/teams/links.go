package teams

import (
	"net/url"
	"regexp"
	"strings"
)

// Links. Inside the app a message has a Slack address, which means nothing
// to anybody else: what the viewer copies is Teams' own, and Teams' own
// open here.

var ownLink = regexp.MustCompile(`^/archives/([CDG][A-Z0-9]+)(?:/p([0-9]{10})([0-9]{6}))?/?$`)

var ownID = regexp.MustCompile(`^[CDGU][A-Z0-9]{8,}$`)

// LinkOut is an address of this app's as Teams has it, or one of its ids; any
// other text is itself.
func (b *Bridge) LinkOut(s string) string {
	if ownID.MatchString(s) && b.remote != nil {
		if who, ok := b.person(s); ok && who.MRI != "" {
			return strings.TrimPrefix(who.MRI, "8:orgid:")
		}
		if conv, ok := b.convOf(s); ok && !strings.HasPrefix(conv, "new:") {
			return conv
		}
		return s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host != b.tenant.Domain+".slack.com" || b.remote == nil {
		return s
	}
	if id, ok := strings.CutPrefix(u.Path, "/team/"); ok {
		if who, _ := b.person(id); who.Email != "" {
			return "https://teams.microsoft.com/l/chat/0/0?" + url.Values{"users": {who.Email}}.Encode()
		}
		return s
	}
	m := ownLink.FindStringSubmatch(u.Path)
	if m == nil {
		return s
	}
	conv, ok := b.convOf(m[1])
	if !ok || conv == notesID || strings.HasPrefix(conv, "new:") {
		return s
	}
	const at = "https://teams.microsoft.com/l/"
	c, t, channel := b.channel(m[1])
	q := url.Values{}
	if channel {
		q.Set("groupId", t.Group)
		q.Set("tenantId", b.remote.me.Tenant)
	}
	if m[2] == "" {
		if !channel {
			return at + "chat/" + url.PathEscape(conv) + "/conversations"
		}
		return at + "channel/" + url.PathEscape(conv) + "/" + url.PathEscape(c.Name) + "?" + q.Encode()
	}
	id := teamsID(m[2] + "." + m[3])
	if channel {
		root := id
		if ts := u.Query().Get("thread_ts"); ts != "" {
			root = teamsID(ts)
		} else if msg, ok := b.sess.World.Message(m[1], m[2]+"."+m[3]); ok && msg.ThreadTS != "" {
			root = teamsID(msg.ThreadTS)
		}
		q.Set("parentMessageId", root)
		q.Set("teamName", t.Name)
		q.Set("channelName", c.Name)
		q.Set("createdTime", id)
	} else {
		q.Set("context", `{"contextType":"chat"}`)
	}
	return at + "message/" + url.PathEscape(conv) + "/" + id + "?" + q.Encode()
}

// LinkApp is an address of this app's that opens here from anywhere: the same
// conversation and message by Teams' ids, so it works in anybody's Tack, and
// no name of a team or a channel.
func (b *Bridge) LinkApp(s string) string {
	out := b.LinkOut(s)
	u, err := url.Parse(out)
	if err != nil || out == s || strings.HasPrefix(u.Path, "/l/chat/0/") { // a person's has no conversation to open
		return ""
	}
	q := ""
	if root := u.Query().Get("parentMessageId"); root != "" {
		q = "?parentMessageId=" + root
	}
	p := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/l/"), "/")
	n := 2
	if p[0] == "message" {
		n = 3
	}
	return appLink + strings.Join(p[:min(n, len(p))], "/") + q
}

const appLink = "tack://teams/l/"

// linkHost serves Teams' links.
func linkHost(h string) bool {
	return h == "teams.microsoft.com" || h == "teams.cloud.microsoft"
}

// LinkIn is one of Teams' addresses as this app has it, when it leads to a
// conversation known here. A meeting's opens in the app's own window, and
// handled says so.
func (b *Bridge) LinkIn(s string) (own string, handled bool) {
	if rest, ok := strings.CutPrefix(s, appLink); ok { // only a conversation: a page can't start a call
		web := "https://teams.microsoft.com/l/" + rest
		if joinLink(web) {
			return s, false
		}
		if own, _ := b.LinkIn(web); own != web {
			return own, false
		}
		return s, false
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || !linkHost(u.Host) || b.remote == nil {
		return s, false
	}
	if joinLink(s) {
		if b.OpenCall == nil {
			return s, false
		}
		go b.openMeeting(s)
		return s, true
	}
	p := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if len(p) < 3 || p[0] != "l" {
		return s, false
	}
	if len(p) > 3 {
		if tab, _ := url.PathUnescape(p[3]); strings.HasPrefix(tab, "tab::") { // an app only Teams shows
			return s, false
		}
	}
	conv, err := url.PathUnescape(p[2])
	ch, ok := b.idOf(conv)
	if err != nil || !ok {
		return s, false
	}
	out := "https://" + b.tenant.Domain + ".slack.com/archives/" + ch
	switch {
	case p[1] == "chat", p[1] == "channel":
		return out, false
	case p[1] != "message" || len(p) < 4:
		return s, false
	}
	ts, err := slackTS(p[3])
	if err != nil {
		return out, false
	}
	out += "/p" + strings.Replace(ts, ".", "", 1)
	if root := u.Query().Get("parentMessageId"); root != "" && root != p[3] && strings.HasPrefix(ch, "C") {
		if rts, err := slackTS(root); err == nil {
			out += "?thread_ts=" + rts + "&cid=" + ch
		}
	}
	return out, false
}

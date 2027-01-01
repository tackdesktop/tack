package teams

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
	"maps"
)

// Teams' channels as Slack's: a team is a section of the sidebar, a channel
// the viewer hides in Teams is one they aren't in here, and joining or
// leaving it shows or hides it there too. Creating, renaming, describing and
// deleting follow what the team lets the viewer do.

var _ demo.Channels = (*Bridge)(nil)

const audTemplates = "https://templates.teams.microsoft.com"

// channelInfo is a channel as the bridge last saw it (Bridge.umu).
type channelInfo struct {
	Channel
	team int // in tenant.Teams
}

// teamsOf reads the teams and channels the aggregator lists.
func teamsOf(raw []rawTeam) []Team {
	var out []Team
	for _, tm := range raw {
		if tm.IsArchived || tm.IsDeleted {
			continue
		}
		owner := tm.Role == 2
		team := Team{ID: tm.ID, Name: tm.DisplayName, Group: tm.Site.Group}
		if !tm.OnlyChannel {
			s := tm.Settings
			team.Rights = Rights{Add: owner || s.Create, AddPrivate: owner || s.Private, Edit: owner || s.Update, Delete: owner || s.Delete, People: owner}
		}
		for _, c := range tm.Channels {
			if c.IsArchived || c.IsDeleted {
				continue
			}
			ch := Channel{ID: c.ID, Created: int64(c.Created), Name: c.DisplayName, Description: c.Description, Members: []string{}, Substrate: c.Substrate,
				General: c.IsGeneral || c.ID == tm.ID,
				Private: strings.EqualFold(c.Membership, "private") || c.ChannelType == 1, Shared: strings.EqualFold(c.Membership, "shared")}
			ch.Hidden = !ch.General && c.IsFavorite != nil && !*c.IsFavorite || ch.General && tm.GeneralOn != nil && !*tm.GeneralOn
			ch.Notify, ch.Replies = notifyLevel(c.Notify, c.Followed)
			ch.Tabs, ch.Role = tabsOf(c.Tabs), c.Role
			if ch.Name == "" {
				ch.Name = "Geral"
			}
			team.Channels = append(team.Channels, ch)
		}
		if len(team.Channels) > 0 {
			out = append(out, team)
		}
	}
	return out
}

// channelNames gives every channel a name of its own: the ones shown first,
// with the team's in front of those that several teams have.
func channelNames(teams []Team) map[string]string {
	seen := map[string]int{}
	for _, t := range teams {
		for _, c := range t.Channels {
			if !c.Hidden {
				seen[slug(c.Name)]++
			}
		}
	}
	out, taken := map[string]string{}, map[string]bool{}
	for _, hidden := range []bool{false, true} {
		for _, t := range teams {
			for _, c := range t.Channels {
				if c.Hidden != hidden {
					continue
				}
				name := slug(c.Name)
				if seen[name] > 1 || taken[name] { // every team has a General
					name = slug(t.Name) + "-" + name
				}
				out[c.ID], taken[name] = name, true
			}
		}
	}
	return out
}

// sectionOf is the sidebar section of the team at i.
func (b *Bridge) sectionOf(i int) string {
	t := b.tenant.Teams[i]
	for _, before := range b.tenant.Teams[:i] {
		if before.Name == t.Name { // two teams may have one name
			return slackID("L", t.ID)
		}
	}
	return slackID("L", t.Name)
}

func (b *Bridge) channelConv(t Team, c Channel, name string, members []string) slack.Conversation {
	return slack.Conversation{ID: slackID("C", c.ID), Name: name, IsChannel: true, IsMember: !c.Hidden, IsPrivate: c.Private,
		Members: members, NumMembers: len(members), ContextTeamID: demo.TeamID, Created: c.Created,
		Topic: &slack.Purpose{Value: c.Description}, Purpose: &slack.Purpose{Value: t.Name + " / " + c.Name}}
}

func (b *Bridge) channel(ch string) (channelInfo, Team, bool) {
	b.umu.RLock()
	defer b.umu.RUnlock()
	c, ok := b.chans[ch]
	if !ok {
		return c, Team{}, false
	}
	return c, b.tenant.Teams[c.team], true
}

func (b *Bridge) setChannel(ch string, change func(*channelInfo)) {
	b.umu.Lock()
	defer b.umu.Unlock()
	c := b.chans[ch]
	change(&c)
	b.chans[ch] = c
}

// hiddenChannel reports whether ch is one the viewer isn't in.
func (b *Bridge) hiddenChannel(ch string) bool {
	c, _, ok := b.channel(ch)
	return ok && c.Hidden
}

// Places are the teams where the viewer may make a channel.
func (b *Bridge) Places() []demo.Place {
	b.umu.RLock()
	defer b.umu.RUnlock()
	var out []demo.Place
	for i, t := range b.tenant.Teams {
		if t.Rights.Add || t.Rights.AddPrivate {
			out = append(out, demo.Place{ID: b.sectionOf(i), Name: t.Name, Public: t.Rights.Add, Private: t.Rights.AddPrivate})
		}
	}
	return out
}

// May is what Teams lets the viewer do, by Slack's names.
func (b *Bridge) May(ch string) []string {
	out := []string{"CAN_AT_CHANNEL", "CAN_AT_EVERYONE"}
	if ch == "" {
		for _, p := range b.Places() {
			if p.Public {
				out = append(out, "CREATE_PUBLIC_CHANNEL")
			}
			if p.Private {
				out = append(out, "CREATE_PRIVATE_CHANNEL")
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	c, t, ok := b.channel(ch)
	if !ok {
		return out // a chat: its own rules
	}
	edit, remove := t.Rights.Edit && !c.General && (!c.Shared || c.Substrate != ""), t.Rights.Delete && !c.General && !c.Shared
	if c.Private && !c.Shared { // its owners run it, and the team's may only delete it
		own := b.runs(ch)
		if edit, remove = own, own || t.Rights.People; own {
			out = append(out, "INVITE_TO_CHANNEL", "ASSIGN_CHANNEL_MANAGER", "REMOVE_FROM_PRIVATE_CHANNEL")
		}
	}
	if edit {
		out = append(out, "SET_CHANNEL_TOPIC", "RENAME_CHANNEL")
	}
	if remove {
		out = append(out, "DELETE_CHANNEL")
	}
	return out
}

var (
	peoplePath   = regexp.MustCompile(`^/api/mt/[A-Za-z0-9/-]+/beta/teams/([^/]+)/bulkUpdateRoledMembers$`)
	teamPath     = regexp.MustCompile(`^/api/mt/[A-Za-z0-9/-]+/beta/teams/([^/]+)/channels(?:/([^/]+))?$`)
	fabricPath   = regexp.MustCompile(`^/fabric/[a-z0-9-]+/templates/api/teams/[0-9a-fA-F-]{36}/channels(/OID%3A[0-9a-fA-F-]{36}(@|%40)[0-9a-fA-F-]{36})?$`)
	showPath     = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/users/ME/conversations/([^/]+)/properties$`)
	threadConv   = regexp.MustCompile(`^19:[^/;]+@thread\.(tacv2|skype)$`)
	showsChannel = map[string]bool{"name=favorite": true, "name=favorite&requirePermanentJoinedState=true": true, "name=isGeneralChannelFavorite": true, "name=isfollowed": true, "name=" + channelLevel: true}
)

// allowedChannels is the rule for these writes, on a host already checked.
func allowedChannels(method string, u *url.URL) bool {
	isConv := func(s string) bool {
		c, err := url.PathUnescape(s)
		return err == nil && threadConv.MatchString(c)
	}
	if allowedPeople(method, u) {
		return true
	}
	path := u.EscapedPath()
	if m := peoplePath.FindStringSubmatch(path); m != nil {
		return method == "PUT" && u.RawQuery == "" && isConv(m[1])
	}
	if m := teamPath.FindStringSubmatch(path); m != nil {
		if u.RawQuery != "" || !isConv(m[1]) {
			return false
		}
		if m[2] == "" {
			return method == "POST"
		}
		return (method == "PATCH" || method == "DELETE") && isConv(m[2])
	}
	if m := fabricPath.FindStringSubmatch(path); m != nil {
		return u.RawQuery == "forceSync=false" && (m[1] == "" && method == "POST" || m[1] != "" && (method == "PATCH" || method == "DELETE"))
	}
	if m := showPath.FindStringSubmatch(path); m != nil {
		return method == "PUT" && isConv(m[1]) && showsChannel[u.RawQuery]
	}
	return false
}

var fabricRe = regexp.MustCompile(`^https://teams\.(?:cloud\.microsoft|microsoft\.com)(/fabric/[a-z0-9-]+)(?:/|$)`)

func (r *Remote) setFabric(gtms map[string]any) {
	r.fabric = "https://teams.cloud.microsoft/fabric/amer"
	for _, v := range gtms {
		s, _ := v.(string)
		if m := fabricRe.FindStringSubmatch(s); m != nil {
			r.fabric = "https://teams.cloud.microsoft" + m[1]
		}
	}
}

// manage makes a request to the service that manages teams, and has its
// answer. A refusal may come as a success with only a code in it.
func (r *Remote) manage(ctx context.Context, what, method, aud, target string, body any) (json.RawMessage, error) {
	var raw json.RawMessage
	h := obj{"x-ms-client-type": "web", "x-ms-client-version": "1415/1.0.0.2018090100"}
	if aud == audTemplates {
		h["X-AnchorMailbox"] = "OID:" + r.me.OID + "@" + r.me.Tenant
	}
	if err := r.ask(ctx, request{what: what, method: method, aud: aud, url: target, body: body, headers: h}, &raw); err != nil {
		return raw, err
	}
	var res struct {
		ErrorCode string `json:"errorCode"`
	}
	if json.Unmarshal(raw, &res) == nil && res.ErrorCode != "" {
		return raw, teamsNo{what, res.ErrorCode}
	}
	return raw, nil
}

// TeamOf is the team ch is in, whether people added to it join the whole team,
// and whether the viewer may add them. A private channel has people of its
// own, out of the team's; who is in one shared with other teams only Teams
// changes. It never waits for Teams.
func (b *Bridge) TeamOf(ch string) (team string, whole, may bool) {
	c, t, ok := b.channel(ch)
	switch {
	case !ok:
		return "", false, true // a chat
	case c.Shared:
		return t.Name, false, false
	case c.Private:
		return t.Name, false, c.Role == roleOwner && b.remote != nil
	}
	return t.Name, true, t.Rights.People && t.Group != "" && b.remote != nil
}

const (
	addMost      = 25 // people in one request
	teamMember   = 0  // the role; owners are made in Teams
	alreadyThere = "UserAlreadyExists"
)

// addToTeam makes people members of ch's team.
func (b *Bridge) addToTeam(ch string, users []string) error {
	if _, whole, may := b.TeamOf(ch); !whole || !may {
		return logged(errNotAllowed)
	}
	_, t, ok := b.channel(ch)
	if !ok {
		return logged(errNotHere)
	}
	var people []obj
	for _, id := range users {
		u, ok := b.person(id)
		if !ok || !strings.HasPrefix(u.MRI, "8:orgid:") {
			return logged(errNotHere)
		}
		people = append(people, obj{"mri": u.MRI, "role": teamMember})
	}
	ctx, cancel := b.writing()
	defer cancel()
	for part := range slices.Chunk(people, addMost) {
		var res struct {
			ErrorCode string `json:"errorCode"`
			Value     struct {
				Users []struct {
					Result any    `json:"resultCode"`
					Error  string `json:"errorType"`
				} `json:"updatedUsers"`
			} `json:"value"`
		}
		err := b.remote.do(ctx, "adicionar ao time", "PUT", audSpaces, b.remote.mt+"/beta/teams/"+url.PathEscape(t.ID)+"/bulkUpdateRoledMembers", obj{"users": part, "groupId": t.Group}, &res)
		if err != nil {
			return logged(err)
		}
		if res.ErrorCode != "" {
			return logged(errors.New("Teams recusou: adicionar ao time (" + res.ErrorCode + ")"))
		}
		for _, u := range res.Value.Users { // some may be refused in a success
			if (u.Result == "Error" || u.Result == float64(2)) && u.Error != alreadyThere {
				return logged(errors.New("Teams não aceitou alguém no time (" + u.Error + ")"))
			}
		}
	}
	return nil
}

var errNotAllowed = errors.New("teams: o time não permite isso a você")

// Create makes a channel in the team whose section is place.
func (b *Bridge) Create(place, name string, private bool) (string, error) {
	b.umu.RLock()
	at := -1
	for i, t := range b.tenant.Teams {
		if (private && t.Rights.AddPrivate || !private && t.Rights.Add) && (b.sectionOf(i) == place || place == "" && at < 0) {
			at = i
		}
	}
	if at < 0 {
		b.umu.RUnlock()
		return "", logged(errNotAllowed)
	}
	t := b.tenant.Teams[at]
	b.umu.RUnlock()
	known := map[string]bool{}
	for _, c := range t.Channels {
		known[c.ID] = true
	}
	ctx, cancel := context.WithTimeout(b.ctx, 90*time.Second)
	defer cancel()
	var err error
	if private {
		_, err = b.remote.manage(ctx, "criar canal", "POST", audTemplates, b.remote.fabric+"/templates/api/teams/"+t.Group+"/channels?forceSync=false",
			obj{"spaceThreadId": t.ID, "displayName": name, "description": "", "channelType": "Private", "sharedWithParentTeam": false})
	} else {
		_, err = b.remote.manage(ctx, "criar canal", "POST", audSpaces, b.remote.mt+"/beta/teams/"+url.PathEscape(t.ID)+"/channels",
			obj{"displayName": name, "description": "", "groupId": t.Group, "channelType": "Standard"})
	}
	if err != nil {
		return "", logged(err)
	}
	for { // Teams makes it in its own time
		b.refreshChannels(ctx)
		b.umu.RLock()
		id := ""
		for _, c := range b.tenant.Teams[at].Channels {
			if !known[c.ID] && c.Name == name {
				id = slackID("C", c.ID)
			}
		}
		b.umu.RUnlock()
		if id != "" {
			if b.hiddenChannel(id) {
				if err := b.Show(id, true); err == nil {
					b.sess.World.JoinConv(id)
				}
			}
			return id, nil
		}
		if !wait(ctx, time.Second) {
			return "", logged(errors.New("teams: o canal foi pedido, mas ainda não apareceu na lista"))
		}
	}
}

// Show puts a channel in the viewer's list in Teams, or takes it out.
func (b *Bridge) Show(ch string, on bool) error {
	c, t, ok := b.channel(ch)
	if !ok {
		return logged(errNotHere)
	}
	if c.Hidden == !on {
		return nil
	}
	ctx, cancel := b.writing()
	defer cancel()
	r, value := b.remote, map[bool]string{true: "true", false: "false"}[on]
	put := func(conv, query string, body obj, h obj) error {
		return logged(r.ask(ctx, request{what: "mostrar canal", method: "PUT", aud: audIC3, url: r.conversation(conv, "") + "/properties?" + query, body: body, headers: h}, nil))
	}
	if c.General {
		if err := put(t.ID, "name=isGeneralChannelFavorite", obj{"isGeneralChannelFavorite": value}, nil); err != nil {
			return err
		}
	} else {
		var now struct {
			Member struct {
				Moderator any `json:"isModerator"`
				Added     any `json:"explicitlyAdded"`
			} `json:"memberProperties"`
			Properties struct {
				Followed any `json:"isfollowed"`
			} `json:"properties"`
		}
		// 404: never opened, so there is nothing to know yet
		if err := r.do(ctx, "canal", "GET", audIC3, r.conversation(c.ID, "")+"?view=msnp24Equivalent", nil, &now); err != nil && !isStatus(err, 404) {
			return logged(err)
		}
		if !c.Private && !(c.Shared && truthy(now.Member.Added)) && !truthy(now.Member.Moderator) {
			end := int64(0)
			if !on {
				end = time.Now().Add(14 * 24 * time.Hour).Unix()
			}
			if err := logged(r.thread(ctx, "entrar no canal", "PUT", c.ID, "/members/"+url.PathEscape(b.tenant.Self), obj{"expiration": end})); err != nil {
				return err
			}
		}
		query, h := "name=favorite", obj{}
		if on {
			query, h = query+"&requirePermanentJoinedState=true", obj{"x-ms-favorite-mode": "manual"}
		}
		if err := put(c.ID, query, obj{"favorite": value}, h); err != nil {
			return err
		}
		if !on || truthy(now.Properties.Followed) {
			_ = put(c.ID, "name=isfollowed", obj{"isfollowed": false}, nil) // it is out of the list already
		}
	}
	b.setChannel(ch, func(c *channelInfo) { c.Hidden = !on })
	if on {
		b.sess.World.File(ch, b.sectionOf(c.team), t.Name)
	}
	return nil
}

// truthy is a flag the services write in several ways.
func truthy(v any) bool {
	switch v := v.(type) {
	case bool:
		return v
	case string:
		return v != "" && !strings.EqualFold(v, "false")
	case float64:
		return v != 0
	}
	return v != nil
}

// edit changes a channel's name or description.
func (b *Bridge) edit(ch, what string, change func(*Channel)) error {
	c, t, ok := b.channel(ch)
	if !ok || !slices.Contains(b.May(ch), "RENAME_CHANNEL") {
		return logged(errNotAllowed)
	}
	change(&c.Channel)
	body := obj{"displayName": c.Name, "description": c.Description}
	ctx, cancel := b.writing()
	defer cancel()
	target, aud := b.remote.channelAt(t, c.Channel, "", "")
	if _, err := b.remote.manage(ctx, what, "PATCH", aud, target, body); err != nil {
		return logged(err)
	}
	b.setChannel(ch, func(old *channelInfo) { old.Name, old.Description, old.Tabs = c.Name, c.Description, c.Tabs })
	return nil
}

func (b *Bridge) Describe(ch, text string) error {
	return b.edit(ch, "descrição do canal", func(c *Channel) { c.Description = text })
}

func (b *Bridge) renameChannel(ch, name string) error {
	return b.edit(ch, "renomear canal", func(c *Channel) { c.Name = name })
}

func (b *Bridge) DeleteChannel(ch string) error {
	c, t, ok := b.channel(ch)
	if !ok || !slices.Contains(b.May(ch), "DELETE_CHANNEL") {
		return logged(errNotAllowed)
	}
	ctx, cancel := b.writing()
	defer cancel()
	target, aud := b.remote.channelAt(t, c.Channel, "", "")
	if _, err := b.remote.manage(ctx, "apagar canal", "DELETE", aud, target, obj{}); err != nil {
		return logged(err)
	}
	b.forget(ch)
	return nil
}

// refreshChannels brings what changed in the teams since the list was read:
// new channels, new names, and what the viewer shows or hides elsewhere.
func (b *Bridge) refreshChannels(ctx context.Context) {
	b.chanMu.Lock()
	defer b.chanMu.Unlock()
	b.fileMu.Lock() // a list read before a change of the sections would undo it here
	defer b.fileMu.Unlock()
	var all struct {
		Teams   []rawTeam       `json:"teams"`
		Folders json.RawMessage `json:"conversationFolders"`
		Order   folderOrder     `json:"conversationFolderOrder"`
	}
	q := request{what: "lista de canais", method: "GET", aud: audCSA, url: b.remote.csa + "/api/v3/teams/users/me?isPrefetch=false&enableMembershipSummary=true",
		pick: `(body) => ({conversationFolders: body.conversationFolders, conversationFolderOrder: body.conversationFolderOrder, teams: (body.teams || []).map((team) => ({...team, channels: (team.channels || []).map(({lastMessage, ...rest}) => rest)}))})`}
	if err := b.remote.ask(ctx, q, &all); err != nil {
		log.Printf("teams: %v", err)
		return
	}
	b.applyTeams(teamsOf(all.Teams))
	if st := parseFolders(all.Folders, all.Order...); len(st.Folders) > 0 {
		b.filed(st)
	}
}

// applyTeams turns the channels known here into those of teams.
func (b *Bridge) applyTeams(teams []Team) {
	if len(teams) == 0 { // an empty answer isn't everybody's channels gone
		return
	}
	w := b.sess.World
	b.umu.Lock()
	// a team keeps its place: channels point at it by number
	merged := slices.Clone(b.tenant.Teams)
	for i := range merged {
		merged[i].Channels = nil
	}
	for _, t := range teams {
		if i := slices.IndexFunc(merged, func(m Team) bool { return m.ID == t.ID }); i >= 0 {
			t.Tags = merged[i].Tags // Tags reads them
			merged[i] = t
		} else {
			merged = append(merged, t)
		}
	}
	for i := range merged {
		merged[i].Channels = slices.DeleteFunc(merged[i].Channels, func(c Channel) bool { return time.Since(b.dropped[c.ID]) < goneFor })
	}
	maps.DeleteFunc(b.dropped, func(_ string, at time.Time) bool { return time.Since(at) >= goneFor })
	old := b.chans
	b.tenant.Teams, b.chans = merged, map[string]channelInfo{}
	names := channelNames(merged)
	type fresh struct {
		id string
		c  channelInfo
		t  Team
	}
	var now []fresh
	for i, t := range merged {
		for _, c := range t.Channels {
			id := slackID("C", c.ID)
			b.chans[id] = channelInfo{c, i}
			now = append(now, fresh{id, b.chans[id], t})
		}
	}
	rights := keepRoles(old, b.chans)
	b.umu.Unlock()
	for _, id := range rights {
		b.rightsChanged(id)
	}
	for _, f := range now {
		was, known := old[f.id]
		switch {
		case !known:
			b.link(f.id, f.c.ID, []string{demo.SelfID})
			w.PutConv(b.channelConv(f.t, f.c.Channel, names[f.c.ID], []string{demo.SelfID}))
			if !f.c.Hidden {
				w.JoinConv(f.id)
			}
		case was.Hidden && !f.c.Hidden:
			w.JoinConv(f.id)
		case !was.Hidden && f.c.Hidden:
			w.LeaveConv(f.id)
		}
		// an older list on disk has no level: nothing to compare with
		if f.c.Notify != was.Notify && (was.Notify != "" || !known && f.c.Notify != demo.NotifyMentions) {
			b.leveled(f.id, f.c.Notify)
		}
		if known && (was.Name != f.c.Name || was.Description != f.c.Description) {
			w.RenameConv(f.id, names[f.c.ID], f.c.Description)
		}
		if !f.c.Hidden && (!known || was.Hidden) {
			w.File(f.id, b.sectionOf(f.c.team), f.t.Name)
		}
	}
	for id := range old {
		if _, _, still := b.channel(id); !still {
			w.DropConv(id)
		}
	}
}

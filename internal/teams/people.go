package teams

import (
	"context"
	"errors"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// People the viewer has no chat with yet, and the chats started with them.

// FindPeople looks the company's directory up and adds who it finds to the
// people this workspace knows.
func (b *Bridge) FindPeople(q string) {
	q = strings.Join(strings.FieldsFunc(q, func(c rune) bool { return c == '"' || c == '\\' || c < ' ' }), " ")
	if len([]rune(q)) < 3 {
		return
	}
	b.mu.Lock()
	if b.asked[q] {
		b.mu.Unlock()
		return
	}
	b.asked[q] = true
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(b.ctx, 6*time.Second)
	defer cancel()
	var res struct {
		Value []struct {
			ID, DisplayName, Mail, JobTitle, UserPrincipalName string
		} `json:"value"`
	}
	v := url.Values{"$search": {`"displayName:` + q + `" OR "mail:` + q + `"`}, "$select": {"id,displayName,mail,jobTitle,userPrincipalName"}, "$top": {"25"}}
	err := b.remote.ask(ctx, request{what: "pessoas", method: "GET", aud: audGraph, url: graph + "/users?" + strings.ReplaceAll(v.Encode(), "+", "%20"), headers: obj{"ConsistencyLevel": "eventual"}}, &res)
	if err != nil {
		log.Printf("teams: %v", err)
		b.mu.Lock()
		delete(b.asked, q)
		b.mu.Unlock()
		return
	}
	for _, p := range res.Value {
		u := User{MRI: "8:orgid:" + p.ID, Name: p.DisplayName, Email: p.Mail, Title: p.JobTitle}
		if u.Email == "" {
			u.Email = p.UserPrincipalName
		}
		id := b.userID(u.MRI)
		if _, known := b.person(id); known || p.ID == "" || p.DisplayName == "" {
			continue
		}
		b.umu.Lock()
		b.users[id] = u
		b.umu.Unlock()
		b.sess.World.PutUser(b.user(u))
	}
	b.live.poke() // their presence
}

// Start opens the viewer's chat with users, who are Slack ids. A new one
// exists only here until the first message is sent: nobody is told that a
// chat was opened and left empty.
func (b *Bridge) Start(users []string) (string, bool) {
	want := append([]string{demo.SelfID}, users...)
	slices.Sort(want)
	want = slices.Compact(want)
	asked := b.chatsOf(want)
	for _, ch := range asked {
		if b.stillOnly(ch, want) {
			return ch, true
		}
	}
	b.starting.Lock() // two at once would begin two
	defer b.starting.Unlock()
	for _, ch := range b.chatsOf(want) {
		if !slices.Contains(asked, ch) {
			return ch, true
		}
	}
	var mris []string
	b.umu.RLock()
	for _, id := range want {
		if u, ok := b.users[id]; ok && id != demo.SelfID && strings.HasPrefix(u.MRI, "8:") {
			mris = append(mris, u.MRI)
		}
	}
	b.umu.RUnlock()
	if len(mris) == 0 || len(mris) != len(want)-1 {
		return "", false
	}
	c := Chat{Members: append([]string{b.tenant.Self}, mris...), Open: true, Direct: len(mris) == 1}
	if c.ID = "new:" + uuid(); c.Direct {
		c.ID = directID(b.tenant.Self, mris[0])
	}
	conv := b.conversation(c)
	b.mu.Lock()
	b.unborn[conv.ID] = c.Members
	st := b.loads[conv.ID]
	if st == nil {
		st = &loaded{threads: map[string]time.Time{}}
		b.loads[conv.ID] = st
	}
	st.done = true // nothing to read
	b.mu.Unlock()
	b.sess.World.AddConv(conv, "")
	return conv.ID, true
}

// chatsOf are the chats with exactly these people, as far as is known here.
func (b *Bridge) chatsOf(want []string) []string {
	b.umu.RLock()
	defer b.umu.RUnlock()
	var found []string
	for ch, who := range b.members {
		if !strings.HasPrefix(ch, "C") && b.joins[ch] == "" && samePeople(who, want) && (len(want) == 2) == strings.HasPrefix(ch, "D") {
			found = append(found, ch)
		}
	}
	return found
}

func samePeople(x, y []string) bool {
	x, y = slices.Clone(x), slices.Clone(y)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

// stillOnly asks Teams who is in a group before a message for want goes there:
// somebody may have added people to it since the list of chats was read. No
// answer is no news; one that they aren't in it is.
func (b *Bridge) stillOnly(ch string, want []string) bool {
	if b.isUnborn(ch) || b.remote == nil || !strings.HasPrefix(ch, "G") {
		return true
	}
	now, err := b.recount(ch)
	switch {
	case isStatus(err, 403), isStatus(err, 404):
		return false
	case err != nil, len(now) == 0:
		return true
	}
	return samePeople(b.readers(now), b.readers(want))
}

// readers are the people among ids: a bot is nobody's reader.
func (b *Bridge) readers(ids []string) []string {
	b.umu.RLock()
	defer b.umu.RUnlock()
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return strings.HasPrefix(b.users[id].MRI, "28:") })
}

// recount reads who is in a group now.
func (b *Bridge) recount(ch string) ([]string, error) {
	conv, ok := b.convOf(ch)
	if !ok {
		return nil, errNotHere
	}
	ctx, cancel := context.WithTimeout(b.ctx, 6*time.Second)
	defer cancel()
	mris, err := b.remote.members(ctx, conv)
	if err != nil {
		log.Printf("teams: %v", err)
		return nil, err
	}
	mris = slices.DeleteFunc(mris, func(m string) bool { return !strings.HasPrefix(m, "8:") })
	if len(mris) == 0 {
		return nil, nil
	}
	now := b.userIDs(mris)
	b.umu.Lock()
	for _, id := range b.members[ch] { // the bots it has aren't always told
		if strings.HasPrefix(b.users[id].MRI, "28:") {
			now = append(now, id)
		}
	}
	same := samePeople(now, b.members[ch])
	if !same {
		b.members[ch] = now
	}
	b.umu.Unlock()
	if !same {
		go func() { // who they are takes as long as it takes
			b.introduce(mris)
			b.umu.RLock()
			now := slices.Clone(b.members[ch])
			b.umu.RUnlock()
			b.sess.World.SetMembers(ch, now)
		}()
	}
	return now, nil
}

func (b *Bridge) isUnborn(ch string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.unborn[ch] != nil
}

// expect changes who a chat that Teams doesn't have yet will be created with;
// false when it has it.
func (b *Bridge) expect(ch string, came []string, gone string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	was := b.unborn[ch]
	if was == nil {
		return false
	}
	now := slices.DeleteFunc(slices.Clone(was), func(m string) bool { return m == gone })
	for _, m := range came {
		if !slices.Contains(now, m) {
			now = append(now, m)
		}
	}
	b.unborn[ch] = now
	return true
}

// directID is the id Teams gives a one-to-one chat.
func directID(a, z string) string {
	a, z = strings.TrimPrefix(a, "8:orgid:"), strings.TrimPrefix(z, "8:orgid:")
	if a > z {
		a, z = z, a
	}
	return "19:" + a + "_" + z + "@unq.gbl.spaces"
}

// chatIs puts c in the list of chats, in the place of the one it has with its
// id: a chat begun here is heard of from Teams too.
func (b *Bridge) chatIs(c Chat) {
	b.umu.Lock()
	defer b.umu.Unlock()
	chats := slices.Clone(b.tenant.Chats) // others are going through this one
	if i := slices.IndexFunc(chats, func(x Chat) bool { return x.ID == c.ID }); i >= 0 {
		chats[i] = c
	} else {
		chats = append(chats, c)
	}
	b.tenant.Chats = chats
}

// leftChat notes, for the next start, that the viewer is out of conv.
func (b *Bridge) leftChat(conv string) {
	b.umu.RLock()
	i := slices.IndexFunc(b.tenant.Chats, func(x Chat) bool { return x.ID == conv })
	var c Chat
	if i >= 0 {
		c = b.tenant.Chats[i]
	}
	b.umu.RUnlock()
	if i >= 0 {
		c.Open, c.Left = false, true
		c.Members = slices.DeleteFunc(slices.Clone(c.Members), func(m string) bool { return m == b.tenant.Self })
		b.chatIs(c)
	}
}

// creating is how long Teams has to make a chat: the lists with new ones wait
// for it.
const creating = 30 * time.Second

// born creates in Teams a chat that Start only opened here.
func (b *Bridge) born(ctx context.Context, ch, conv string) (string, error) {
	b.mu.Lock()
	members := b.unborn[ch]
	b.mu.Unlock()
	if members == nil {
		return conv, nil
	}
	if err := b.remote.wait(ctx); err != nil { // as the app opens, the list comes first, and would wait for this
		return "", err
	}
	b.birth.Lock()
	soon, cancel := context.WithTimeout(ctx, creating)
	id, err := b.remote.create(soon, members, strings.HasPrefix(ch, "D"))
	cancel()
	if err != nil {
		b.birth.Unlock()
		return "", err
	}
	b.umu.RLock()
	who := b.members[ch]
	b.umu.RUnlock()
	b.link(ch, id, who)
	b.birth.Unlock()
	b.mu.Lock()
	now := b.unborn[ch]
	delete(b.unborn, ch)
	b.mu.Unlock()
	// one of Teams' from here on: others may change it, and the next start has it
	b.chatIs(Chat{ID: id, Members: slices.Clone(now), Direct: strings.HasPrefix(ch, "D"), Open: true, Created: time.Now().Unix()})
	without := func(x, y []string) []string {
		return slices.DeleteFunc(slices.Clone(x), func(m string) bool { return slices.Contains(y, m) })
	}
	// who came or went while it was being created
	if late := without(now, members); len(late) > 0 {
		err = b.remote.thread(ctx, "convidar", "PUT", id, "/members", newMembers(late))
	}
	for _, m := range without(members, now) {
		err = errors.Join(err, b.remote.thread(ctx, "remover do grupo", "DELETE", id, "/members/"+url.PathEscape(m), nil))
	}
	if err != nil {
		_, _ = b.recount(ch) // the list here says otherwise
		return "", err
	}
	return id, nil
}

var threadsPath = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/threads$`)

func (r *Remote) create(ctx context.Context, mris []string, one bool) (string, error) {
	var members []obj
	for _, m := range mris {
		members = append(members, obj{"id": m, "role": "Admin"})
	}
	var res struct{ ID, ThreadID, Location string }
	if err := r.do(ctx, "conversa nova", "POST", audIC3, r.chat+"/v1/threads", obj{"members": members,
		"properties": obj{"threadType": "chat", "fixedRoster": one, "uniquerosterthread": one, "chatFilesIndexId": "2"}}, &res); err != nil {
		return "", err
	}
	id := res.ID
	if id == "" {
		id = res.ThreadID
	}
	if id == "" {
		at, _, _ := strings.Cut(res.Location, "?")
		id, _ = url.PathUnescape(at[strings.LastIndex(at, "/")+1:])
	}
	if !strings.HasPrefix(id, "19:") {
		if one { // its id is known anyway
			return directID(mris[0], mris[1]), nil
		}
		return "", errNotHere
	}
	return id, nil
}

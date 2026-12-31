package teams

import (
	"context"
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
	var mris []string
	b.umu.RLock()
	for _, id := range users {
		if u, ok := b.users[id]; ok && id != demo.SelfID && strings.HasPrefix(u.MRI, "8:") {
			mris = append(mris, u.MRI)
		}
	}
	want := append([]string{demo.SelfID}, users...)
	slices.Sort(want)
	want = slices.Compact(want)
	var found []string
	for ch, who := range b.members {
		if !strings.HasPrefix(ch, "C") && b.joins[ch] == "" && samePeople(who, want) && (len(want) == 2) == strings.HasPrefix(ch, "D") {
			found = append(found, ch)
		}
	}
	b.umu.RUnlock()
	for _, ch := range found {
		if b.stillOnly(ch, want) {
			return ch, true
		}
	}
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

func samePeople(x, y []string) bool {
	x, y = slices.Clone(x), slices.Clone(y)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

// stillOnly asks Teams who is in a group before a message for want goes there:
// somebody may have added people to it since the list of chats was read. No
// answer is no news.
func (b *Bridge) stillOnly(ch string, want []string) bool {
	b.mu.Lock()
	_, unborn := b.unborn[ch]
	b.mu.Unlock()
	if unborn || b.remote == nil || !strings.HasPrefix(ch, "G") {
		return true
	}
	ids, ok := b.recount(ch)
	return !ok || samePeople(ids, want)
}

// recount reads who is in a group now.
func (b *Bridge) recount(ch string) ([]string, bool) {
	conv, ok := b.convOf(ch)
	if !ok {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(b.ctx, 6*time.Second)
	defer cancel()
	mris, err := b.remote.members(ctx, conv)
	if err != nil {
		log.Printf("teams: %v", err)
	}
	mris = slices.DeleteFunc(mris, func(m string) bool { return !strings.HasPrefix(m, "8:") }) // a bot is nobody's reader
	if err != nil || len(mris) == 0 {
		return nil, false
	}
	b.introduce(mris)
	ids := b.userIDs(mris)
	b.umu.Lock()
	same := samePeople(ids, b.members[ch])
	if !same {
		b.members[ch] = ids
	}
	b.umu.Unlock()
	if !same {
		b.sess.World.SetMembers(ch, ids)
	}
	return ids, true
}

// directID is the id Teams gives a one-to-one chat.
func directID(a, z string) string {
	a, z = strings.TrimPrefix(a, "8:orgid:"), strings.TrimPrefix(z, "8:orgid:")
	if a > z {
		a, z = z, a
	}
	return "19:" + a + "_" + z + "@unq.gbl.spaces"
}

// born creates in Teams a chat that Start only opened here.
func (b *Bridge) born(ctx context.Context, ch, conv string) (string, error) {
	b.mu.Lock()
	members := b.unborn[ch]
	b.mu.Unlock()
	if members == nil {
		return conv, nil
	}
	id, err := b.remote.create(ctx, members)
	if err != nil {
		return "", err
	}
	b.umu.RLock()
	who := b.members[ch]
	b.umu.RUnlock()
	b.link(ch, id, who)
	b.mu.Lock()
	delete(b.unborn, ch)
	b.mu.Unlock()
	return id, nil
}

var threadsPath = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/threads$`)

func (r *Remote) create(ctx context.Context, mris []string) (string, error) {
	var members []obj
	for _, m := range mris {
		members = append(members, obj{"id": m, "role": "Admin"})
	}
	one := len(mris) == 2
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

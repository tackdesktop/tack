package teams

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// The window opens before Teams answers: the sidebar comes from the last
// run's list of teams, chats and people, kept on disk by name only, never
// with a message. What needs Teams waits for the sign-in to be confirmed.

const snapshotVersion = 1

type snapshot struct {
	Version int
	Saved   time.Time
	Me      account
	Regions regions
	Tenant  Tenant
}

type regions struct{ MT, CSA, Chat, UPS, Media, Fabric, Trouter, Registrar string }

func (r *Remote) regions() regions {
	return regions{r.mt, r.csa, r.chat, r.ups, r.media, r.fabric, r.trouter, r.registrar}
}

func (r *Remote) setRegionsFrom(g regions) {
	r.mt, r.csa, r.chat, r.ups, r.media, r.fabric, r.trouter, r.registrar = g.MT, g.CSA, g.Chat, g.UPS, g.Media, g.Fabric, g.Trouter, g.Registrar
}

// ErrOtherAccount is Arrive finding somebody else signed in.
var ErrOtherAccount = errors.New("a conta do Teams mudou desde a última vez")

// Resume is a bridge on what the last run saved at path, nil when there is
// nothing to use. Nothing is asked of Teams until Arrive returns.
func Resume(path string, br *Browser, write bool) *Bridge {
	raw, err := os.ReadFile(path)
	if err != nil || br.first {
		return nil
	}
	var s snapshot
	if json.Unmarshal(raw, &s) != nil || s.Version != snapshotVersion || s.Me.OID == "" || s.Regions.CSA == "" || s.Regions.Chat == "" || len(s.Tenant.Users) == 0 {
		return nil
	}
	s.Tenant.Messages, s.Tenant.Unread = map[string][]Message{}, map[string]int{}
	if s.Tenant.LastRead == nil {
		s.Tenant.LastRead = map[string]int64{}
	}
	r := &Remote{page: br, write: write, me: s.Me, gate: make(chan struct{})}
	r.setRegionsFrom(s.Regions)
	return attach(s.Tenant, r, br)
}

// SnapshotTo keeps the list at path for the next start.
func (b *Bridge) SnapshotTo(path string) { b.snapPath = path }

func (b *Bridge) snap() {
	if b.snapPath == "" || b.remote == nil || !b.remote.isOpen() {
		return
	}
	b.umu.RLock()
	t := b.tenant
	t.Messages, t.Unread, t.LastRead = nil, nil, nil
	t.Users = make([]User, 0, len(b.users))
	for _, u := range b.users {
		if u.MRI != "" {
			t.Users = append(t.Users, u)
		}
	}
	t.Teams, t.Chats = slices.Clone(t.Teams), slices.Clone(t.Chats)
	b.umu.RUnlock()
	slices.SortFunc(t.Users, func(x, y User) int {
		switch {
		case x.MRI < y.MRI:
			return -1
		case x.MRI > y.MRI:
			return 1
		}
		return 0
	})
	raw, err := json.Marshal(snapshot{Version: snapshotVersion, Saved: time.Now(), Me: b.remote.me, Regions: b.remote.regions(), Tenant: t})
	if err == nil {
		tmp := b.snapPath + ".tmp"
		if err = os.WriteFile(tmp, raw, 0o600); err == nil {
			err = os.Rename(tmp, b.snapPath)
		}
	}
	if err != nil {
		log.Printf("teams: lista para a próxima abertura: %v", err)
	}
}

type openingKey struct{}

// wait holds a request back until the sign-in is confirmed. The requests
// that confirm it carry openingKey.
func (r *Remote) wait(ctx context.Context) error {
	if r.gate == nil || ctx.Value(openingKey{}) != nil {
		return nil
	}
	select {
	case <-r.gate:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Remote) isOpen() bool {
	if r.gate == nil {
		return true
	}
	select {
	case <-r.gate:
		return true
	default:
		return false
	}
}

// Moved reports whether err is Teams not knowing the addresses the list was
// saved with.
func Moved(err error) bool { return isStatus(err, 400) || isStatus(err, 404) || isStatus(err, 410) }

// Arrive confirms the sign-in, brings what changed since the snapshot and
// lets everything else through.
func (b *Bridge) Arrive(ctx context.Context, br *Browser) error {
	r := &Remote{page: br, write: b.remote.write} // its own: the bridge's is in use
	r.setRegionsFrom(b.remote.regions())
	t, err := signIn(context.WithValue(ctx, openingKey{}, true), br, r)
	if err != nil {
		return err
	}
	if t.Self != b.tenant.Self {
		return ErrOtherAccount
	}
	b.catchUp(t)
	close(b.remote.gate)
	b.checkKept()
	b.sess.FS.DropSockets() // the client connects again and asks for the counts
	return nil
}

// catchUp turns the workspace of the snapshot into t's.
func (b *Bridge) catchUp(t Tenant) {
	w := b.sess.World
	for _, u := range t.Users {
		id := b.userID(u.MRI)
		if old, known := b.person(id); known && reflect.DeepEqual(old, u) {
			continue
		}
		b.umu.Lock()
		b.users[id] = u
		b.umu.Unlock()
		w.PutUser(b.user(u))
	}
	b.applyTeams(t.Teams)
	known := map[string]Chat{}
	for _, c := range b.tenant.Chats {
		known[c.ID] = c
	}
	for _, c := range t.Chats {
		conv := b.conversation(c)
		switch old, ok := known[c.ID]; {
		case !ok:
			w.AddConv(conv, "")
		case c.Left && old.Open:
			b.out(conv.ID)
		case c.Open && !old.Open:
			w.OpenConv(conv.ID)
		}
		if old, ok := known[c.ID]; ok && old.Topic != c.Topic && c.Topic != "" {
			w.RenameGroup(conv.ID, conv.Name)
		}
	}
	b.umu.Lock()
	b.tenant.Chats, b.tenant.Folders, b.tenant.Messages, b.tenant.LastRead = t.Chats, t.Folders, t.Messages, t.LastRead
	b.umu.Unlock()
	for conv, ms := range t.Messages {
		id, ok := b.idOf(conv)
		if !ok {
			continue
		}
		var posts []slack.Message
		latest := ""
		for _, tm := range ms {
			if m, ok, err := b.message(tm); err == nil && ok {
				posts, latest = append(append(posts, b.alongside(m, tm.with)...), m), max(latest, m.TS)
			}
		}
		read := latest
		if ms := t.LastRead[conv]; ms > 0 {
			read, _ = slackTS(strconv.FormatInt(ms, 10))
		}
		w.Merge(id, posts, nil)
		if read != "" {
			w.SetRead(id, read)
		}
	}
	w.SetSections(b.sections())
	b.huddlesAre(t.Huddles)
}

// attach is New for a signed-in tenant.
func attach(t Tenant, r *Remote, br *Browser) *Bridge {
	b := New(t, func(string, string, any) {})
	b.remote = r
	w := &signInWindow{load: func() { _ = br.Load(b.ctx) }, show: func() { _ = br.Show(b.ctx) }, park: func() { _ = br.Park(b.ctx) }}
	b.onSignIn, b.onSignedIn = w.wanted, w.done
	b.askSignIn = func() {
		go func() {
			if err := br.Show(b.ctx); err != nil {
				log.Printf("teams: mostrar o login: %v", err)
				return
			}
			select {
			case b.signInUp <- struct{}{}:
			default:
			}
		}()
	}
	return b
}

// signInWindow is the browser's window when the session ends: Teams web
// renews most sessions by itself, out of sight, and only what it can't is
// the viewer's to do. Only Follow calls it.
type signInWindow struct {
	load, show, park func()
	loaded, shown    time.Time
	parked           time.Time // when the page was sent away from Teams web
}

func (w *signInWindow) wanted() {
	switch {
	// on its way there it is nobody's page for a moment: loading Teams web
	// again for that had the two chase each other, several times a second
	case time.Since(w.parked) < 5*time.Second:
	case !w.shown.IsZero() && time.Since(w.shown) < 10*time.Minute:
	case w.loaded.IsZero():
		w.loaded = time.Now()
		w.load()
	case time.Since(w.loaded) > 12*time.Second:
		w.shown = time.Now()
		w.show()
	}
}

func (w *signInWindow) done() {
	if !w.loaded.IsZero() {
		w.loaded, w.shown, w.parked = time.Time{}, time.Time{}, time.Now()
		w.park()
	}
}

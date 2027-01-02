package teams

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
)

// longGap without a poll that worked: what changed may be past the few
// conversations it asks for.
const longGap = 3 * time.Minute

// loaded is how much of a conversation is here.
type loaded struct {
	turn    sync.Mutex // one bring at a time; taken before mu
	mu      sync.Mutex
	done    bool
	kept    []string             // the message ids shown from the disk (archive.go)
	older   string               // the next older page's URL
	threads map[string]time.Time // threads read in full, and when
	newest  string               // the last message id seen, and stored
	just    []string             // the ids the last bring stored
	pins    pins
}

const (
	pageSize    = 50
	threadPages = 20  // of a thread the viewer opens
	missedPages = 25  // of what came while the connection was down
	missedSize  = 200 // messages in each, once the first, a small one, wasn't enough
)

func (b *Bridge) state(ch string) *loaded {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.loads[ch]
	if st == nil {
		st = &loaded{threads: map[string]time.Time{}}
		b.loads[ch] = st
	}
	return st
}

// load brings a conversation's first page, or one page more.
func (b *Bridge) load(ch string, older bool) (more bool, err error) {
	b.mu.Lock()
	b.open = ch
	b.mu.Unlock()
	if !older {
		b.lookAtPartner(ch)
	}
	if !older && !b.remote.isOpen() && b.fromDisk(ch) {
		return true, nil
	}
	if err := b.remote.wait(b.ctx); err != nil {
		return false, err
	}
	if !older {
		return b.first(ch)
	}
	return b.page(ch, true)
}

// first makes sure a conversation's last messages are here.
func (b *Bridge) first(ch string) (more bool, err error) { return b.page(ch, false) }

func (b *Bridge) page(ch string, older bool) (more bool, err error) {
	conv, ok := b.convOf(ch)
	if !ok {
		return false, nil
	}
	st := b.state(ch)
	st.mu.Lock()
	defer st.mu.Unlock()
	target := st.older
	switch {
	case !st.done:
		target = b.remote.messagesURL(conv, "", pageSize)
	case !older || target == "":
		return st.older != "", nil
	}
	var p page
	if !st.done && len(st.kept) > 0 {
		p.messages, p.older, err = b.check(ch, conv, st.kept)
	} else {
		p, err = b.remote.messages(b.ctx, target)
	}
	if err != nil {
		log.Printf("teams: abrir conversa: %v", err)
		return st.older != "", err
	}
	missing := b.merge(ch, p.messages)
	if !st.done {
		b.archive.add(conv, p.messages, true)
	}
	if !st.done {
		go b.showPins(ch)
		b.lookAtPartner(ch) // not open yet when it was asked for first
	}
	if st.done, st.older = true, p.older; p.older == "" {
		b.fillHuddles(ch, true)
	}
	for _, root := range missing { // replies whose post is on an older page
		if err := b.readThread(ch, conv, root, nil); err != nil {
			log.Printf("teams: abrir thread: %v", err)
			break
		}
		st.threads[root] = time.Now()
	}
	return st.older != "", nil
}

// loadThread reads a thread in full: a channel's page may hold only a part.
func (b *Bridge) loadThread(ch, ts string) error {
	conv, ok := b.convOf(ch)
	if !ok || !strings.HasPrefix(ch, "C") {
		return nil
	}
	root := teamsID(ts)
	st := b.state(ch)
	st.mu.Lock()
	defer st.mu.Unlock()
	if time.Since(st.threads[root]) < 30*time.Second {
		return nil
	}
	target := b.remote.messagesURL(conv, root, pageSize)
	for n := 0; target != "" && n < threadPages; n++ {
		p, err := b.remote.messages(b.ctx, target)
		if err != nil {
			log.Printf("teams: abrir thread: %v", err)
			return err
		}
		b.merge(ch, p.messages)
		if target = p.older; len(p.messages) == 0 {
			break
		}
	}
	st.threads[root] = time.Now()
	return nil
}

// readThread stores a thread, but for the messages later names: those are
// about to be told, and one stored already would come without a word.
func (b *Bridge) readThread(ch, conv, root string, later map[string]bool) error {
	p, err := b.remote.messages(b.ctx, b.remote.messagesURL(conv, root, pageSize))
	if err != nil {
		return err
	}
	known := slices.DeleteFunc(p.messages, func(m rawMessage) bool { return later[m.ID] })
	b.merge(ch, known)
	ts, err := slackTS(root)
	if err != nil || b.sess.World.Has(ch, ts) {
		return err
	}
	// a long thread's page doesn't reach its post
	raw, err := b.remote.one(b.ctx, conv, root)
	if err != nil && !isStatus(err, 404) {
		return err
	}
	if err == nil {
		b.merge(ch, []rawMessage{raw})
	}
	if !b.sess.World.Has(ch, ts) { // deleted: its replies still have a place
		b.sess.World.Merge(ch, []slack.Message{{TS: ts, User: "USLACKBOT", Subtype: "tombstone", Text: "This message was deleted."}}, nil)
	}
	return nil
}

// translate is a raw message in Slack's shape; ok is false for one that
// isn't shown.
func (b *Bridge) translate(raw rawMessage) (m slack.Message, root string, deleted, ok bool) {
	tm, deleted, ok := raw.message()
	if deleted {
		ts, err := slackTS(raw.ID)
		return slack.Message{TS: ts}, "", err == nil, false
	}
	if !ok {
		return m, "", false, false
	}
	b.meet(mriOf(tm.From), tm.IMDisplayName)
	for _, mri := range tm.with {
		b.meet(mri, "")
	}
	m, ok, err := b.message(tm)
	if err != nil || !ok {
		return m, "", false, false
	}
	if raw.ClientID != "" && mriOf(tm.From) == b.tenant.Self {
		m.ClientMsgID = b.doubted(raw.ClientID)
	}
	if r := rootOf(tm); r != "" {
		if root, err = slackTS(r); err != nil {
			return m, "", false, false
		}
	}
	return m, root, false, true
}

// alongside are the messages for the others of an event: Teams tells of several
// people at once, and Slack has a message for each, which it shows as one line.
// They come right before m, so that the last message stays the one Teams has.
func (b *Bridge) alongside(m slack.Message, mris []string) []slack.Message {
	secs, micros, _ := strings.Cut(m.TS, ".")
	at, err := strconv.ParseInt(secs+micros, 10, 64)
	if err != nil || len(micros) != 6 {
		return nil
	}
	out := make([]slack.Message, len(mris))
	for i, mri := range mris {
		t, was := at-int64(len(mris)-i), m.User
		out[i] = m
		out[i].User, out[i].TS = b.userID(mri), fmt.Sprintf("%d.%06d", t/1e6, t%1e6)
		out[i].Text = strings.Replace(m.Text, "<@"+was+">", "<@"+out[i].User+">", 1)
	}
	return out
}

// alongsideIn is alongside for a message as it came.
func (b *Bridge) alongsideIn(raw rawMessage, m slack.Message) []slack.Message {
	if m.Subtype != "channel_join" && m.Subtype != "channel_leave" {
		return nil
	}
	tm, _, _ := raw.message()
	return b.alongside(m, tm.with)
}

// presents asks the directory who the people of raws' events are, those it
// wasn't asked about: an event has their ids, and nobody's name. What is on the
// disk shows before there is anybody to ask, and is read again after.
func (b *Bridge) presents(raws []rawMessage) {
	if b.remote == nil || !b.remote.isOpen() {
		return
	}
	var ask []string
	for _, raw := range raws {
		if raw.MessageType != "ThreadActivity/AddMember" && raw.MessageType != "ThreadActivity/DeleteMember" {
			continue
		}
		tm, _, _ := raw.message()
		for _, mri := range append(tm.others(), mriOf(tm.From)) {
			if b.nameless(mri) && !slices.Contains(ask, mri) {
				ask = append(ask, mri)
			}
		}
	}
	b.introduce(ask)
}

// nameless reports a person to ask the directory about: one not known, or whose
// name it wasn't asked for yet.
func (b *Bridge) nameless(mri string) bool {
	if mri == b.tenant.Self || !strings.HasPrefix(mri, "8:") && !strings.HasPrefix(mri, "28:") {
		return false
	}
	u, known := b.person(b.userID(mri))
	b.mu.Lock()
	defer b.mu.Unlock()
	return !known || u.Name == unknownName && !b.asked[mri]
}

// merge stores a page and returns the thread roots it lacks.
func (b *Bridge) merge(ch string, raws []rawMessage) (missing []string) {
	b.presents(raws)
	var posts []slack.Message
	replies, have := map[string][]slack.Message{}, map[string]bool{}
	seen, over := map[string]bool{}, began(raws)
	for _, raw := range raws { // newest version first
		if seen[raw.ID] || over[raw.ID] {
			continue
		}
		seen[raw.ID] = true
		m, root, _, ok := b.translate(raw)
		if !ok {
			continue
		}
		if root != "" {
			replies[root] = append(replies[root], m)
			continue
		}
		posts = append(append(posts, b.alongsideIn(raw, m)...), m)
		have[m.TS] = true
	}
	w := b.sess.World
	w.Merge(ch, posts, replies)
	b.dropBegan(ch, over)
	b.fillHuddles(ch, false)
	for root := range replies {
		if !have[root] && !w.Has(ch, root) {
			missing = append(missing, teamsID(root))
		}
	}
	return missing
}

// meet makes sure whoever wrote a message is a known user, and learns the
// name of one who was only an id.
func (b *Bridge) meet(mri, name string) {
	if mri == b.tenant.Self || (!strings.HasPrefix(mri, "8:") && !strings.HasPrefix(mri, "28:")) {
		return
	}
	id := b.userID(mri)
	u, known := b.person(id)
	if known && (u.Name != unknownName || name == "") {
		return
	}
	u.MRI = mri
	if u.Name = name; name == "" {
		u.Name = unknownName
	}
	b.umu.Lock()
	b.users[id] = u
	b.umu.Unlock()
	if b.sess != nil {
		b.sess.World.PutUser(b.user(u))
	}
}

// localZone is this computer's time zone, by name.
func localZone() string {
	if tz := time.Local.String(); tz != "Local" {
		return tz
	}
	// the system's own, by name where it says one
	if l, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(l, "zoneinfo/"); ok {
			return name
		}
	}
	raw, _ := os.ReadFile("/etc/timezone")
	_, off := time.Now().Zone()
	return zoneNamed(strings.TrimSpace(string(raw)), off)
}

// zoneNamed is name when it is a zone, or else one that is off seconds from UTC.
func zoneNamed(name string, off int) string {
	if _, err := time.LoadLocation(name); err == nil && name != "" {
		return name
	}
	if l, err := time.LoadLocation("America/Sao_Paulo"); err == nil {
		if _, there := time.Now().In(l).Zone(); there == off {
			return l.String()
		}
	}
	if off%3600 != 0 { // India, and a few others
		for _, z := range slices.Sorted(maps.Values(windowsZones)) {
			if l, err := time.LoadLocation(z); err == nil {
				if _, there := time.Now().In(l).Zone(); there == off {
					return z
				}
			}
		}
	}
	if h := off / 3600; h != 0 {
		return fmt.Sprintf("Etc/GMT%+d", -h) // these count the other way
	}
	return "Etc/UTC"
}

// Keep restores the viewer's settings from path and saves them there.
//
// It reports whether what is there is another account's, which is left out.
func (b *Bridge) Keep(path string) (others bool) {
	_, off := time.Now().Zone()
	tz := localZone()
	w := b.sess.World
	w.SetPrefs(map[string]any{"time24": true, "tz": tz, "tz_offset": off, "dnd_enabled": false, "frecency": "", "emoji_use": "", "huddles_play_music_when_last": true})
	b.statePath = path
	mine := OwnState(path, b.tenant.Self) // set aside when another account signed in
	raw, err := os.ReadFile(path)
	if err == nil {
		var of struct{ Owner string }
		if json.Unmarshal(raw, &of) == nil && of.Owner != "" && of.Owner != b.tenant.Self {
			others = true
			if err := os.Rename(path, OwnState(path, of.Owner)); err != nil {
				log.Printf("teams: preferências: %v", err)
				b.statePath = mine // never over the other's
			}
		}
	}
	if others || errors.Is(err, os.ErrNotExist) {
		if raw, err = os.ReadFile(mine); err == nil && b.statePath != mine {
			if err := os.Rename(mine, path); err != nil {
				b.statePath = mine
			}
		}
	}
	if err == nil {
		err = w.Restore(raw)
		b.saved = raw
		w.SetSections(b.sections()) // where the viewer put them is in there
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("teams: preferências: %v", err)
	}
	if w.Pref(ownLanguage) == nil { // before 0.7.19 it was English for everybody, chosen or not
		w.SetPrefs(map[string]any{"locale": i18n.Nearest(systemLanguage()), ownLanguage: true})
	}
	return others
}

// ownLanguage marks settings whose language is the person's: the system's, or
// the one they chose since.
const ownLanguage = "tack_language"

var systemLanguage = desktop.Language

// OwnState is where the settings of path wait while another account is in.
func OwnState(path, owner string) string {
	h := sha256.Sum256([]byte(owner))
	return strings.TrimSuffix(path, ".json") + "-" + hex.EncodeToString(h[:6]) + ".json"
}

// save writes the settings when they changed.
func (b *Bridge) save() {
	b.saveMu.Lock()
	defer b.saveMu.Unlock()
	if b.statePath != "" {
		if err := b.sess.World.StoreFiles(); err != nil {
			log.Printf("teams: arquivos de rascunhos: %v", err)
		}
	}
	raw, err := b.sess.World.State(b.tenant.Self)
	if b.statePath == "" || err != nil {
		return
	}
	if bytes.Equal(raw, b.saved) {
		b.sess.World.TidyFiles()
		return
	}
	tmp := b.statePath + ".tmp"
	if err = os.WriteFile(tmp, raw, 0o600); err == nil {
		err = os.Rename(tmp, b.statePath)
	}
	if err != nil {
		log.Printf("teams: preferências: %v", err)
		return
	}
	b.saved = raw
	b.sess.World.TidyFiles()
}

// Focus tells the bridge whether the viewer is looking: what nobody looks at
// is read less often.
func (b *Bridge) Focus(on bool) {
	b.mu.Lock()
	was := b.focused
	b.focused = on
	b.mu.Unlock()
	if on {
		b.touch()
	}
	if on && !was {
		b.hurry()
	}
}

// Follow keeps the workspace up to date until ctx ends: often on its own,
// rarely while Realtime's socket is up.
func (b *Bridge) Follow(ctx context.Context) {
	b.mu.Lock()
	b.focused = true
	b.mu.Unlock()
	failed := time.Duration(0)
	var out outage
	var cut marooned
	var openAt, seenAt, beatAt, looseAt, cardsAt, unsentAt time.Time
	emojiAt := time.Now() // Belongings has just read them
	listedAt := time.Now()
	for {
		b.mu.Lock()
		wait := 12 * time.Second
		if b.focused {
			wait = 4 * time.Second
		}
		if b.live.isUp() { // Teams tells: this only catches what got lost
			wait = time.Minute
		}
		focused := b.focused
		b.mu.Unlock()
		for _, at := range []time.Time{b.sess.World.NextStatus(), b.sess.World.NextVisitEnd()} {
			if left := time.Until(at); left > 0 { // what Teams refused waits for its turn
				wait = min(wait, left)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-b.wake:
		case <-time.After(max(wait, failed)):
		}
		now := time.Now()
		up := b.live.isUp()
		refresh := focused && now.Sub(openAt) > 20*time.Second
		if refresh {
			openAt = now
		}
		err := b.poll(ctx, refresh)
		reached := err
		if errors.As(err, new(oneConv)) { // the list came: Teams answers
			reached = nil
		}
		if out.tell(now, reached) && ctx.Err() == nil {
			b.reached(out)
		}
		if cut.tell(now, reached) {
			go func() { cut.seen(b.rescue(ctx)) }()
		}
		if reached == nil {
			changed, refused := b.sess.World.StartStatus(now)
			if b.sess.World.EndVisits(now) || changed {
				b.save()
			}
			if now.Sub(unsentAt) > time.Minute {
				unsentAt = now
				b.unsent(ctx)
			}
			if refused != "" {
				b.notice(say("Teams didn't take the status you scheduled: ", "O Teams não aceitou o status que você agendou: ") + refused)
			}
		}
		if reached == nil && focused {
			b.lookAtThreads(ctx, now)
		}
		if reached == nil && focused && now.Sub(cardsAt) > time.Minute {
			cardsAt = now
			b.reconsider(ctx)
			b.newFaces(ctx, now)
		}
		seen := now.Sub(seenAt)
		if reached == nil && (focused && (seen > time.Minute && !up || seen > 15*time.Minute) || seen > owedAgain && b.owesFree()) {
			seenAt = now
			if e := b.presences(ctx); e != nil {
				log.Printf("teams: %v", e)
				seenAt = now.Add(10 * time.Minute) // not essential: try again much later
			}
		}
		if reached == nil && focused && (now.Sub(listedAt) > 30*time.Minute || now.Sub(listedAt) > time.Minute && b.backByNow()) { // names, and what was shown or hidden elsewhere
			listedAt = now
			b.refreshChannels(ctx)
			b.Tags(ctx)
		}
		if reached == nil && focused && b.sectionsAreOld() {
			b.readSections(ctx)
		}
		if reached == nil && focused && now.Sub(emojiAt) > time.Hour { // one somebody else made
			emojiAt = now
			b.loadEmoji(ctx)
		}
		if now.Sub(beatAt) > 4*time.Minute {
			beatAt, looseAt = now, now
			if reached == nil {
				b.keepFocus()
			}
			b.sess.World.Beat()
			b.save()
			b.snap()
		}
		if now.Sub(looseAt) > time.Minute && b.sess.World.LooseFiles() { // a clip that was just recorded can't be made again
			looseAt = now
			b.save()
		}
		switch {
		case err == nil:
			if failed > 0 {
				log.Print("teams: atualização voltou ao normal")
				if b.onSignedIn != nil {
					b.onSignedIn()
				}
			}
			failed = 0
		case ctx.Err() != nil:
			return
		default:
			longest := 2 * time.Minute
			if focused && unanswered(err) { // the network may be back at any time, and they are waiting
				longest = 20 * time.Second
			}
			failed = min(max(failed*2, 8*time.Second), longest)
			log.Printf("teams: %v (nova tentativa em %s)", err, failed)
			// once Teams web moved to the sign-in, there is no page of Teams
			if (errors.Is(err, errSignIn) || errors.Is(err, errNoPage)) && b.onSignIn != nil {
				b.onSignIn()
			}
		}
	}
}

// unanswered reports whether err is Teams not being reached at all, rather than
// what it answered.
func unanswered(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errOffline) || errors.Is(err, errNoLoad) || errors.Is(err, errClosed) || isStatus(err, 0)
}

// oneConv is what went wrong with one conversation while the others came.
type oneConv struct{ error }

func (e oneConv) Unwrap() error { return e.error }

// outageAfter is how long Teams has to be silent to be said to be: what a
// network takes to be back after a sleep is nothing to tell.
const outageAfter = 20 * time.Second

// outage is what the viewer was told about Teams not answering. The app's own
// connection, to this process, never drops: without it what is on screen gets
// old with nothing said.
type outage struct {
	since        time.Time // the first try, in a row, that didn't work
	down, signIn bool      // as told
}

// outageListener is who is told of an outage, and what they were last told.
type outageListener struct {
	mu   sync.Mutex
	last outage
	to   func(down bool, signIn func())
}

// Reach has to told when Teams stops answering and when it answers again, and
// now if it isn't. signIn, when only the viewer can change that, brings Teams'
// sign-in up.
func (b *Bridge) Reach(to func(down bool, signIn func())) {
	b.outages.mu.Lock()
	defer b.outages.mu.Unlock()
	b.outages.to = to
	if b.outages.last.down {
		b.outages.say(b.askSignIn)
	}
}

func (b *Bridge) reached(o outage) {
	b.outages.mu.Lock() // held while it is told: what comes last is what stays
	defer b.outages.mu.Unlock()
	b.outages.last = o
	b.outages.say(b.askSignIn)
}

func (l *outageListener) say(signIn func()) {
	if l.to == nil {
		return
	}
	if !l.last.signIn {
		signIn = nil
	}
	l.to(l.last.down, signIn)
}

// Arriving tells how a try to connect at the start ended, while what is on
// screen is what was kept.
func (b *Bridge) Arriving(err error) {
	if err == nil {
		b.reached(outage{})
		return
	}
	b.reached(outage{down: true, signIn: errors.Is(err, ErrShut) || errors.Is(err, errSignIn)})
}

// tell takes how a try begun at begun ended, and reports whether what the
// viewer was told changes.
func (o *outage) tell(begun time.Time, err error) bool {
	was := *o
	signIn := errors.Is(err, errSignIn) || errors.Is(err, errNoPage)
	switch {
	case err == nil:
		*o = outage{}
	case !signIn && !unanswered(err): // it did answer
		o.since, o.down, o.signIn = time.Time{}, false, false
	default:
		if o.since.IsZero() {
			o.since = begun
		}
		o.down = o.down || time.Since(o.since) >= outageAfter
		o.signIn = o.down && signIn
	}
	return o.down != was.down || o.signIn != was.signIn
}

// presences refreshes who is available, among the people of the DMs.
func (b *Bridge) presences(ctx context.Context) error {
	var ask []string
	b.readOwn(ctx)
	b.umu.RLock()
	for _, u := range b.users {
		if strings.HasPrefix(u.MRI, "8:orgid:") && u.MRI != b.tenant.Self {
			ask = append(ask, u.MRI)
		}
	}
	b.umu.RUnlock()
	got, err := b.remote.presence(ctx, ask)
	for mri, p := range got {
		b.setNote(mri, p)
		b.setPresence(mri, p.State, p.Quiet)
	}
	go b.findBacks(ctx, got) // the messages don't wait for it
	return err
}

// loadMembers reads a channel's people when something asks for them.
func (b *Bridge) loadMembers(ch string) ([]string, bool) {
	conv, ok := b.convOf(ch)
	if !ok || !strings.HasPrefix(ch, "C") {
		return nil, false
	}
	b.mu.Lock()
	fresh := time.Since(b.rosters[ch]) < 10*time.Minute
	b.rosters[ch] = time.Now()
	b.mu.Unlock()
	if fresh {
		return nil, false
	}
	mris, err := b.remote.members(b.ctx, conv)
	if err != nil {
		log.Printf("teams: %v", err)
	}
	if len(mris) == 0 {
		return nil, false
	}
	b.introduce(mris)
	ids := b.userIDs(mris)
	b.link(ch, conv, ids)
	return ids, true
}

// managers are who manages a channel: the owners of its team, or its own when
// it is private or shared.
func (b *Bridge) managers(ch string) []string {
	c, t, ok := b.channel(ch)
	if !ok {
		return nil
	}
	of := t.ID
	if c.Private || c.Shared {
		of = c.ID
	}
	mris, err := b.remote.owners(b.ctx, of)
	if err != nil {
		log.Printf("teams: %v", err)
	}
	if len(mris) == 0 {
		return nil
	}
	if c.Private {
		b.learnRole(ch, mris)
	}
	b.introduce(mris)
	return b.userIDs(mris)
}

// introduce adds the people of mris that aren't known yet.
func (b *Bridge) introduce(mris []string) {
	var ask []string
	for _, m := range mris {
		if _, known := b.person(b.userID(m)); !known || b.nameless(m) {
			ask = append(ask, m)
		}
	}
	if len(ask) == 0 {
		return
	}
	got, err := b.remote.profiles(b.ctx, ask)
	if err != nil {
		log.Printf("teams: %v", err)
	}
	b.mu.Lock()
	for _, m := range ask {
		b.asked[m] = err == nil // one it doesn't name isn't asked about at every event
	}
	b.mu.Unlock()
	for _, m := range ask {
		b.meet(m, got[m].Name)
		if u, ok := got[m]; ok {
			b.umu.Lock()
			b.users[b.userID(m)] = u
			b.umu.Unlock()
			b.sess.World.PutUser(b.user(u))
		}
	}
}

// begin brings a chat that started after the app did.
func (b *Bridge) begin(ctx context.Context, conv string) (string, bool) {
	ch, ok, _ := b.started(ctx, conv)
	return ch, ok
}

// started is begin; err says it may work the next time.
func (b *Bridge) started(ctx context.Context, conv string) (string, bool, error) {
	b.mu.Lock()
	skip := b.skip[conv]
	b.skip[conv] = true
	b.mu.Unlock()
	if skip || strings.HasPrefix(conv, "48:") || !strings.HasSuffix(conv, "@thread.v2") && !strings.HasSuffix(conv, "@unq.gbl.spaces") {
		if !skip && threadConv.MatchString(conv) { // a channel's list says what it is
			b.refreshChannels(ctx)
			if ch, ok := b.idOf(conv); ok {
				return ch, true, nil
			}
		}
		return "", false, nil
	}
	raw, err := b.remote.oneChat(ctx, conv)
	if err != nil {
		log.Printf("teams: %v", err)
		if isStatus(err, 400) || isStatus(err, 403) || isStatus(err, 404) {
			return "", false, nil
		}
		b.mu.Lock()
		delete(b.skip, conv)
		b.mu.Unlock()
		return "", false, err
	}
	chat, ok := raw.chat(b.tenant.Self)
	if !ok || chat.ID != conv {
		return "", false, nil
	}
	chat.Open = !chat.Left
	b.introduce(chat.Members)
	c := b.conversation(chat)
	read := ""
	if h := int64(raw.Horizon.OriginalArrivalTime); h > 0 {
		read, _ = slackTS(strconv.FormatInt(h, 10))
	}
	b.chatIs(chat) // for the next start
	b.sess.World.AddConv(c, read)
	return c.ID, true, nil
}

func (b *Bridge) poll(ctx context.Context, refreshOpen bool) (err error) {
	b.mu.Lock()
	// by the clock on the wall: the other one stops while the Mac sleeps
	all := b.behind || time.Now().Round(0).Sub(b.polledAt) > longGap
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.behind = err != nil; err == nil {
			b.polledAt = time.Now().Round(0)
		}
		b.mu.Unlock()
	}()
	b.mu.Lock()
	again := b.unsure // what was left for this one: the whole list, changed or not
	b.unsure = false
	b.mu.Unlock()
	begun := time.Now()
	recent, err := b.remote.recent(ctx, all || again)
	if err != nil {
		return err
	}
	b.mu.Lock()
	open, first := b.open, !b.polled
	b.polled = true
	b.mu.Unlock()
	if all && !first { // what rang meanwhile
		if err := b.readCallLog(ctx); err != nil {
			log.Printf("teams: registro de chamadas: %v", err)
		}
	}
	refreshed := false
	var failed error
	for _, c := range recent {
		ch, ok := b.idOf(c.ID)
		if !ok {
			if first { // older than the app: left out on purpose
				continue
			}
			var err error
			if ch, ok, err = b.started(ctx, c.ID); !ok {
				if err != nil {
					failed = oneConv{err}
				}
				continue
			}
		}
		if b.hiddenChannel(ch) {
			continue
		}
		st := b.state(ch)
		st.mu.Lock()
		// a conversation outside the first list is new to it, not old news
		// (at the start, only what came since the app opened)
		fresh := c.Last.ID > st.newest && !(first && st.newest == "" && c.Last.ID < b.bornAt)
		if !fresh && c.Last.ID > st.newest {
			st.newest = c.Last.ID
		}
		st.mu.Unlock()
		if fresh {
			if err := b.bring(ctx, ch, c.ID, &c); err != nil {
				if ctx.Err() != nil {
					return err
				}
				failed = oneConv{err} // the others still come; this one is asked for again
				continue
			}
			refreshed = refreshed || ch == open
		}
		b.settled(ch, c)
		b.readAsThere(ch, c, begun)
	}
	if conv := b.teamsConv(open); refreshOpen && !refreshed && conv != "" { // edits and reactions
		if err := b.bring(ctx, open, conv, nil); err != nil {
			return oneConv{err}
		}
	}
	b.live.mu.Lock() // changes that couldn't be read when they were told
	for conv, ids := range b.live.edits {
		if len(ids) > 0 {
			b.live.changed[conv] = true
		}
	}
	waiting := len(b.live.changed) > 0
	b.live.mu.Unlock()
	if waiting {
		b.live.poke()
	}
	return failed
}

// oldNews is how long ago a message was written for it not to ring, when it comes after
// that long without Teams.
const oldNews = 10 * time.Minute

// bygone is up to where a conversation's messages are old news as they come: they count,
// and don't ring, as what comes in Slack while the computer sleeps.
type bygone struct {
	read string // the viewer read up to here on another device; an answer has its thread's own
	old  string // written up to here, long ago
}

// heardOf is that for what comes now. c is the conversation in Teams' list, when it is known.
func (b *Bridge) heardOf(c *rawConversation) (h bygone) {
	b.mu.Lock()
	away := time.Now().Round(0).Sub(b.polledAt) > oldNews
	b.mu.Unlock()
	if away {
		h.old = strconv.FormatInt(time.Now().Add(-oldNews).UnixMilli(), 10)
	}
	if c != nil {
		var back bool
		if h.read, back = marked(c.Properties.Bookmark); !back {
			h.read, _, _ = strings.Cut(c.Properties.Horizon, ";")
		}
	}
	return h
}

func (h bygone) before(id string, reply bool) bool { return id <= h.old || !reply && id <= h.read }

func (b *Bridge) sync(ch string, raws []rawMessage) (failed error) {
	return b.syncHeard(ch, raws, bygone{})
}

// syncHeard is sync, without a sound for what is old news by h.
func (b *Bridge) syncHeard(ch string, raws []rawMessage, h bygone) (failed error) {
	st := b.state(ch)
	st.mu.Lock()
	since := st.newest
	st.mu.Unlock()
	later := map[string]bool{}
	for _, raw := range raws {
		if raw.ID > since {
			later[raw.ID] = true
		}
	}
	b.presents(raws)
	seen, pinned, over, moved := map[string]bool{}, (*rawMessage)(nil), began(raws), false
	var ms []slack.Message
	lost := map[string]bool{} // threads answered here whose first message isn't here
	for _, raw := range raws {
		if seen[raw.ID] {
			continue
		}
		seen[raw.ID] = true
		if raw.MessageType == pinsNotice && later[raw.ID] && pinned == nil { // the newest
			pinned = &raw
		}
		moved = moved || later[raw.ID] && (raw.MessageType == "ThreadActivity/AddMember" || raw.MessageType == "ThreadActivity/DeleteMember")
		if over[raw.ID] {
			continue
		}
		m, root, deleted, ok := b.translate(raw)
		switch {
		case deleted:
			b.sess.World.Remove(ch, m.TS)
		case ok:
			if root != "" && !b.sess.World.Has(ch, root) {
				lost[root] = true
			}
			m.ThreadTS = root
			m.NoNotifications = h.before(raw.ID, root != "")
			ms = append(ms, m)
			with := b.alongsideIn(raw, m)
			slices.Reverse(with) // oldest first is from the end
			ms = append(ms, with...)
		}
	}
	for _, m := range ms {
		if m.ThreadTS == "" {
			delete(lost, m.TS) // it comes with its answers
		}
	}
	for root := range lost {
		err := b.readThread(ch, b.teamsConv(ch), teamsID(root), later)
		if err == nil {
			continue
		}
		if !isStatus(err, 400) && !isStatus(err, 403) && !isStatus(err, 404) {
			failed = err // it may come next time
		}
		ms = slices.DeleteFunc(ms, func(m slack.Message) bool { return m.ThreadTS == root })
	}
	for i := len(ms) - 1; i >= 0; i-- { // oldest first
		b.sess.World.Sync(ch, ms[i])
	}
	b.dropBegan(ch, over)
	if pinned != nil {
		go b.repin(ch, *pinned)
	}
	if moved {
		b.forgetRolls()
	}
	if moved && strings.HasPrefix(ch, "G") { // who rings, who may open a document and who is listed go by it
		go b.recount(ch)
	}
	return failed
}

// bring stores what is new in a conversation, however much came since the
// last message stored. c is the conversation in Teams' list, when that is known. What
// was seen moves on only once everything is stored: after a failure the same
// messages are asked for again, and storing one twice changes nothing.
func (b *Bridge) bring(ctx context.Context, ch, conv string, c *rawConversation) error {
	var last *rawMessage
	if c != nil {
		last = &c.Last
	}
	st := b.state(ch)
	st.turn.Lock()
	defer st.turn.Unlock()
	st.mu.Lock()
	done, since := st.done, st.newest
	st.just = nil // what this read brings, for changed
	st.mu.Unlock()
	if last != nil && last.ID <= since {
		return nil // came while this one waited
	}
	var raws []rawMessage
	switch {
	case !done && since == "" && last != nil:
		raws = []rawMessage{*last}
	default:
		size := 20
		if !done { // the rest comes when the viewer opens it
			size = 5
		}
		all, err := b.missed(ctx, conv, since, size)
		if err != nil {
			return err
		}
		for _, m := range all {
			if done || m.ID > since && (since != "" || len(raws) == 0) {
				raws = append(raws, m)
			}
		}
	}
	if len(raws) == 0 {
		return nil
	}
	newest := since
	for _, m := range raws {
		newest = max(newest, m.ID)
	}
	if newest > since {
		b.sess.World.OpenConv(ch)
	}
	if err := b.syncHeard(ch, raws, b.heardOf(c)); err != nil {
		return err
	}
	b.regrouped(ch, conv, raws, since)
	if done {
		b.archive.add(conv, raws, false)
	}
	st.mu.Lock()
	st.newest = max(st.newest, newest)
	for _, m := range raws {
		st.just = append(st.just, m.ID)
	}
	st.mu.Unlock()
	return nil
}

// missed are a conversation's last messages, back to the one with id since.
func (b *Bridge) missed(ctx context.Context, conv, since string, size int) ([]rawMessage, error) {
	var out []rawMessage
	target := b.remote.messagesURL(conv, "", size)
	for n := 0; ; n++ {
		if n == missedPages {
			log.Printf("teams: mais de %d mensagens novas numa conversa; as mais antigas ficaram de fora", len(out))
			return out, nil
		}
		p, err := b.remote.messages(ctx, target)
		if err != nil {
			return nil, err
		}
		out = append(out, p.messages...)
		if since == "" || p.older == "" || len(p.messages) == 0 {
			return out, nil
		}
		for _, m := range p.messages {
			if m.ID <= since {
				return out, nil
			}
		}
		if target = p.older; n == 0 { // a night of alerts: bigger pages, from the start
			target, out = b.remote.messagesURL(conv, "", missedSize), nil
		}
	}
}

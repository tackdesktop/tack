package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/emoji"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
)

// Bridge serves a tenant to Clack as a Slack workspace.
type Bridge struct {
	tenant Tenant
	base   string

	umu        sync.RWMutex
	users      map[string]User   // Slack id -> Teams user (umu)
	convs      map[string]string // Slack id -> Teams conversation id
	byConv     map[string]string // and back
	members    map[string][]string
	chans      map[string]channelInfo
	dropped    map[string]time.Time // channels left or deleted here: Teams' id -> when (umu)
	onRights   func(ch string)      // told of the channels where the viewer may do something else now (umu)
	chanMu     sync.Mutex           // one refreshChannels at a time
	birth      sync.RWMutex         // held while Teams makes a chat begun here, until its id is known to be that one's
	relabels   sync.Mutex
	said       bool                      // the language of what is shown: Portuguese
	unhook     func()                    // of the language's changes
	fileMu     sync.Mutex                // one change of the sections at a time
	placing    sync.Mutex                // and one of their order (section_order.go); before fileMu
	joins      map[string]string         // Slack id -> its meeting's link
	coded      map[meetingCode]meetingAt // where the meetings opened by code are (umu)
	emojiByHex map[string]string
	hexByEmoji map[string]string
	emotions   *emotionTable

	sess *demo.Session
	// OpenCall opens a call or a meeting ("" is Teams web, where one is
	// ringing); WarmCall loads Teams web before it is needed.
	OpenCall func(string)
	// StartCall starts conversation ch's call in the app's window, or does
	// otherwise when that isn't possible now.
	StartCall func(ch string, otherwise func())
	WarmCall  func()
	ringing   ringing
	lines     lines
	huddles   huddleRows
	underways underways
	// Outgoing gets every request the bridge would send to Teams.
	outgoing func(method, path string, body any)
	// reply lets the made-up tenant answer the viewer.
	reply func(ch string, m slack.Message)

	snapPath  string // the list for the next start
	statePath string // where the viewer's settings are kept
	saveMu    sync.Mutex
	saved     []byte

	// remote is the real Teams; nil for the made-up tenant.
	remote     *Remote
	ctx        context.Context
	outages    outageListener
	onSignIn   func()        // Teams asks the viewer to sign in again
	askSignIn  func()        // brings its window up now, for who asked
	signInUp   chan struct{} // it is up because they asked
	starting   sync.Mutex    // Start
	onSignedIn func()        // and answers once more

	media1    sync.Mutex             // guards pics, inlined, storage, sites, photos and org
	pics      map[string]string      // the pictures messages showed: key -> URL
	inlined   map[string]inlineFile  // and those kept in SharePoint (inline.go)
	storage   map[string]*storedSlot // what it says of them, by their link
	sites     map[string]*siteState  // those the sign-in gave no way into
	sentClips map[string]*sentClip   // the clips just sent, until they can be had (videoclip.go)
	looking   sync.Mutex             // reconsider
	photos    map[string]*photoSlot
	redrawn   sync.Map          // user id -> *atomic.Int32: how many times their picture changed
	org       map[string]string // the organisation's emoji: name -> Teams' key

	bookMu      sync.Mutex // one syncScheduled at a time
	booking     int        // the viewer's changes to what is scheduled, on their way (mu)
	bookTurn    int        // and how many there were (mu)
	mu          sync.Mutex
	own         own
	booked      map[string]booked      // drafts Teams will send
	sentOn      map[string]sentFile    // Slack id -> a file that one of them has there
	profiles    map[string]profileSlot // Slack id -> full profile
	notes       map[string]presence    // MRI -> status message
	backs       map[string]back        // MRI -> when they return (away.go)
	backing     atomic.Bool            // that is being looked up
	cal         calendar
	muted       map[string]bool        // conversation -> as Teams last said
	offers      []*gifOffer            // GIFs being chosen (gif.go)
	looked      map[string]*linkSlot   // links asked about, by address (linkpreview.go)
	zones       sync.Map               // zone by MRI (their_time.go)
	writingLink string                 // the link in what is being written
	rewrites    sync.Map               // conversation and ts -> *sync.Mutex (edit.go)
	rolls       map[string]roll        // who is in a channel or a team, for a minute (rolls.go)
	tagging     tagging                // the changes of groups (tag_edit.go)
	states      heard                  // how people are (await.go)
	shelves     map[string]*shelf      // channel -> its folder's files (shelf.go)
	roots       map[string]channelRoot // channel -> its folder (in_folder.go)
	docs        map[string]*docsFound  // what was asked -> the documents (mydocs.go)
	loads       map[string]*loaded
	archive     *Archive // nil: no messages on disk

	// app cards (card_actions.go), under media1
	acts            map[string]cardAct // what a button does, by its value
	botApps         map[string]string  // a bot's app
	pressed         map[string]bool    // clicks on their way
	forms           map[string]openedForm
	focused, polled bool
	behind          bool                     // the last poll left something out
	polledAt        time.Time                // the last one that didn't, by the wall clock
	doubt           map[string]string        // the client's id of the sends that may have arrived, or are on their way, by the try
	retry           map[string]string        // and those the client doesn't name, by what they say
	cited           map[string]slack.Message // those a draft answers that this run didn't read, none of it for one that is gone
	bornAt          string                   // when this started, as a message id
	wake            chan struct{}
	rosters         map[string]time.Time // channel -> when its people were read
	readTo          map[string]string    // how far Teams was told the viewer read
	reads           map[string]*reading  // what is being told (readmarks.go)
	unsure          bool                 // a list of conversations came in the middle of that
	threads         threadLook           // has its own lock
	skip            map[string]bool      // conversations looked at and left out
	live            *live
	WithAgent       bool   // start with the Claude app: set before Serve, then call Agent
	AgentDir        string // the Claude app's folder, for SetClaude
	agentHere       atomic.Bool
	ListenPath      string // the transcriber, when it isn't beside the app
	records         records
	callStore       *Archive // the transcripts; nil: they last until the app closes
	texts           clipTexts
	agent           agent
	asked           map[string]bool      // names looked up in the directory
	unborn          map[string][]string  // chats opened here that Teams doesn't have yet
	open            string               // the conversation opened last
	last            map[string]time.Time // conversation -> last call card, so clicks don't pile up
}

// appID is the bridge's own user: call links come from it.
const appID = "U0TEAMSAPP"

// New bridges a tenant held in memory.
func New(t Tenant, outgoing func(method, path string, body any)) *Bridge {
	if outgoing == nil {
		outgoing = func(string, string, any) {}
	}
	b := &Bridge{live: newLive(), acts: map[string]cardAct{}, botApps: map[string]string{}, pressed: map[string]bool{}, forms: map[string]openedForm{}, booked: map[string]booked{}, profiles: map[string]profileSlot{}, org: map[string]string{}, lines: lines{on: map[string]*line{}}, asked: map[string]bool{}, unborn: map[string][]string{}, tenant: t, users: map[string]User{}, convs: map[string]string{}, chans: map[string]channelInfo{}, byConv: map[string]string{}, loads: map[string]*loaded{}, wake: make(chan struct{}, 1), signInUp: make(chan struct{}, 1), rosters: map[string]time.Time{}, skip: map[string]bool{}, readTo: map[string]string{}, reads: map[string]*reading{}, ctx: context.Background(), members: map[string][]string{},
		emojiByHex: map[string]string{}, hexByEmoji: map[string]string{}, emotions: loadEmotions(), joins: map[string]string{}, coded: map[meetingCode]meetingAt{}, pics: map[string]string{}, photos: map[string]*photoSlot{}, outgoing: outgoing, last: map[string]time.Time{}}
	for _, u := range t.Users {
		b.users[b.userID(u.MRI)] = u
	}
	b.tagging.ended = map[string][]Tag{}
	b.doubt, b.retry = map[string]string{}, map[string]string{}
	b.bornAt = strconv.FormatInt(time.Now().UnixMilli(), 10)
	b.notes, b.muted, b.own.marks = map[string]presence{}, map[string]bool{}, map[string]string{}
	for _, e := range emoji.StandardList() {
		hex := strings.ToLower(emoji.StandardUnicode(e.Names[0]))
		if hex == "" {
			continue
		}
		b.emojiByHex[strings.TrimSuffix(hex, "-fe0f")] = e.Names[0]
		for _, n := range e.Names {
			b.hexByEmoji[n] = strings.TrimSuffix(hex, "-fe0f")
		}
	}
	return b
}

// Serve starts the workspace on ln, a loopback listener.
func (b *Bridge) Serve(ln net.Listener) error {
	c := demo.Custom{TeamName: b.tenant.Name, TeamDomain: b.tenant.Domain, Build: b.build, Images: b.image, OnCall: b.join, OnDecline: b.declined, Bookmarks: b.bookmarks, Shelf: b.onShelf, Planned: b.planned}
	if b.remote != nil {
		c.ReadOnly, c.Load, c.LoadThread, c.Members, c.Managers = !b.remote.write, b.load, b.loadThread, b.loadMembers, b.managers
		c.Pins = b.showPins
		c.Early, c.Unsearched = b.early, calConv
		if b.remote.write {
			c.OnActivityRead = b.activityRead
		}
		c.Remote, c.Search, c.Docs = b, b.Search, b.findDocs
		c.Rewrite = b.requote
		c.OnTyping, c.OnTickle = b.typed, b.touch
		c.FindPeople, c.Start = b.FindPeople, b.Start
		c.Local, c.OnAction = func(ch string) bool { return ch == agentConv }, b.clicked
		c.OnSubmit, c.OnForm = b.submitted, b.inForm
		if b.remote.write {
			c.Shortcuts, c.OnShortcut, c.Commands, c.OnCommand = b.shortcuts, b.shortcut, b.commands, b.command
		}
	} else {
		c.Rewrite, c.OnPost, c.OnReact, c.Docs = b.rewrite, b.onPost, b.onReact, fixtureDocs
	}
	c.GIFs, c.GIFFiles, c.Clips = b.findGIFs, b.gifFiles, b
	s, err := demo.StartCustom(ln, c, demo.Options{})
	if err != nil {
		return err
	}
	b.sess = s
	b.said = portuguese()
	b.unhook = i18n.OnChange(func() { go b.relabel() })
	b.levels()
	b.huddlesAre(b.tenant.Huddles)
	return nil
}

// relabel says in the interface's new language what was said in the old one.
func (b *Bridge) relabel() {
	if b.remote == nil {
		return
	}
	b.relabels.Lock()
	defer b.relabels.Unlock()
	if b.said == portuguese() {
		return
	}
	b.said = portuguese()
	w := b.sess.World
	if b.remote.write {
		cal, _ := b.calendarPeople()
		w.PutUser(cal)
	}
	w.SetSections(b.sections())
	b.redrawAgenda(time.Now())
	if b.remote.isOpen() { // what people are doing is in words too
		if err := b.presences(b.ctx); err != nil {
			log.Printf("teams: %v", err)
		}
	}
}

func (b *Bridge) Close() {
	b.unhook()
	b.closeAgent()
	b.dropClips()
	b.save() // the process may not live through the wait
	bye, cancel := context.WithTimeout(context.Background(), lastWords)
	defer cancel()
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		b.leaveDevice(bye)
	}()
	defer func() { <-gone }()
	if n := b.sess.World.Settle(lastWords); n > 0 {
		log.Printf("teams: %d mensagens sem resposta ao fechar: ficam como rascunho", n)
	}
	b.save()
	b.snap()
	b.archive.Flush()
	b.sess.Close()
}

// Session is the workspace being served.
func (b *Bridge) Session() *demo.Session { return b.sess }

func (b *Bridge) person(id string) (User, bool) {
	b.umu.RLock()
	defer b.umu.RUnlock()
	u, ok := b.users[id]
	return u, ok
}

func (b *Bridge) nameOf(id string) string {
	u, _ := b.person(id)
	return u.Name
}

func (b *Bridge) build(base string) (*demo.Workspace, error) {
	b.base = base
	ws := &demo.Workspace{Now: time.Now(), Base: base, History: map[string][]slack.Message{},
		Replies: map[string]map[string][]slack.Message{}, Pins: map[string][]string{}, Unread: map[string]demo.Unread{}, Emoji: map[string]string{}}
	var everyone []string
	for _, u := range b.tenant.Users {
		su := b.user(u)
		ws.Users = append(ws.Users, su)
		if u.MRI == b.tenant.Self {
			ws.Self = su
		}
		everyone = append(everyone, su.ID)
	}
	if ws.Self.ID == "" {
		return nil, fmt.Errorf("teams: the viewer %q isn't among the tenant's users", b.tenant.Self)
	}
	app := b.user(User{Name: "Microsoft Teams", Title: tr("Ponte do Teams")})
	app.ID, app.Name, app.IsBot = appID, "teams", true
	b.setAvatar(&app)
	ws.Users = append(ws.Users, app)

	names := channelNames(b.tenant.Teams)
	for i, t := range b.tenant.Teams {
		for _, c := range t.Channels {
			members := everyone
			if b.remote != nil {
				members = []string{demo.SelfID} // until the channel is opened (loadMembers)
			}
			if c.Members != nil {
				members = b.userIDs(c.Members)
			}
			conv := b.channelConv(t, c, names[c.ID], members)
			ws.Convs = append(ws.Convs, conv)
			b.link(conv.ID, c.ID, members)
			b.setChannel(conv.ID, func(info *channelInfo) { *info = channelInfo{c, i} })
			if err := b.history(ws, conv.ID, c.ID); err != nil {
				return nil, err
			}
		}
	}
	for _, c := range b.tenant.Chats {
		conv := b.conversation(c)
		ws.Convs = append(ws.Convs, conv)
		if err := b.history(ws, conv.ID, c.ID); err != nil {
			return nil, err
		}
	}
	if b.remote != nil {
		u, c := b.calendarPeople()
		ws.Users, ws.Convs = append(ws.Users, u), append(ws.Convs, c)
		if ws.History == nil {
			ws.History = map[string][]slack.Message{}
		}
		first := waiting(time.Now())
		ws.History[calConv], ws.Unread[calConv] = []slack.Message{first}, demo.Unread{LastRead: first.TS}
		b.umu.Lock()
		b.users[calUser] = User{Name: tr("Calendário")}
		b.umu.Unlock()
	}
	b.agentHere.Store(b.remote != nil && b.WithAgent)
	if b.agentHere.Load() {
		u, c := b.agentPeople()
		ws.Users, ws.Convs = append(ws.Users, u), append(ws.Convs, c)
		b.umu.Lock()
		b.users[agentUser] = User{Name: "Claude"}
		b.umu.Unlock()
	}
	ws.Sections = b.sections()
	ws.Usergroups = b.groups()
	return ws, nil
}

// sections are the sidebar's: the viewer's own, the DMs, a team each and
// the meetings. Slack lists the viewer's own first; with a section per team
// that would bury the DMs. A team's with nothing in it isn't shown.
func (b *Bridge) sections() []demo.Section {
	return slices.DeleteFunc(b.arranged(b.everySection()), func(s demo.Section) bool {
		return s.Type == "standard" && len(s.Channels) == 0 && b.FixedSection(s.ID)
	})
}

// everySection is the sections before the viewer puts them anywhere, with those
// that are empty now, which have their place too.
func (b *Bridge) everySection() []demo.Section {
	filed := map[string]bool{} // a conversation is in one section
	var first, teams []demo.Section
	b.umu.RLock()
	folders, chats := b.tenant.Folders, b.tenant.Chats
	b.umu.RUnlock()
	apps, own := b.apps(), b.filedHere()
	for _, f := range folders {
		sec := demo.Section{ID: slackID("L", f.ID), Name: f.Name, Type: "standard"}
		if f.Favorites {
			sec.ID, sec.Name, sec.Type = starsID, "", "stars"
		}
		for _, id := range slices.Clone(apps) {
			if own[id] == sec.ID {
				sec.Channels, filed[id] = append(sec.Channels, id), true
				apps = slices.DeleteFunc(apps, func(x string) bool { return x == id })
			}
		}
		for _, c := range f.Convs {
			if id, ok := b.idOf(c); ok && !filed[id] {
				sec.Channels, filed[id] = append(sec.Channels, id), true
			}
		}
		first = append(first, sec)
	}
	// shown while the viewer is in a channel for a while
	first = append(first, demo.Section{ID: "L0TEAMSTEMP0", Type: "temporary_channels"}, demo.Section{ID: "L0TEAMSDMS00", Type: "direct_messages"})
	if b.remote != nil { // over the others: under a long list nobody finds the calendar
		first = append([]demo.Section{{ID: "L0TEAMSAPPS00", Type: "recent_apps", Channels: apps}}, first...)
	}
	rest := func(sec demo.Section, convs []string) {
		for _, c := range convs {
			if id, ok := b.idOf(c); ok && !filed[id] {
				sec.Channels = append(sec.Channels, id)
			}
		}
		teams = append(teams, sec)
	}
	for i, t := range b.tenant.Teams {
		var shown []string
		for _, c := range t.Channels {
			if !c.Hidden {
				shown = append(shown, c.ID)
			}
		}
		rest(demo.Section{ID: b.sectionOf(i), Name: t.Name, Type: "standard"}, shown)
	}
	var meetings []string
	for _, c := range chats {
		if c.Meeting {
			meetings = append(meetings, c.ID)
		}
	}
	rest(demo.Section{ID: meetingsID, Name: tr("Reuniões"), Type: "standard"}, meetings)
	return append(append(first, teams...), demo.Section{ID: channelsID, Type: "channels"})
}

// conversation is a chat as a DM or a group DM.
func (b *Bridge) conversation(c Chat) slack.Conversation {
	members := b.userIDs(c.Members)
	conv := slack.Conversation{IsOpen: c.Open || b.remote == nil, ContextTeamID: demo.TeamID, Created: c.Created}
	if c.oneOnOne() {
		conv.ID, conv.IsIM = slackID("D", c.ID), true
		conv.User = b.userID(c.other(b.tenant.Self))
	} else {
		conv.ID, conv.IsMPIM, conv.IsGroup, conv.IsPrivate, conv.IsMember = slackID("G", c.ID), true, true, true, true
		id, ok := b.idOf(c.ID)
		if !ok { // Teams tells of a new one before it has answered who made it
			b.birth.RLock()
			id, ok = b.idOf(c.ID)
			b.birth.RUnlock()
		}
		if ok { // made here, before Teams had given it one (born)
			conv.ID = id
		}
		conv.Members, conv.NumMembers = members, len(members)
		var names []string
		for _, m := range members {
			names = append(names, slug(b.nameOf(m)))
		}
		conv.Name = "mpdm-" + strings.Join(names, "--") + "-1"
		if c.Topic != "" { // Slack's named group DMs
			conv.Name = c.Topic
			conv.Properties = json.RawMessage(`{"has_custom_mpdm_name":true}`)
		}
	}
	b.link(conv.ID, c.ID, members)
	if c.Join != "" {
		b.umu.Lock()
		b.joins[conv.ID] = c.Join
		b.umu.Unlock()
	}
	return conv
}

// link remembers which Teams conversation a Slack id stands for.
func (b *Bridge) link(id, conv string, members []string) {
	b.umu.Lock()
	b.convs[id], b.byConv[conv], b.members[id] = conv, id, members
	b.umu.Unlock()
}

func (b *Bridge) convOf(id string) (string, bool) {
	b.umu.RLock()
	defer b.umu.RUnlock()
	c, ok := b.convs[id]
	return c, ok
}

func (b *Bridge) idOf(conv string) (string, bool) {
	b.umu.RLock()
	defer b.umu.RUnlock()
	id, ok := b.byConv[conv]
	return id, ok
}

func (b *Bridge) userIDs(mris []string) []string {
	var out []string
	for _, m := range mris {
		out = append(out, b.userID(m))
	}
	return out
}

func (b *Bridge) user(u User) slack.User {
	first, last, _ := strings.Cut(u.Name, " ")
	tz, off := b.theirClock(u.MRI)
	presence, status, statusEmoji := presenceOf(u.Presence)
	su := slack.User{ID: b.userID(u.MRI), TeamID: demo.TeamID, Name: slug(u.Name), RealName: u.Name, Presence: presence, TZ: tz, TZOffset: off,
		Updated: time.Now().Unix(), Profile: slack.Profile{Title: u.Title, Email: u.Email, RealName: u.Name,
			FirstName: first, LastName: last, StatusText: status, StatusEmoji: statusEmoji, Team: demo.TeamID, Fields: json.RawMessage(`{}`)}}
	if strings.HasPrefix(u.MRI, "28:") { // an app: its conversation is under Apps, and it is in no list of people
		su.IsBot, su.Profile.BotID = true, slackID("B", u.MRI)
	}
	b.setAvatar(&su)
	return su
}

// presenceOf is a Teams availability as Slack's dot and status.
func presenceOf(p string) (presence, status, statusEmoji string) {
	switch p {
	case "Available", "AvailableIdle":
		return "active", "", ""
	case "Busy", "BusyIdle":
		return "active", tr("Ocupado"), ":red_circle:"
	case "BeRightBack":
		return "away", tr("Volto logo"), ":hourglass_flowing_sand:"
	case "InAMeeting", "InAConferenceCall":
		return "active", tr("Em reunião"), ":spiral_calendar_pad:"
	case "InACall":
		return "active", tr("Em um huddle"), ":telephone_receiver:"
	case "Presenting":
		return "active", tr("Apresentando"), ":no_entry:"
	case "DoNotDisturb":
		return "active", tr("Não incomodar"), ":no_entry:"
	}
	return "away", "", "" // away, offline, or nobody told
}

func (b *Bridge) setAvatar(u *slack.User) {
	// 2: apps have pictures now, and the client keeps what an address showed
	again := ""
	if n, ok := b.redrawn.Load(u.ID); ok {
		again = fmt.Sprint(" ", n.(*atomic.Int32).Load())
	}
	version := slackID("", "2"+u.RealName+again)
	img := func(px int) string {
		return fmt.Sprintf("%simg/teams/avatar/%s/%s-%d.png", b.base, u.ID, version, px)
	}
	p := &u.Profile
	p.Image24, p.Image32, p.Image48, p.Image72, p.Image192, p.Image512, p.ImageOriginal = img(24), img(32), img(48), img(72), img(192), img(512), img(512)
	p.IsCustomImage, p.AvatarHash = true, version
}

// message translates one Teams message. ok is false for the kinds that
// aren't shown.
func (b *Bridge) message(m Message) (out slack.Message, ok bool, err error) {
	ts, err := slackTS(m.ID)
	if err != nil {
		return out, false, err
	}
	out = slack.Message{Type: "message", TS: ts, User: b.userID(mriOf(m.From))}
	if m.Event != "" {
		out.Subtype = m.Event
		switch m.Event {
		case "channel_join":
			out.Text = "<@" + out.User + tr("> entrou")
			if who, known := b.person(b.userID(m.by)); known && who.Name != unknownName && m.by != m.From && strings.HasPrefix(m.by, "8:") {
				out.Inviter = b.userID(m.by)
			}
		case "channel_leave":
			out.Text = "<@" + out.User + tr("> saiu")
		case "channel_purpose":
			out.Purpose = escape(m.Content)
			out.Text = say("set the channel description: ", "definiu a descrição do canal: ") + out.Purpose
		default:
			out.OldName, out.NewName = m.was, m.Content
			out.Text = tr("mudou o nome para “") + escape(m.Content) + "”"
		}
		return out, true, nil
	}
	out.Attachments = m.Attachments
	if m.pinned > 0 {
		out.PinnedInfo = &slack.PinnedInfo{PinnedTS: m.pinned}
		if strings.HasPrefix(m.pinnedBy, "8:") {
			out.PinnedInfo.PinnedBy = b.userID(m.pinnedBy)
		}
	}
	b.keepActs(m.acts)
	b.cardPictures(out.Attachments, m.pics)
	b.asBot(&out, m)
	switch m.MessageType {
	case "RichText/Html", "Text", "RichText", markdownKind:
		content := m.Content
		if m.MessageType == "Text" {
			content = strings.ReplaceAll(html.EscapeString(content), "\n", "<br>")
		}
		if m.Properties.Subject != "" { // a channel post's title
			content = "<p><b>" + html.EscapeString(m.Properties.Subject) + "</b></p>" + content
		}
		if m.Properties.Title != "" {
			content = "<h1>" + html.EscapeString(m.Properties.Title) + "</h1>" + content
		}
		who := b.mentions(m.Properties.Mentions, convIn(m.ConversationLink))
		if m.MessageType == markdownKind {
			said := m.Content
			if t := m.Properties.Subject; t != "" {
				said = "**" + html.EscapeString(t) + "**\n\n" + said
			}
			out.Text, out.Blocks = markdown(said, who)
		} else {
			out.Text, out.Blocks = toSlackWith(content, who, b.orgEmojiNamed)
		}
		ch, _ := b.idOf(convIn(m.ConversationLink))
		out.Files = b.withTexts(append(b.pictures(m.ID, content), b.inline(ch, out.TS, m.Files)...))
		for i := range out.Files {
			if out.Files[i].Mode == "email" {
				b.knowSenders(&out.Files[i])
			}
		}
		for i, f := range m.forwards {
			a := b.shared(m, f, i)
			a.ID = len(out.Attachments) + 1
			out.Attachments = append(out.Attachments, a)
		}
	case "ThreadActivity/CallStarted":
		if m.call != nil {
			b.noted(&out, m)
			b.noteEnded(m)
			break
		}
		if b.noteBegan(&out, m) {
			break
		}
		out.User = appID
		out.Text, out.Blocks = toSlack(m.Content, nil)
	default:
		return out, false, nil
	}
	if e := m.Properties.EditTime; e > 0 {
		out.Edited = &slack.Edited{User: out.User, TS: fmt.Sprintf("%d.%03d000", e/1000, e%1000)}
	}
	for _, e := range m.Properties.Emotions {
		name, known := b.reactionName(e.Key)
		if !known || len(e.Users) == 0 {
			continue
		}
		// two of Teams' may be one here: its own "sad", and the emoji of a crying face
		at := slices.IndexFunc(out.Reactions, func(r slack.Reaction) bool { return r.Name == name })
		if at < 0 {
			at = len(out.Reactions)
			out.Reactions = append(out.Reactions, slack.Reaction{Name: name})
		}
		r := &out.Reactions[at]
		for _, u := range e.Users {
			if id := b.userID(u.MRI); !slices.Contains(r.Users, id) {
				r.Users = append(r.Users, id)
			}
		}
		r.Count = len(r.Users)
	}
	return out, true, nil
}

func (b *Bridge) mentions(raw, conv string) func(int, string) string {
	var ms []Mention
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &ms)
	}
	known := func(id string) bool { _, ok := b.person(id); return ok }
	return func(id int, _ string) string {
		for _, m := range ms {
			if m.ItemID == id && m.MRI != "" {
				if called := b.calls(m, conv); called != "" {
					return called
				}
				if u := b.userID(m.MRI); known(u) {
					return u
				}
			}
		}
		return ""
	}
}

// history puts a conversation's messages in ws: posts newest first, the
// replies under their root.
func (b *Bridge) history(ws *demo.Workspace, id, conv string) error {
	var posts []slack.Message
	at := map[string]int{}
	replies := map[string][]slack.Message{}
	for _, tm := range b.tenant.Messages[conv] {
		for _, mri := range append([]string{mriOf(tm.From)}, tm.with...) {
			if _, known := b.person(b.userID(mri)); !known {
				b.meet(mri, "")
				if u, ok := b.person(b.userID(mri)); ok {
					ws.Users = append(ws.Users, b.user(u))
				}
			}
		}
		m, ok, err := b.message(tm)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		root := rootOf(tm)
		if root == "" {
			posts = append(posts, b.alongside(m, tm.with)...)
			at[m.TS] = len(posts)
			posts = append(posts, m)
			continue
		}
		rts, err := slackTS(root)
		if err != nil {
			return err
		}
		i, found := at[rts]
		if !found { // the root is older than what was loaded
			posts = append(posts, m)
			continue
		}
		p := &posts[i]
		m.ThreadTS, m.ParentUser = rts, p.User
		p.ThreadTS, p.LatestReply = rts, m.TS
		p.ReplyCount++
		if !contains(p.ReplyUsers, m.User) {
			p.ReplyUsers = append(p.ReplyUsers, m.User)
		}
		p.ReplyUsersN = len(p.ReplyUsers)
		replies[rts] = append(replies[rts], m)
	}
	if n := b.tenant.Unread[conv]; n > 0 {
		u, from := demo.Unread{LastRead: "0000000001.000000"}, len(posts)
		for ; from > 0 && (n > 0 || !strings.HasSuffix(posts[from-1].TS, "000")); from-- { // the others of an event go with it
			if strings.HasSuffix(posts[from-1].TS, "000") {
				n--
			}
		}
		if from > 0 {
			u.LastRead = posts[from-1].TS
		}
		for _, m := range posts[from:] {
			if strings.Contains(m.Text, "<@"+demo.SelfID+">") {
				u.Mentions++
			}
		}
		ws.Unread[id] = u
	}
	if ms := b.tenant.LastRead[conv]; ms > 0 {
		ws.Unread[id] = demo.Unread{LastRead: fmt.Sprintf("%d.%03d000", ms/1000, ms%1000)}
	}
	sort.SliceStable(posts, func(i, j int) bool { return posts[i].TS > posts[j].TS })
	ws.History[id], ws.Replies[id] = posts, replies
	return nil
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// asBot marks what an app posted: Slack's APP badge.
func (b *Bridge) asBot(out *slack.Message, m Message) {
	mri := mriOf(m.From)
	clicks := slices.ContainsFunc(out.Attachments, func(a slack.Attachment) bool { return bytes.Contains(a.Blocks, []byte(`"action_id"`)) })
	if !strings.HasPrefix(mri, "28:") && !clicks { // the client sends clicks only to a bot: an app's card a person posted is one
		return
	}
	u := slack.User{ID: out.User, RealName: b.nameOf(out.User)}
	b.setAvatar(&u)
	out.BotID = slackID("B", mri)
	out.BotProfile = &slack.BotProfile{ID: out.BotID, Name: u.RealName, UserID: out.User, TeamID: demo.TeamID,
		Icons: slack.Icons{Image36: u.Profile.Image48, Image48: u.Profile.Image48, Image72: u.Profile.Image72}}
}

// ---- the viewer's side ----

func (b *Bridge) who(id string) (person, bool) {
	u, ok := b.person(id)
	return person{MRI: u.MRI, Name: u.Name}, ok
}

func emojiText(name string) string {
	hex := emoji.StandardUnicode(name)
	if hex == "" {
		return ":" + name + ":"
	}
	var sb strings.Builder
	for _, p := range strings.Split(hex, "-") {
		var r rune
		if _, err := fmt.Sscanf(p, "%x", &r); err == nil {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// rewrite sends what the viewer wrote through Teams' format and back, so
// Clack shows what Teams would hold, not what was typed.
func (b *Bridge) rewrite(ch string, m slack.Message) slack.Message {
	content, ms := b.toTeamsIn(ch, m.Blocks, m.Text)
	raw, _ := json.Marshal(ms)
	m.Text, m.Blocks = toSlackWith(content, b.mentions(string(raw), b.teamsConv(ch)), b.orgEmojiNamed)
	return m
}

func (b *Bridge) path(ch, thread string) string {
	p := "/v1/users/ME/conversations/" + b.teamsConv(ch)
	if thread != "" {
		p += ";messageid=" + teamsID(thread)
	}
	return p
}

func (b *Bridge) teamsConv(ch string) string {
	c, _ := b.convOf(ch)
	return c
}

// teamsID is a Slack ts as the Teams message id (ms epoch).
func teamsID(ts string) string {
	sec, frac, _ := strings.Cut(ts, ".")
	return sec + (frac + "000")[:3]
}

func (b *Bridge) onPost(ch string, m slack.Message) {
	content, ms := b.toTeamsIn(ch, m.Blocks, m.Text)
	props := map[string]any{}
	if len(ms) > 0 {
		raw, _ := json.Marshal(ms)
		props["mentions"] = string(raw)
	}
	b.outgoing("POST", b.path(ch, m.ThreadTS)+"/messages", map[string]any{"clientmessageid": teamsID(m.TS), "content": content,
		"messagetype": "RichText/Html", "contenttype": "text", "imdisplayname": b.nameOf(demo.SelfID), "properties": props})
	if b.reply != nil {
		b.reply(ch, m)
	}
}

func (b *Bridge) onReact(ch, ts, name string, add bool) {
	key, ok := b.reactionKey(name)
	if !ok {
		log.Printf("reação %q não existe no Teams", name)
		return
	}
	method := "PUT"
	if !add {
		method = "DELETE"
	}
	b.outgoing(method, b.path(ch, "")+"/messages/"+teamsID(ts)+"/properties?name=emotions", map[string]any{"emotions": map[string]any{"key": key}})
}

// bookmarks puts a meeting's link at the top of its chat.
func (b *Bridge) bookmarks(ch string) []demo.Bookmark {
	b.umu.RLock()
	defer b.umu.RUnlock()
	if j := b.joins[ch]; j != "" {
		return []demo.Bookmark{{Title: tr("Entrar na reunião"), Link: j, Emoji: ":video_camera:"}}
	}
	if c, ok := b.chans[ch]; ok {
		return b.tabMarks(c)
	}
	return nil
}

// card posts a note of the bridge's own in ch. It never goes to Teams.
func (b *Bridge) card(ch, content string) {
	m := slack.Message{User: appID}
	m.Text, m.Blocks = toSlack(content, nil)
	b.sess.World.Receive(ch, m)
}

// Name is the company's.
func (b *Bridge) Name() string { return b.tenant.Name }

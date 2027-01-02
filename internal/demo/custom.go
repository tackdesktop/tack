package demo

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
)

// Custom serves a workspace that isn't Quillfeather: the content comes from
// Build, the scripted bots and Quillfeather's fixed extras stay off, and
// what the viewer does is handed to the callbacks. internal/teams uses it
// to put Microsoft Teams behind Clack.
type Custom struct {
	TeamName, TeamDomain string
	Build                func(base string) (*Workspace, error)
	Images               func(path string) ([]byte, string, bool)

	// OnActivityRead gets the items of the service's feed the viewer read.
	OnActivityRead func(refs []string)
	// Unsearched is a conversation the app itself writes: finding a message
	// doesn't look there.
	Unsearched string

	// Clips, when set, writes what is said in the clips of messages.
	Clips Transcriber

	// Rewrite, when set, replaces what the viewer sends before it is stored.
	Rewrite func(ch string, m slack.Message) slack.Message
	// OnPost gets each message the viewer sent, once it is stored.
	OnPost func(ch string, m slack.Message)
	// OnReact gets the viewer's reactions.
	OnReact func(ch, ts, name string, add bool)
	// OnCall gets the viewer's tries to start or join a huddle.
	// It answers rooms.join; nil says the call opened somewhere else.
	OnCall    func(ch string) map[string]any
	OnDecline func(ch string)

	// OnTyping gets the conversation (and thread) the viewer is writing in,
	// OnTickle their signs of life. Neither may block.
	OnTyping func(ch, threadTS string)
	OnTickle func()
	// Planned is told that what is to be done at a time changed: the statuses to be set
	// later, or the channels joined for a while.
	Planned func()

	// ReadOnly refuses everything the viewer would write.
	ReadOnly bool
	// Remote, when set, is asked to do what the viewer writes before it is
	// stored here; whatever it doesn't do is refused.
	Remote Remote
	// GIFs, when set, finds GIFs for the GIF picker by their words, and the popular ones for
	// none. A message of the viewer's comes with them after its blocks (slack.WithGIFs), and
	// GIFFiles is those, in the message ts, as the service gives them back.
	GIFs     func(words string) ([]GIF, error)
	GIFFiles func(ts string, blocks json.RawMessage) []slack.File
	// Search, when set, finds messages the server has and this workspace may
	// not have loaded.
	Search func(Ask) []Found
	// Early, when set, reports that a conversation shows what was kept of
	// it, while the rest can't be read yet: its first page doesn't wait.
	Early func(ch string) bool
	// FindPeople, when set, is told what name the viewer looks for, and may
	// add people (PutUser) before it returns. Start opens the conversation
	// with users; a new one is added (AddConv) before it returns.
	FindPeople func(query string)
	Start      func(users []string) (ch string, ok bool)
	// Local reports a conversation that isn't the service's, where the viewer
	// may write even with ReadOnly. OnAction gets clicks on message buttons.
	Local func(ch string) bool
	// token is for OpenView, when the answer is a modal.
	OnAction func(ch, ts, action, value, token string)
	// OnForm gets clicks inside a modal, with what is filled in so far.
	OnForm func(view, action, value string, state json.RawMessage)
	// Shortcuts and Commands are what the service adds to a message's menu
	// and to the slash commands (custom_actions.go).
	Shortcuts  func() []Shortcut
	OnShortcut func(id, ch, ts string) error
	Commands   func() []Command
	OnCommand  func(name, ch string, m slack.Message) error
	// OnSubmit gets a modal sent: what is wrong with it, by block, and
	// whether the modal is known.
	OnSubmit func(view string, state json.RawMessage) (wrong map[string]string, known bool)
	// Bookmarks, when set, are the links at the top of a conversation.
	Bookmarks func(ch string) []Bookmark
	// Pins, when set, is called before a conversation's pins are read, and
	// tells them with SetPins. In a direct message only it says what is pinned.
	Pins func(ch string)
	// Shelf, when set, are the files kept for a conversation whether or not a
	// message has them. It may take a while, and is asked without a lock.
	Shelf func(ch string) []slack.File
	// Docs, when set, finds documents no message here may have: with mine the
	// ones the viewer made, else those with the words. It may take a while,
	// and is asked without a lock.
	Docs func(words string, mine bool) (files []slack.File, late bool)
	// Members, when set, is asked for a conversation's people.
	Members func(ch string) ([]string, bool)
	// Managers, when set, is asked who manages a channel. It may take a while,
	// and is asked without a lock.
	Managers func(ch string) []string
	// Load, when set, is called before a conversation's history is read;
	// older asks for one more page than is loaded. It reports whether there
	// is still more.
	Load func(ch string, older bool) (more bool, err error)
	// LoadThread is called before a thread is read.
	LoadThread func(ch, ts string) error
}

// Bookmark is a link at the top of a conversation.
type Bookmark struct{ Title, Link, Emoji string }

// Ask is what Search looks for. What is empty doesn't narrow it.
type Ask struct {
	Text         string
	In, From     []string  // conversations and people, any of each
	Since, Until time.Time // Since <= the message < Until
}

func (a Ask) empty() bool {
	return a.Text == "" && len(a.In)+len(a.From) == 0 && a.Since.IsZero() && a.Until.IsZero()
}

// Found is a message Search found.
type Found struct {
	Channel string
	Message slack.Message
}

// Upload is a file the viewer attached. Width is 0 when it isn't a picture.
type Upload struct {
	Name, Subtype string
	Data          []byte
	Width, Height int
	// Own, when set, is a file the service has already, of a message it was to send: there is
	// no Data of it here, and it isn't sent again.
	Own *slack.File
}

// Remote is a service that keeps the conversations. An error refuses the
// viewer's action.
type Remote interface {
	Send(ch string, m slack.Message) (ts string, err error)
	Edit(ch, ts string, m slack.Message) error
	Delete(ch, ts string) error
	React(ch, ts, name string, add bool) error
	Pin(ch, ts string, on bool) error
	// Share sends files with a message and returns them as stored.
	Share(ch string, m slack.Message, files []Upload) (ts string, stored []slack.File, err error)
	// Read is told where the viewer has read ch to. It must not block.
	Read(ch, ts string)
}

// Linker is a Remote whose messages carry the previews of their links.
type Linker interface {
	// Drafted is told of a message being written; nil: it was given up. It must
	// not block.
	Drafted(blocks json.RawMessage)
	// Unpreview takes the previews out of a message.
	Unpreview(ch, ts string) error
}

// FileTaker is a Remote that can take a file out of a message of the viewer's.
type FileTaker interface {
	TakeFile(ch, ts string, f slack.File) error
}

// FilesEditor is a Remote that can change a message of the viewer's with its files.
type FilesEditor interface {
	// EditFiles leaves the message with these files, in this order, and returns them as
	// they are then. had are those the viewer saw: another one stays. text is what the
	// message says, which is asked for once the new files are there: the viewer may have
	// changed it again meanwhile.
	EditFiles(ch, ts string, text func() slack.Message, files []EditedFile, had []slack.File) ([]slack.File, error)
}

// EditedFile is a file of a changed message: one it had, or a new one.
type EditedFile struct {
	Own slack.File
	New *Upload
}

// edition is a change of a message: on its way, or taken by the service while one that began
// before it still is.
type edition struct {
	m  slack.Message
	on bool
}

// edit begins a change of a message of the viewer's to m. Files take their time to arrive, and
// the text may be changed again before they do: says is what the viewer wrote last, for what
// is sent. end is told whether the service took it, and returns what the message says then.
func (w *World) edit(ch, ts string, m slack.Message) (says func() slack.Message, end func(ok bool) slack.Message) {
	key, e := ch+"/"+ts, &edition{m: m, on: true}
	w.mu.Lock()
	if w.editions == nil {
		w.editions = map[string][]*edition{}
	}
	w.editions[key] = append(w.editions[key], e)
	w.mu.Unlock()
	says = func() slack.Message {
		w.mu.Lock()
		defer w.mu.Unlock()
		if all := w.editions[key]; len(all) > 0 {
			e.m = all[len(all)-1].m
		}
		return e.m
	}
	return says, func(ok bool) (now slack.Message) {
		w.mu.Lock()
		defer w.mu.Unlock()
		e.on, now = false, e.m
		if !ok {
			w.editions[key] = slices.DeleteFunc(w.editions[key], func(o *edition) bool { return o == e })
		}
		for _, o := range w.editions[key][slices.Index(w.editions[key], e)+1:] {
			if !o.on { // it got there before this one ended
				now = o.m
			}
		}
		if !slices.ContainsFunc(w.editions[key], func(o *edition) bool { return o.on }) {
			delete(w.editions, key)
		}
		return now
	}
}

// remote is the service to ask before a write, nil when there is none.
func (w *World) remote() Remote {
	if w.custom == nil {
		return nil
	}
	return w.custom.Remote
}

// unpreview is chat.deleteAttachment: a link's preview leaves the viewer's message.
func (w *World) unpreview(l Linker, f url.Values) any {
	ch, ts, id := f.Get("channel"), f.Get("ts"), f.Get("attachment")
	w.mu.Lock()
	m, ok := w.findLocked(ch, ts)
	w.mu.Unlock()
	if !ok {
		return failMap("message_not_found")
	}
	preview := func(a slack.Attachment) bool { return a.FromURL != "" && !a.IsShare }
	if m.User != SelfID || !slices.ContainsFunc(m.Attachments, func(a slack.Attachment) bool { return preview(a) && strconv.Itoa(a.ID) == id }) {
		return failMap("cant_update_message")
	}
	if l.Unpreview(ch, ts) != nil {
		return failMap("cant_update_message")
	}
	w.change(ch, ts, func(m *slack.Message) { m.Attachments = slices.DeleteFunc(slices.Clone(m.Attachments), preview) })
	return okMap()
}

// updateFiles is chat.update with file_ids: old, a message of the viewer's, with these files
// in its place, some of them just uploaded. seen are those the viewer saw in it, nil for all
// it has.
func (w *World) updateFiles(ch string, old slack.Message, m slack.Message, ids string, seen []string) any {
	r := w.remote()
	e, ok := r.(FilesEditor)
	if !ok && r != nil {
		return failMap("cant_update_message")
	}
	var files []EditedFile
	var fresh []string
	had := old.Files
	if seen != nil {
		had = slices.DeleteFunc(slices.Clone(had), func(f slack.File) bool { return !slices.Contains(seen, f.ID) })
	}
	for _, id := range strings.Split(ids, ",") {
		if id == "" {
			continue
		}
		if i := slices.IndexFunc(old.Files, func(x slack.File) bool { return x.ID == id }); i >= 0 {
			files = append(files, EditedFile{Own: old.Files[i]})
			continue
		}
		if slices.Contains(seen, id) { // it left the message on another device
			continue
		}
		if r == nil { // nobody to take it: it stays where it is
			f, ok := w.fs.FileObject(id)
			if !ok {
				return failMap("file_not_found")
			}
			files = append(files, EditedFile{Own: f})
			continue
		}
		up, ok := w.uploads([]string{id})
		if !ok {
			return failMap("file_not_found")
		}
		files, fresh = append(files, EditedFile{New: &up[0]}), append(fresh, id)
	}
	if len(files) == 0 && strings.TrimSpace(m.Text) == "" && len(m.Blocks) == 0 {
		return failMap("no_text")
	}
	says, end := w.edit(ch, old.TS, m)
	var stored []slack.File
	if r == nil {
		for _, f := range files {
			stored = append(stored, f.Own)
		}
	} else if s, err := e.EditFiles(ch, old.TS, says, files, had); err == nil {
		stored = s
	} else {
		end(false)
		return failMap("cant_update_message")
	}
	m = end(true)
	for _, id := range fresh {
		w.fs.Forget(id)
	}
	return w.updated(ch, old.TS, m, func(x *slack.Message) { x.Files = stored })
}

// takeFile is chat.removeFile: a file leaves the viewer's message, and stays
// where it is kept.
func (w *World) takeFile(t FileTaker, f url.Values) any {
	ch, ts := f.Get("channel"), f.Get("ts")
	its := func(x slack.File) bool { return x.ID == f.Get("file") }
	w.mu.Lock()
	m, ok := w.findLocked(ch, ts)
	w.mu.Unlock()
	if !ok {
		return failMap("message_not_found")
	}
	i := slices.IndexFunc(m.Files, its)
	if i < 0 {
		return failMap("no_file_data")
	}
	if m.User != SelfID || t.TakeFile(ch, ts, m.Files[i]) != nil {
		return failMap("cant_update_message")
	}
	w.change(ch, ts, func(m *slack.Message) { m.Files = slices.DeleteFunc(slices.Clone(m.Files), its) })
	return okMap()
}

// remoteDoes are the writes Remote has a method for.
func remoteDoes(method string) bool {
	switch method {
	case "chat.postMessage", "chat.update", "chat.delete", "reactions.add", "reactions.remove", "pins.add", "pins.remove", "conversations.open",
		"files.getUploadURL", "files.completeUpload", "files.share", "chat.deleteAttachment", "chat.removeFile":
		return true
	}
	return strings.HasPrefix(method, "upload/")
}

// StartCustom serves c on ln, which must be a loopback listener.
func StartCustom(ln net.Listener, c Custom, opts Options) (*Session, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	opts.Quiet = true
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	key, token := fmt.Sprintf("%x", secret[:16]), fmt.Sprintf("%x", secret[16:])
	base := "http://" + ln.Addr().String() + "/" + key + "/"
	if err := CheckLoopback(base); err != nil {
		return nil, err
	}
	ws, err := c.Build(base)
	if err != nil {
		return nil, err
	}
	fs := fakeslack.Serve(ln, fakeslack.Size{Secret: key, Token: token, Users: 3, NoFixtureDocs: true, ActivityViews: true, PermalinkHost: "https://" + c.TeamDomain + ".slack.com"})
	if c.Images != nil {
		fs.SetImages(c.Images)
	}
	fs.OnTyping, fs.OnTickle = c.OnTyping, c.OnTickle
	if !c.ReadOnly {
		fs.TeamPrefs = map[string]any{"allow_audio_clips": true, "allow_video_clips": true, "allow_media_transcriptions": c.Clips != nil, "warn_before_at_channel": "always", "allow_native_gif_picker": c.GIFs != nil}
	}
	fs.SetPrefs(map[string]any{"dnd_enabled": false}) // no quiet hours until the viewer sets some
	w := newWorldWith(fs, ws, opts, &c)
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	return &Session{FS: fs, WS: ws, World: w, cancel: cancel}, nil
}

// Receive stores and pushes a message from someone else.
func (w *World) Receive(ch string, m slack.Message) string {
	ts, _ := w.post(ch, m, false)
	return ts
}

// ReceiveReaction applies someone else's reaction.
func (w *World) ReceiveReaction(user, ch, ts, name string, add bool) bool {
	return w.react(user, ch, ts, name, add)
}

// ReceiveTyping shows user typing in ch.
func (w *World) ReceiveTyping(user, ch, thread string) { w.typing(user, ch, thread) }

// ReceivePresence sets a user's presence ("active" or "away").
func (w *World) ReceivePresence(user, presence string) { w.setPresence(user, presence) }

// customAPI answers, for a custom workspace, the methods whose demo answers
// are about Quillfeather. handled is false for every other method.
func (w *World) customAPI(method string, f url.Values) (out any, handled bool) {
	if out, ok := w.actionCall(method, f); ok {
		return out, true
	}
	switch method {
	case "emoji.add":
		return w.newEmoji(f), true
	case "gif.featured", "gif.search":
		return w.findGIFs(f.Get("query")), true
	}
	if out, ok := w.transcriptAPI(method, f); ok {
		return out, true
	}
	local := w.custom.Local != nil && method == "chat.postMessage" && w.custom.Local(f.Get("channel"))
	if writes(method) && !local && (w.custom.ReadOnly || w.custom.Remote != nil && !remoteDoes(method) && !(settingsDo(method) && w.settings() != nil) && !(channelsDo(method) && w.channels() != nil) && !(groupsDo(method) && w.groups() != nil)) {
		return failMap("restricted_action"), true
	}
	if changes(method) && !writes(method) && !keptHere(method) && !channelsDo(method) && !settingsDo(method) && !(method == "calendar.event.rsvp") {
		log.Printf("teams: %s não existe aqui", method)
		return failMap("restricted_action"), true
	}
	if l, ok := w.custom.Remote.(Linker); ok {
		switch method {
		case "drafts.create", "drafts.update":
			if w.goesOut(f.Get("destinations")) {
				l.Drafted(json.RawMessage(f.Get("blocks")))
			}
		case "drafts.delete":
			l.Drafted(nil)
		case "chat.deleteAttachment":
			return w.unpreview(l, f), true
		}
	}
	if method == "chat.removeFile" {
		t, ok := w.custom.Remote.(FileTaker)
		if !ok {
			return failMap("restricted_action"), true
		}
		return w.takeFile(t, f), true
	}
	if out, ok := w.laterAPI(method, f); ok {
		return out, true
	}
	if out, ok := w.calendarAPI(method, f); ok {
		return out, true
	}
	if out, ok := w.channelAPI(method, f); ok {
		return out, true
	}
	if out, ok := w.groupAPI(method, f); ok {
		return out, true
	}
	if out, ok := w.selfAPI(method, f); ok {
		return out, true
	}
	if out, ok := w.statusAPI(method, f); ok {
		return out, true
	}
	switch method {
	case "blocks.actions":
		var acts []struct {
			ID    string `json:"action_id"`
			Value string `json:"value"`
		}
		var at struct {
			Channel string `json:"channel_id"`
			TS      string `json:"message_ts"`
			View    string `json:"view_id"`
		}
		_ = json.Unmarshal([]byte(f.Get("actions")), &acts)
		_ = json.Unmarshal([]byte(f.Get("container")), &at)
		if at.View != "" && w.custom.OnForm != nil && len(acts) > 0 {
			go w.custom.OnForm(at.View, acts[0].ID, acts[0].Value, json.RawMessage(f.Get("state")))
		} else if w.custom.OnAction != nil && len(acts) > 0 {
			go w.custom.OnAction(at.Channel, at.TS, acts[0].ID, acts[0].Value, f.Get("client_token"))
		}
		return okMap(), true
	case "views.submit":
		if w.custom.OnSubmit != nil {
			var s struct {
				Values json.RawMessage `json:"values"`
			}
			_ = json.Unmarshal([]byte(f.Get("state")), &s)
			state, _ := json.Marshal(map[string]any{"values": s.Values})
			wrong, known := w.custom.OnSubmit(f.Get("view_id"), state)
			switch {
			case !known:
				return failMap("view_not_found"), true
			case len(wrong) > 0:
				return map[string]any{"ok": false, "error": "validation_failed", "errors": wrong}, true
			}
			return okMap(), true
		}
	case "views.close":
		return okMap(), true
	case "conversations.open":
		if w.custom.Start != nil && f.Get("channel") == "" && f.Get("users") != "" {
			var users []string
			for _, u := range strings.Split(f.Get("users"), ",") {
				if u = strings.TrimSpace(u); u != "" && u != SelfID {
					users = append(users, u)
				}
			}
			if len(users) > 0 {
				ch, ok := w.custom.Start(users)
				if !ok {
					return failMap("user_not_found"), true
				}
				w.OpenConv(ch)
				w.mu.Lock()
				defer w.mu.Unlock()
				if c, ok := w.convLocked(ch); ok {
					return okMap("channel", w.convOutLocked(*c), "already_open", true), true
				}
			}
		}
	case "pins.add", "pins.remove":
		if w.custom.Remote != nil {
			if err := w.custom.Remote.Pin(f.Get("channel"), f.Get("timestamp"), method == "pins.add"); err != nil {
				return failMap("restricted_action"), true
			}
		}
	case "files.share":
		if w.custom.Remote != nil {
			return w.share(f), true
		}
	case "conversations.mark":
		if r := w.custom.Remote; r != nil && !w.custom.ReadOnly {
			r.Read(f.Get("channel"), f.Get("ts"))
		}
	case "conversations.members":
		w.roster(f.Get("channel"))
	case "conversations.history":
		return w.loadedHistory(f), true
	case "conversations.replies":
		if w.custom.LoadThread != nil {
			if err := w.custom.LoadThread(f.Get("channel"), f.Get("ts")); err != nil {
				return failMap("internal_error"), true
			}
		}
	case "team.info":
		if t := f.Get("team"); t != "" && t != TeamID && t != fakeslack.EnterpriseID {
			return failMap("team_not_found"), true
		}
	case "bookmarks.list":
		out := []any{}
		if w.custom.Bookmarks != nil {
			ch := orStr(f.Get("channel_id"), f.Get("channel"))
			for i, b := range w.custom.Bookmarks(ch) {
				out = append(out, map[string]any{"id": "Bk" + ch[1:] + strconv.Itoa(i), "channel_id": ch, "title": b.Title, "link": b.Link, "emoji": b.Emoji, "icon_url": "",
					"type": "link", "entity_id": "", "date_created": w.t0.Unix(), "date_updated": 0, "rank": string(rune('a' + i)), "last_updated_by_user_id": SelfID,
					"last_updated_by_team_id": TeamID, "shortcut_id": "", "app_id": "", "parent_id": ""})
			}
		}
		return okMap("bookmarks", out), true
	case "users.slackConnect.orgList":
		return okMap("orgs", []any{}, "response_metadata", map[string]any{"next_cursor": ""}), true
	case "users.priority.getRecommendations":
		return okMap("users", []any{}), true
	case "rooms.join":
		if w.custom.OnCall != nil {
			if r := w.custom.OnCall(f.Get("channel_id")); r != nil {
				r["ok"] = true
				return r, true
			}
		}
		return failMap("huddles_open_in_teams"), true
	case "rooms.inviteResponse":
		if w.custom.OnDecline != nil && f.Get("response") == "decline" {
			go w.custom.OnDecline(f.Get("channel_id"))
		}
		return okMap(), true
	}
	return nil, false
}

func (w *World) teamName() string {
	if w.custom != nil {
		return w.custom.TeamName
	}
	return TeamName
}

func (w *World) teamDomain() string {
	if w.custom != nil {
		return w.custom.TeamDomain
	}
	return TeamDomain
}

// permalink is a message's link on the workspace's own host.
func (w *World) permalink(ch, ts string) string {
	return "https://" + w.teamDomain() + ".slack.com/archives/" + ch + "/p" + strings.ReplaceAll(ts, ".", "")
}

// FindPost is the ts of ch's newest top-level message with word in it.
func (w *World) FindPost(ch, word string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range w.hist[ch] {
		if strings.Contains(m.Text, word) {
			return m.TS
		}
	}
	return ""
}

// writes reports whether method changes something other people would see.
// What stays in this process (read marks, sidebar sections, saved items,
// drafts) isn't one.
func writes(method string) bool {
	switch method {
	case "reactions.get", "pins.list", "files.info", "files.list", "bookmarks.list":
		return false
	case "chat.getPermalink", "chat.scheduledMessages.list", "chat.slugifyUrl":
		return false
	case "conversations.create", "conversations.invite", "conversations.kick", "conversations.leave", "conversations.bulkLeave",
		"conversations.rename", "conversations.archive", "conversations.unarchive", "conversations.delete", "conversations.setTopic",
		"conversations.setPurpose", "conversations.setProperties", "users.profile.set", "users.setPresence", "users.setPhoto",
		"admin.roles.addMembers", "admin.roles.removeMembers":
		return true
	}
	for _, p := range []string{"chat.", "reactions.", "pins.", "files.", "bookmarks.", "upload/", "avatars.", "usergroups.create", "usergroups.update", "usergroups.users.update", "usergroups.disable", "usergroups.enable"} {
		if strings.HasPrefix(method, p) {
			return true
		}
	}
	return false
}

var changing = regexp.MustCompile(`^(add|remove|create|delete|set|update|edit|invite|archive|unarchive|clear|convert|accept|revoke|toggle|move|publish|submit|schedule|deny|request|post|reorder|run|stop|export|upload|crop|disable|enable|new|bulk|end|approve|share|rename|undelete|join|leave|kick)([A-Z].*)?$`)

// changes reports whether method, by its name, does something rather than
// tell something. The server under this one answers ok to what it doesn't
// know, and to much that only Slack has: an action nobody carried out must
// not look done.
func changes(method string) bool {
	return changing.MatchString(method[strings.LastIndexByte(method, '.')+1:])
}

// keptHere are the changes this process keeps by itself, or that the bridge
// or the server under it really carries out.
func keptHere(method string) bool {
	switch method {
	case "users.prefs.set", "users.prefs.setNotifications", "users.interactions.set", "megaphone.setNotificationAsSeen", "dnd.setSnooze", "dnd.endSnooze", "dnd.endDnd",
		"users.channelSections.create", "users.channelSections.set", "users.channelSections.update", "users.channelSections.delete", "users.channelSections.channels.bulkUpdate",
		"activity.archive", "activity.unarchive", "activity.clearAll", "activity.clearBefore", "activity.prefs.update", "views.submit", "calls.request",
		"users.customStatus.schedule", "users.customStatus.deleteScheduled":
		return true
	}
	for _, p := range []string{"drafts.", "saved.", "stars.", "subscriptions.thread.", "users.priority.", "activity.views.", "search.", "rooms."} {
		if strings.HasPrefix(method, p) {
			return true
		}
	}
	return false
}

// loadedHistory is conversations.history over a history that loads a page
// at a time.
func (w *World) loadedHistory(f url.Values) any {
	if w.custom.Load == nil {
		return w.history(f)
	}
	ch := f.Get("channel")
	more, err := w.custom.Load(ch, false)
	if err != nil {
		return failMap("internal_error")
	}
	limit, _ := strconv.Atoi(f.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	out := w.history(f).(map[string]any)
	// a jump to an old message: load back to it
	at := orStr(f.Get("latest"), f.Get("oldest"))
	for try := 0; try < 25 && at != "" && more && !w.reaches(ch, at); try++ {
		if more, err = w.custom.Load(ch, true); err != nil {
			return failMap("internal_error")
		}
	}
	if at != "" {
		out = w.history(f).(map[string]any)
	}
	if f.Get("oldest") != "" {
		return out
	}
	early := f.Get("cursor") == "" && w.custom.Early != nil && w.custom.Early(ch)
	for try := 0; try < 3 && !early && more && out["has_more"] == false && len(out["messages"].([]slack.Message)) < limit; try++ {
		if more, err = w.custom.Load(ch, true); err != nil {
			return failMap("internal_error")
		}
		out = w.history(f).(map[string]any)
	}
	if more && out["has_more"] == false {
		off, _ := strconv.Atoi(strings.TrimPrefix(f.Get("cursor"), "demo:"))
		out["has_more"] = true
		out["response_metadata"] = map[string]any{"next_cursor": "demo:" + strconv.Itoa(off+len(out["messages"].([]slack.Message)))}
	}
	return out
}

// PutUser adds a user, or replaces one, and tells the client.
// How they are, which SetPresence says, stays for one who was there.
func (w *World) PutUser(u slack.User) {
	w.mu.Lock()
	if was := w.users[u.ID]; was != nil {
		u.Presence = was.Presence
		p, old := &u.Profile, was.Profile
		p.StatusText, p.StatusEmoji, p.StatusExpiration = old.StatusText, old.StatusEmoji, old.StatusExpiration
		p.StatusTextCanonical, p.OOOMessage = old.StatusTextCanonical, old.OOOMessage
	}
	kept := u // SetPresence writes in it
	w.users[u.ID] = &kept
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": "user_change", "user": u})
}

// Merge adds loaded messages to ch: posts, and replies by their root's ts.
// What is already there is replaced. The client asks for new messages itself;
// it is told of those it may be showing that changed: an edit, a reaction, a
// post's replies.
func (w *World) Merge(ch string, posts []slack.Message, replies map[string][]slack.Message) {
	w.mu.Lock()
	threads, mentions := w.threadUnreadsLocked()
	called := false
	was := map[string]slack.Message{}
	note := func(ts string) {
		if p := w.msgPtrLocked(ch, ts); p != nil {
			was[ts] = copyMsg(*p)
		}
	}
	for _, m := range posts {
		note(m.TS)
	}
	for root, rs := range replies {
		note(root)
		for _, m := range rs {
			note(m.TS)
		}
	}
	defer func() {
		var evs []any
		for ts, old := range was {
			if p := w.msgPtrLocked(ch, ts); p != nil && !sameMsg(old, *p) {
				evs = append(evs, changedEvent(ch, copyMsg(*p), &old))
			}
		}
		var refs []string
		for root := range replies { // the viewer may have answered elsewhere
			refs = append(refs, w.readUpToLocked(ch, root, w.threadReadLocked(ch, root))...)
		}
		if t, m := w.threadUnreadsLocked(); t != threads || m != mentions || len(refs) > 0 || called {
			evs = append(evs, w.threadStateLocked(), w.badgesLocked())
		}
		w.mu.Unlock()
		w.pushAll(evs)
		w.tellRead(refs)
	}()
	put := func(list []slack.Message, m slack.Message) []slack.Message {
		for i := range list {
			if list[i].TS == m.TS {
				if m.LatestReply == "" { // the thread's own fields are kept below
					m.ThreadTS, m.ReplyCount, m.ReplyUsers, m.ReplyUsersN, m.LatestReply = list[i].ThreadTS, list[i].ReplyCount, list[i].ReplyUsers, list[i].ReplyUsersN, list[i].LatestReply
				}
				list[i] = m
				return list
			}
		}
		return append(list, m)
	}
	for _, m := range posts {
		m = copyMsg(m)
		w.notePin(ch, &m)
		w.hist[ch] = put(w.hist[ch], m)
	}
	sortNewestFirst(w.hist[ch])
	if w.replies[ch] == nil {
		w.replies[ch] = map[string][]slack.Message{}
	}
	for root, rs := range replies {
		list := w.replies[ch][root]
		author := ""
		if p := w.msgPtrLocked(ch, root); p != nil {
			author = p.User
		}
		for _, r := range rs {
			// the chat list's preview may have shown the reply as a post
			w.hist[ch] = slices.DeleteFunc(w.hist[ch], func(m slack.Message) bool { return m.TS == r.TS && m.Subtype != "thread_broadcast" })
			r.ThreadTS = root
			r.ParentUser = author
			list = put(list, copyMsg(r))
		}
		sort.SliceStable(list, func(i, j int) bool { return tsBefore(list[i].TS, list[j].TS) })
		w.replies[ch][root] = list
		p := w.msgPtrLocked(ch, root)
		if p == nil || len(list) == 0 {
			continue
		}
		p.ThreadTS, p.ReplyCount, p.LatestReply, p.ReplyUsers = root, len(list), list[len(list)-1].TS, nil
		for _, r := range list {
			if !hasStr(p.ReplyUsers, r.User) {
				p.ReplyUsers = append(p.ReplyUsers, r.User)
			}
		}
		p.ReplyUsersN = len(p.ReplyUsers)
	}
	if tsMicros(w.lastRead[ch]) == 0 { // nothing said where the viewer stopped
		w.lastRead[ch] = orStr(w.latestLocked(ch), w.lastRead[ch])
		w.seedRead[ch] = w.lastRead[ch]
	}
	called = w.keywordItemsLocked(ch, "", posts)
	for root, rs := range replies {
		called = w.keywordItemsLocked(ch, root, rs) || called
	}
}

// sameMsg reports whether two versions of a message look the same.
func sameMsg(a, b slack.Message) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// Place puts m where its time has it, or in the place of the copy there is.
// The client shows it there and tells the viewer nothing: it isn't news.
func (w *World) Place(ch string, m slack.Message) {
	m = copyMsg(m)
	w.mu.Lock()
	var was *slack.Message
	if p := w.msgPtrLocked(ch, m.TS); p != nil {
		old := copyMsg(*p)
		if sameMsg(old, m) {
			w.mu.Unlock()
			return
		}
		was, *p = &old, m
	} else {
		w.hist[ch] = append(w.hist[ch], m)
		sortNewestFirst(w.hist[ch])
	}
	w.mu.Unlock()
	w.fs.Push(changedEvent(ch, copyMsg(m), was))
}

// Covers reports whether ts is of a time already loaded of ch: not before the
// oldest message there, huddles aside.
func (w *World) Covers(ch, ts string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := len(w.hist[ch]) - 1; i >= 0; i-- {
		if m := w.hist[ch][i]; m.Subtype != "huddle_thread" {
			return !tsBefore(ts, m.TS)
		}
	}
	return false
}

// SetHuddles are the past huddles of the Huddles page, newest first.
func (w *World) SetHuddles(rooms []map[string]any) {
	hs := make([]fakeslack.HuddleFixture, 0, len(rooms))
	for _, r := range rooms {
		hs = append(hs, r)
	}
	w.fs.SetHuddleHistory(hs)
}

// Underway keeps the huddle going on in ch, as Slack has its room, for who asks which
// there are; nil is none. The caller pushes what changed.
func (w *World) Underway(ch string, room map[string]any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if room == nil {
		delete(w.under, ch)
		return
	}
	if w.under == nil {
		w.under = map[string]map[string]any{}
	}
	w.under[ch] = room
}

// Sync brings ch up to date with m as the server has it now and pushes
// what changed: a new message, an edit, reactions.
func (w *World) Sync(ch string, m slack.Message) {
	w.mu.Lock()
	old, known := w.findLocked(ch, m.TS)
	if w.listsPins(ch) {
		w.notePin(ch, &m)
	}
	w.mu.Unlock()
	if !known {
		w.post(ch, m, false)
		return
	}
	pinned := (old.PinnedInfo != nil) != (m.PinnedInfo != nil)
	if old.Text != m.Text || !bytes.Equal(old.Blocks, m.Blocks) || !bytes.Equal(old.Room, m.Room) || !reflect.DeepEqual(old.Attachments, m.Attachments) || pinned {
		w.change(ch, m.TS, func(o *slack.Message) {
			w.notePin(ch, &m)
			if len(m.Room) > 0 {
				o.Subtype, o.Room = m.Subtype, m.Room
			}
			o.Text, o.Blocks, o.Edited, o.Attachments, o.PinnedInfo, o.PinnedTo = m.Text, m.Blocks, m.Edited, m.Attachments, m.PinnedInfo, m.PinnedTo
		})
	}
	// the viewer's own keep the copy they were sent with
	if old.User != SelfID && !slices.EqualFunc(old.Files, m.Files, func(x, y slack.File) bool {
		return x.ID == y.ID && x.Title == y.Title && x.URLPrivate == y.URLPrivate && x.Mimetype == y.Mimetype
	}) {
		w.change(ch, m.TS, func(o *slack.Message) { o.Files = m.Files })
	}
	type key struct{ user, name string }
	now, was := map[key]bool{}, map[key]bool{}
	for _, r := range m.Reactions {
		for _, u := range r.Users {
			now[key{u, r.Name}] = true
		}
	}
	for _, r := range old.Reactions {
		for _, u := range r.Users {
			was[key{u, r.Name}] = true
			if !now[key{u, r.Name}] {
				w.react(u, ch, m.TS, r.Name, false)
			}
		}
	}
	for k := range now {
		if !was[k] {
			w.react(k.user, ch, m.TS, k.name, true)
		}
	}
}

// Summary is a conversation in short. Latest is its last message's ts.
type Summary struct {
	ID     string
	Unread bool
	Latest string
}

// Summaries are the workspace's conversations.
func (w *World) Summaries() []Summary {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Summary, 0, len(w.convs))
	for _, c := range w.convs {
		s := Summary{ID: c.ID}
		said := "" // the last message that somebody wrote
		for _, m := range w.hist[c.ID] {
			if tsBefore(s.Latest, m.TS) {
				s.Latest = m.TS
			}
			if !slices.Contains(quietly, m.Subtype) && tsBefore(said, m.TS) {
				said = m.TS
			}
		}
		s.Unread = said != "" && tsBefore(w.lastRead[c.ID], said)
		out = append(out, s)
	}
	return out
}

// Latest are ch's last n loaded messages, oldest first.
func (w *World) Latest(ch string, n int) []slack.Message {
	w.mu.Lock()
	defer w.mu.Unlock()
	return lastOf(w.hist[ch], n)
}

// ReadUpTo is the last message of ch the viewer read.
func (w *World) ReadUpTo(ch string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastRead[ch]
}

// ThreadOf is a loaded post and its replies, oldest first.
func (w *World) ThreadOf(ch, ts string) []slack.Message {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []slack.Message
	if m, ok := w.findLocked(ch, ts); ok {
		out = append(out, copyMsg(m))
	}
	return append(out, lastOf(w.replies[ch][ts], 200)...)
}

func lastOf(ms []slack.Message, n int) []slack.Message {
	out := make([]slack.Message, 0, len(ms))
	for _, m := range ms {
		out = append(out, copyMsg(m))
	}
	sort.SliceStable(out, func(i, j int) bool { return tsBefore(out[i].TS, out[j].TS) })
	return out[max(0, len(out)-n):]
}

// ConvName is a conversation's name.
func (w *World) ConvName(ch string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c, ok := w.convLocked(ch); ok {
		return c.Name
	}
	return ""
}

// Change edits a message here only.
func (w *World) Change(ch, ts string, f func(*slack.Message)) { w.change(ch, ts, f) }

// Typing shows user writing in ch.
func (w *World) Typing(ch, user string) { w.typing(user, ch, "") }

// Remove deletes a message the server no longer has.
func (w *World) Remove(ch, ts string) { w.remove(ch, ts) }

// MarkRead moves the viewer's read mark to ts, when that is further on.
func (w *World) MarkRead(ch, ts string) {
	w.mu.Lock()
	ahead := tsBefore(w.lastRead[ch], ts)
	w.mu.Unlock()
	if ahead {
		w.mark(ch, ts)
	}
}

// roster has the people of a conversation read before they are told.
func (w *World) roster(ch string) {
	if w.custom == nil || w.custom.Members == nil || ch == "" {
		return
	}
	if ids, ok := w.custom.Members(ch); ok {
		w.SetMembers(ch, ids)
	}
}

// SetMembers replaces who is in ch.
func (w *World) SetMembers(ch string, ids []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c, ok := w.convLocked(ch); ok {
		c.Members, c.NumMembers = ids, len(ids)
	}
}

// Whisper shows the viewer a note nobody else sees, from user.
func (w *World) Whisper(ch, thread, user, text string) {
	w.WhisperBlocks(ch, thread, user, text, nil)
}

// Unwhisper takes back what WhisperBlocks showed.
func (w *World) Unwhisper(ch, ts string) {
	w.fs.Push(map[string]any{"type": "message", "subtype": "message_deleted", "channel": ch, "hidden": true, "deleted_ts": ts, "ts": ts})
}

// WhisperBlocks is Whisper with blocks, and returns the note's ts.
func (w *World) WhisperBlocks(ch, thread, user, text string, blocks json.RawMessage) string {
	now := time.Now()
	m := map[string]any{"type": "message", "channel": ch, "ts": fmt.Sprintf("%d.%06d", now.Unix(), now.Nanosecond()/1000), "user": user, "text": text, "is_ephemeral": true}
	if thread != "" {
		m["thread_ts"] = thread
	}
	if len(blocks) > 0 {
		m["blocks"] = blocks
	}
	w.fs.Push(m)
	return m["ts"].(string)
}

// OpenView opens a modal in the client that sent token.
func (w *World) OpenView(token string, view map[string]any) {
	w.fs.Push(map[string]any{"type": "view_opened", "view_id": view["id"], "view_type": "modal", "client_token": token, "timeout_range": 30000, "app_id": view["app_id"], "view": view})
}

// UpdateView draws an open modal again; the client keeps what was typed in the
// blocks that stay.
func (w *World) UpdateView(view map[string]any) {
	w.fs.Push(map[string]any{"type": "view_updated", "view_id": view["id"], "view_type": "modal", "app_id": view["app_id"], "view": view})
}

// without is a less those of b; never nil.
func without(a, b []string) []string {
	return append([]string{}, slices.DeleteFunc(slices.Clone(a), func(x string) bool { return slices.Contains(b, x) })...)
}

// SetUsergroups replaces the user groups and tells the client what changed.
func (w *World) SetUsergroups(gs []fakeslack.UsergroupFixture) {
	w.mu.Lock()
	old := map[string]fakeslack.UsergroupFixture{}
	for _, g := range w.ws.Usergroups {
		old[g.Group.ID] = g
	}
	w.ws.Usergroups = gs
	w.mu.Unlock()
	w.fs.SetUsergroups(gs)
	mine := func(g fakeslack.UsergroupFixture) bool {
		return g.Group.DateDelete == 0 && slices.Contains(g.Members, SelfID)
	}
	belong := func(id string, in bool) {
		w.fs.Push(map[string]any{"type": map[bool]string{true: "subteam_self_added", false: "subteam_self_removed"}[in], "subteam_id": id})
	}
	for _, g := range gs {
		was, known := old[g.Group.ID]
		delete(old, g.Group.ID)
		switch {
		case !known:
			w.fs.Push(map[string]any{"type": "subteam_created", "subteam": g.Group})
		case was.Group.Handle != g.Group.Handle || was.Group.Name != g.Group.Name || was.Group.Description != g.Group.Description ||
			(was.Group.DateDelete == 0) != (g.Group.DateDelete == 0) || !slices.Equal(was.Members, g.Members):
			g.Group.DateUpdate = time.Now().Unix()
			if came, left := without(g.Members, was.Members), without(was.Members, g.Members); len(came)+len(left) > 0 {
				w.fs.Push(map[string]any{"type": "subteam_members_changed", "subteam_id": g.Group.ID, "team_id": g.Group.TeamID,
					"added_users": came, "added_users_count": strconv.Itoa(len(came)), "removed_users": left, "removed_users_count": strconv.Itoa(len(left)), "date_update": g.Group.DateUpdate})
			}
			w.fs.Push(map[string]any{"type": "subteam_updated", "subteam": g.Group})
		}
		if mine(g) != (known && mine(was)) {
			belong(g.Group.ID, mine(g))
		}
	}
	for id, g := range old {
		g.Group.DateDelete = time.Now().Unix()
		w.fs.Push(map[string]any{"type": "subteam_updated", "subteam": g.Group})
		if mine(g) {
			belong(id, false)
		}
	}
}

// AddConv adds a conversation that began after the start, read up to
// lastRead, and tells the client.
func (w *World) AddConv(c slack.Conversation, lastRead string) {
	w.mu.Lock()
	if _, known := w.convLocked(c.ID); known {
		w.mu.Unlock()
		return
	}
	w.convs = append(w.convs, c)
	w.lastRead[c.ID] = orStr(lastRead, "0000000001.000000")
	cc := w.convOutLocked(c)
	w.mu.Unlock()
	typ := "channel_joined"
	switch {
	case c.IsIM:
		typ = "im_created"
	case c.IsMPIM:
		typ = "mpim_joined"
	}
	w.fs.Push(map[string]any{"type": typ, "user": SelfID, "channel": cc})
}

// PutConv adds a conversation without telling the client: one the viewer
// isn't in.
func (w *World) PutConv(c slack.Conversation) {
	c.IsMember = false
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, known := w.convLocked(c.ID); !known {
		w.convs = append(w.convs, c)
		w.lastRead[c.ID] = "0000000001.000000"
	}
}

// OpenConv puts a closed DM back in the sidebar: it has a new message.
func (w *World) OpenConv(ch string) {
	w.mu.Lock()
	c, ok := w.convLocked(ch)
	if !ok || c.IsOpen || !c.IsIM && !c.IsMPIM {
		w.mu.Unlock()
		return
	}
	c.IsOpen = true
	typ := "im_open"
	if c.IsMPIM {
		typ = "mpim_open"
	}
	cc := w.convOutLocked(*c)
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": typ, "user": SelfID, "channel": cc})
}

// Push sends the client a raw event; Team is the workspace's id.
func (w *World) Push(ev map[string]any) { w.fs.Push(ev) }
func (w *World) Team() string           { return TeamID }

// Beat keeps the client's socket from looking dead while nobody writes.
func (w *World) Beat() {
	w.fs.Push(map[string]any{"type": "pref_change", "name": "teams_beat", "value": ""})
	w.tellQuiet()
}

// StatusLine is what a user's status says.
type StatusLine struct {
	Text, Emoji string
	Until       time.Time // zero: nobody knows
	// Away is out of office, and Reply what who writes is told then.
	Away   bool
	Reply  string
	Paused bool // their notifications
}

// blocks is a text as Slack keeps an automatic reply.
func (l StatusLine) blocks() string {
	if !l.Away || l.Reply == "" {
		return ""
	}
	type m = map[string]any
	b, _ := json.Marshal([]m{{"type": "rich_text", "elements": []m{{"type": "rich_text_section", "elements": []m{{"type": "text", "text": l.Reply}}}}}})
	return string(b)
}

// SetPresence sets a user's presence and status line, telling the client only
// what changed.
func (w *World) SetPresence(id, presence string, l StatusLine) {
	end, away := int64(0), ""
	if !l.Until.IsZero() {
		end = l.Until.Unix()
	}
	if l.Away {
		away = slack.OutOfOffice
	}
	text, emoji, reply := l.Text, l.Emoji, l.blocks()
	w.mu.Lock()
	u, ok := w.users[id]
	if !ok {
		w.mu.Unlock()
		return
	}
	moved := u.Presence != presence
	said := u.Profile.StatusText != text || u.Profile.StatusEmoji != emoji || u.Profile.StatusExpiration != end ||
		u.Profile.StatusTextCanonical != away || u.Profile.OOOMessage != reply
	u.Profile.StatusText, u.Profile.StatusEmoji, u.Profile.StatusExpiration = text, emoji, end
	u.Profile.StatusTextCanonical, u.Profile.OOOMessage = away, reply
	cp := *u
	paused := w.hushed[id] != l.Paused
	if paused {
		if w.hushed == nil {
			w.hushed = map[string]bool{}
		}
		w.hushed[id] = l.Paused
	}
	w.mu.Unlock()
	if paused {
		from, to := int64(1), int64(1) // none
		if l.Paused {
			now := time.Now()
			from, to = now.Add(-time.Minute).Unix(), now.AddDate(1, 0, 0).Unix() // until told otherwise
		}
		w.fs.SetMemberDND(id, from, to)
		w.fs.Push(map[string]any{"type": "dnd_updated_user", "user": id, "dnd_status": map[string]any{"dnd_enabled": l.Paused, "next_dnd_start_ts": from, "next_dnd_end_ts": to}})
	}
	if said {
		w.fs.Push(map[string]any{"type": "user_change", "user": cp})
	}
	if moved {
		w.setPresence(id, presence)
	}
}

// Redraw gives a user another picture: set sets its addresses.
func (w *World) Redraw(id string, set func(*slack.User)) {
	w.mu.Lock()
	u, ok := w.users[id]
	if !ok {
		w.mu.Unlock()
		return
	}
	cp := *u
	set(&cp)
	u.Profile = cp.Profile
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": "user_change", "user": cp})
}

// SetStatusEnd sets when a user's status line ends, if they have one.
func (w *World) SetStatusEnd(id string, until time.Time) {
	w.mu.Lock()
	u, ok := w.users[id]
	if !ok || until.IsZero() || u.Profile.StatusText == "" && u.Profile.StatusEmoji == "" || u.Profile.StatusExpiration == until.Unix() {
		w.mu.Unlock()
		return
	}
	u.Profile.StatusExpiration = until.Unix()
	cp := *u
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": "user_change", "user": cp})
}

// Has reports whether ch holds the message ts.
func (w *World) Has(ch, ts string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.msgPtrLocked(ch, ts) != nil
}

// reaches reports whether ch is loaded back to ts.
func (w *World) reaches(ch, ts string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.hist[ch]
	return len(h) > 0 && !tsBefore(ts, h[len(h)-1].TS)
}

// uploads are the files the viewer uploaded as ids.
func (w *World) uploads(ids []string) (files []Upload, ok bool) {
	for _, id := range ids {
		up, ok := w.fs.File(id)
		if !ok {
			return nil, false
		}
		if up.Kept != nil {
			files = append(files, Upload{Name: up.Kept.Name, Own: up.Kept})
			continue
		}
		data := up.Data()
		if len(data) == 0 && up.Size > 0 { // kept for another run, and no longer there
			return nil, false
		}
		files = append(files, Upload{Name: orStr(up.Title, up.Name), Subtype: orStr(up.CompleteSubtype, up.Subtype), Data: data, Width: up.W, Height: up.H})
	}
	return files, true
}

// share is files.share: the uploads go to the service, and the message it
// made is stored.
func (w *World) share(f url.Values) any {
	ch := f.Get("channel")
	m := slack.Message{User: SelfID, ThreadTS: f.Get("thread_ts"), Text: f.Get("comment"), ClientMsgID: f.Get("client_msg_id")}
	if b := f.Get("blocks"); json.Valid([]byte(b)) {
		m.Blocks = json.RawMessage(b)
	}
	ids := strings.Split(f.Get("files"), ",")
	files, ok := w.uploads(ids)
	if !ok {
		return failMap("file_not_found")
	}
	gone := w.going(ch, m, f.Get("broadcast") == "true" || f.Get("broadcast") == "1", ids)
	if w.custom.Rewrite != nil {
		m = w.custom.Rewrite(ch, m)
	}
	ts, stored, err := w.custom.Remote.Share(ch, m, files)
	gone(err)
	if err != nil {
		return failMap("restricted_action")
	}
	for _, id := range ids {
		w.fs.Forget(id)
	}
	m.TS, m.Files = ts, stored // its GIFs too
	m.Blocks, _ = slack.CutGIFs(m.Blocks)
	if m.ThreadTS != "" && !strings.HasPrefix(ch, "C") {
		m.Subtype = "thread_broadcast"
	}
	m.Blocks = w.inText(m.Blocks)
	w.post(ch, m, true)
	return okMap()
}

// notePin keeps ch's pins as its messages say they are. w.mu is held.
func (w *World) notePin(ch string, m *slack.Message) {
	i := slices.IndexFunc(w.pins[ch], func(p livePin) bool { return p.TS == m.TS })
	if w.listsPins(ch) {
		if m.PinnedTo, m.PinnedInfo = nil, nil; i >= 0 {
			m.PinnedTo, m.PinnedInfo = w.pins[ch][i].info(ch)
		}
		return
	}
	defer w.pinsTabLocked(ch, len(w.pins[ch]) > 0)
	switch {
	case m.PinnedInfo == nil && i >= 0:
		w.pins[ch] = slices.Delete(w.pins[ch], i, i+1)
	case m.PinnedInfo != nil && i < 0:
		w.pins[ch] = append(w.pins[ch], livePin{TS: m.TS, By: m.PinnedInfo.PinnedBy, At: m.PinnedInfo.PinnedTS})
	}
	if m.PinnedInfo != nil {
		m.PinnedTo, m.PinnedInfo.Channel = []string{ch}, ch
	}
}

// pinsTabLocked has the client read ch's tabs again when its first pin came or
// its last one went: the Pins tab comes and goes with them. had: it had pins
// before. w.mu is held.
func (w *World) pinsTabLocked(ch string, had bool) {
	if w.custom == nil || had == (len(w.pins[ch]) > 0) {
		return
	}
	go w.fs.Push(map[string]any{"type": "channel_updated", "channel": ch, "event_ts": w.nextTSLocked()})
}

// remoteHits asks the service for messages matching a query, once per
// query, and keeps what this workspace doesn't have. partial: it hasn't
// answered yet, and wait wasn't set.
func (w *World) remoteHits(q searchQuery, wait bool) (out []searchHit, partial bool) {
	if w.custom == nil || w.custom.Search == nil || q.ask().empty() {
		return nil, false
	}
	ask := q.ask()
	text := fmt.Sprint(ask)
	w.mu.Lock()
	if w.found == nil || w.found.text != text || time.Since(w.found.at) > time.Minute {
		c := &foundCache{text: text, at: time.Now(), ready: make(chan struct{})}
		w.found = c
		go func() {
			hits := w.custom.Search(ask)
			w.mu.Lock()
			if c.hits = hits; hits == nil { // it failed: ask again the next time
				c.at = time.Time{}
			}
			w.mu.Unlock()
			close(c.ready)
		}()
	}
	c := w.found
	w.mu.Unlock()
	if wait {
		<-c.ready
	}
	select {
	case <-c.ready:
	default:
		return nil, true
	}
	for _, h := range c.hits {
		if !w.Has(h.Channel, h.Message.TS) {
			out = append(out, searchHit{ch: h.Channel, m: h.Message})
		}
	}
	return out, false
}

type foundCache struct {
	text  string
	at    time.Time
	ready chan struct{} // closed once hits are in
	hits  []Found
}

// state is what the viewer set up here and the service doesn't keep: their
// preferences and saved items. It holds no message.
type state struct {
	Owner string         `json:"owner,omitempty"` // whose
	Prefs map[string]any `json:"prefs"`
	Saved []savedState   `json:"saved"`
	// Drafts are the ones not sent; the scheduled are the service's.
	Drafts   []keptDraft          `json:"drafts,omitempty"`
	Threads  map[string]threadSub `json:"threads,omitempty"`
	Activity map[string]int64     `json:"activity,omitempty"`
	Cleared  map[string]int64     `json:"cleared,omitempty"`
	Statuses []plannedStatus      `json:"statuses,omitempty"`
	Awaited  []string             `json:"awaited,omitempty"`
	Visits   map[string]int64     `json:"visits,omitempty"`
}

type savedState struct {
	Channel   string `json:"channel"`
	TS        string `json:"ts"`
	Todo      string `json:"todo"`
	Created   int64  `json:"created"`
	Due       int64  `json:"due,omitempty"`
	Completed int64  `json:"completed,omitempty"`
	Archived  bool   `json:"archived,omitempty"`
	Remote    bool   `json:"remote,omitempty"`
}

// State is owner's own settings, for Restore at the next start.
func (w *World) State(owner string) ([]byte, error) {
	st := state{Owner: owner, Prefs: w.fs.Prefs(), Drafts: w.keptDrafts()}
	w.mu.Lock()
	for _, it := range w.saved {
		if it.ch != "" && it.ts != "" {
			st.Saved = append(st.Saved, savedState{it.ch, it.ts, it.todo, it.created, it.due, it.completed, it.archived, it.remote})
		}
	}
	st.Threads, st.Activity, st.Cleared = w.keptSubsLocked(), latest(w.actDone), latest(w.cleared)
	st.Statuses, st.Awaited, st.Visits = slices.Clone(w.planned), slices.Sorted(maps.Keys(w.awaited)), maps.Clone(w.visits)
	w.mu.Unlock()
	sort.Slice(st.Saved, func(i, j int) bool { return st.Saved[i].TS < st.Saved[j].TS })
	return json.Marshal(st)
}

// Restore puts back what State returned.
func (w *World) Restore(raw []byte) error {
	var st state
	if err := json.Unmarshal(raw, &st); err != nil {
		return err
	}
	w.SetPrefs(st.Prefs)
	for _, d := range st.Drafts {
		w.keepDraft(d)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.planned, w.awaited, w.visits = st.Statuses, map[string]bool{}, st.Visits
	for _, id := range st.Awaited {
		w.awaited[id] = true
	}
	for id, at := range st.Activity {
		w.actDone[id] = at
	}
	for k, s := range st.Threads {
		w.subs[k] = s
	}
	for id, at := range st.Cleared {
		w.cleared[id] = at
	}
	for ch, ms := range w.hist { // what came before the keywords were known
		w.keywordItemsLocked(ch, "", ms)
		for root, rs := range w.replies[ch] {
			w.keywordItemsLocked(ch, root, rs)
		}
	}
	for _, e := range w.activity { // the start's own list came before
		e.Archived = e.Archived || w.cleared[e.id] != 0
		if e.Unread && w.activityReadLocked(e.id, e.Type, e.ch, e.ts, e.thread) {
			e.Unread = false
		}
	}
	for _, x := range st.Saved {
		if _, ok := w.convLocked(x.Channel); ok {
			w.saved[x.Channel+"/"+x.TS] = &savedItem{ch: x.Channel, ts: x.TS, todo: x.Todo, created: x.Created, due: x.Due, completed: x.Completed, archived: x.Archived, remote: x.Remote}
		}
	}
	return nil
}

// SetPrefs changes the account's preferences before the client starts.
func (w *World) SetPrefs(p map[string]any) {
	w.fs.SetPrefs(p)
	w.learnKeywords()
}

// Pref is one of the viewer's settings, nil when unset.
func (w *World) Pref(name string) any { return w.fs.Prefs()[name] }

// fetch loads the messages a list names and this workspace doesn't have.
func (w *World) fetch(ids string) {
	if w.custom == nil || w.custom.Load == nil {
		return
	}
	var want []struct {
		Channel    string   `json:"channel"`
		Timestamps []string `json:"timestamps"`
	}
	_ = json.Unmarshal([]byte(ids), &want)
	left := 12
	for _, q := range want {
		for _, ts := range q.Timestamps {
			if left > 0 && !w.Has(q.Channel, ts) && strings.HasPrefix(q.Channel, "C") && w.custom.LoadThread != nil {
				left--
				_ = w.custom.LoadThread(q.Channel, ts)
			}
			for more := true; more && left > 0 && !w.Has(q.Channel, ts) && !w.reaches(q.Channel, ts); left-- {
				var err error
				if more, err = w.custom.Load(q.Channel, true); err != nil {
					break
				}
			}
		}
	}
}

// goesOut reports whether a draft is for somebody: one for a conversation that is
// only here, or for nobody yet, tells the service nothing.
func (w *World) goesOut(destinations string) bool {
	var to []struct {
		Channel string   `json:"channel_id"`
		Users   []string `json:"user_ids"`
	}
	if json.Unmarshal([]byte(destinations), &to) != nil {
		return false
	}
	return slices.ContainsFunc(to, func(d struct {
		Channel string   `json:"channel_id"`
		Users   []string `json:"user_ids"`
	}) bool {
		return len(d.Users) > 0 || d.Channel != "" && (w.custom.Local == nil || !w.custom.Local(d.Channel))
	})
}

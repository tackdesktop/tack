package demo

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/some-du6e/clack/internal/slack"
)

// Place is where a channel can be made: a team, with the sidebar section
// its channels are in.
type Place struct {
	ID, Name        string
	Public, Private bool // the kinds the viewer may make there
}

// Channels is what a Remote may also do with channels. An error refuses the
// action.
type Channels interface {
	Places() []Place
	// Create makes a channel and brings it into the workspace.
	Create(place, name string, private bool) (ch string, err error)
	// Show puts a channel in the viewer's sidebar or takes it out.
	Show(ch string, on bool) error
	Describe(ch, text string) error
	DeleteChannel(ch string) error
	// May lists the viewer's permissions in ch, "" for the workspace's.
	May(ch string) []string
}

func (w *World) channels() Channels {
	if w.custom == nil {
		return nil
	}
	c, _ := w.custom.Remote.(Channels)
	return c
}

// channelsDo are the writes Channels has a method for.
func channelsDo(method string) bool {
	switch method {
	case "conversations.create", "conversations.join", "conversations.leave", "conversations.bulkLeave", "conversations.setTopic", "conversations.delete":
		return true
	}
	return false
}

// mayPerms answers a permission question with what is granted of asked.
func (w *World) mayPerms(ch string, asked []string) any {
	allowed := []string{}
	if !w.custom.ReadOnly {
		for _, p := range w.channels().May(ch) {
			if asked == nil || slices.Contains(asked, p) {
				allowed = append(allowed, p)
			}
		}
	}
	return okMap("allowed", allowed, "allowed_per_team", map[string]any{})
}

// channelAPI answers the methods Channels is about.
func (w *World) channelAPI(method string, f url.Values) (out any, handled bool) {
	c := w.channels()
	if c == nil {
		return nil, false
	}
	refused := func() (any, bool) { return failMap("restricted_action"), true }
	ch := f.Get("channel")
	isChannel := strings.HasPrefix(ch, "C")
	switch method {
	case "permissions.info":
		var asked []string
		_ = json.Unmarshal([]byte(f.Get("permissions")), &asked)
		if asked == nil {
			asked = []string{}
		}
		return w.mayPerms(orStr(f.Get("channel_id"), ch), asked), true
	case "conversations.validateName":
		name := strings.TrimSpace(f.Get("name"))
		if code := w.badName(name); code != "" {
			return failMap(code), true
		}
		return okMap("channel_name", name), true
	}
	if w.custom.ReadOnly {
		return nil, false
	}
	switch method {
	case "conversations.create":
		name := strings.TrimSpace(f.Get("name"))
		if code := w.badName(name); code != "" {
			return failMap(code), true
		}
		id, err := c.Create(f.Get("place"), name, f.Get("is_private") == "true")
		if err != nil {
			return refused()
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if made, ok := w.convLocked(id); ok {
			return okMap("channel", w.convOutLocked(*made)), true
		}
		return failMap("internal_error"), true
	case "conversations.join":
		w.mu.Lock()
		conv, ok := w.convLocked(ch)
		in := ok && conv.IsMember
		w.mu.Unlock()
		if !ok {
			return failMap("channel_not_found"), true
		}
		if !in {
			if c.Show(ch, true) != nil {
				return refused()
			}
			w.JoinConv(ch)
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		conv, _ = w.convLocked(ch)
		return okMap("channel", w.convOutLocked(*conv), "already_in_channel", in), true
	case "conversations.leave":
		if !isChannel {
			return nil, false // a group chat: Settings has it
		}
		if c.Show(ch, false) != nil {
			return refused()
		}
		return w.leave(ch), true
	case "conversations.bulkLeave":
		for _, id := range strings.Split(f.Get("channels"), ",") {
			if id = strings.TrimSpace(id); !strings.HasPrefix(id, "C") {
				continue
			}
			if c.Show(id, false) != nil {
				return refused()
			}
			w.leave(id)
		}
		return okMap(), true
	case "conversations.setTopic":
		if !isChannel || c.Describe(ch, f.Get("topic")) != nil {
			return refused()
		}
		return w.describe(ch, f.Get("topic")), true
	case "conversations.delete":
		if !isChannel || c.DeleteChannel(ch) != nil {
			return refused()
		}
		w.DropConv(ch)
		return okMap(), true
	}
	return nil, false
}

// badName is why a new channel can't be called name, "" when it can.
func (w *World) badName(name string) string {
	switch {
	case name == "":
		return "invalid_name_required"
	case len([]rune(name)) > 50: // Teams' limit
		return "invalid_name_maxlength"
	case strings.ContainsAny(name, `~#%&*{}+/\:<>?|'",`) || strings.Contains(name, "..") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") || strings.HasSuffix(name, "."):
		return "invalid_name_specials"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.convs {
		if c.Name == name && !c.IsIM && !c.IsMPIM {
			return "name_taken"
		}
	}
	return ""
}

func (w *World) describe(ch, text string) any {
	w.mu.Lock()
	c, ok := w.convLocked(ch)
	if !ok {
		w.mu.Unlock()
		return failMap("channel_not_found")
	}
	c.Topic = &slack.Purpose{Value: text, Creator: SelfID, LastSet: w.now().Unix()}
	cc := w.convOutLocked(*c)
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": "channel_updated", "channel": ch, "updates": map[string]any{"topic": cc.Topic}})
	return okMap("channel", cc)
}

// JoinConv makes the viewer a member of a channel the workspace knows.
func (w *World) JoinConv(ch string) {
	w.mu.Lock()
	c, ok := w.convLocked(ch)
	if !ok || c.IsMember {
		w.mu.Unlock()
		return
	}
	c.IsMember = true
	cc := w.convOutLocked(*c)
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": "channel_joined", "channel": cc})
}

// LeaveConv takes a channel out of the sidebar.
func (w *World) LeaveConv(ch string) { w.leave(ch) }

// DropConv removes a channel that no longer exists.
func (w *World) DropConv(ch string) {
	w.mu.Lock()
	n := len(w.convs)
	w.convs = slices.DeleteFunc(w.convs, func(c slack.Conversation) bool { return c.ID == ch })
	gone := len(w.convs) < n
	w.mu.Unlock()
	if gone {
		w.fs.Push(map[string]any{"type": "channel_deleted", "channel": ch})
	}
}

// RenameConv gives a channel the name it has elsewhere.
func (w *World) RenameConv(ch, name, topic string) {
	w.mu.Lock()
	c, ok := w.convLocked(ch)
	if !ok {
		w.mu.Unlock()
		return
	}
	named, described := c.Name != name, c.Topic == nil || c.Topic.Value != topic
	c.Name = name
	w.mu.Unlock()
	if named {
		w.fs.Push(map[string]any{"type": "channel_rename", "channel": map[string]any{"id": ch, "name": name}})
	}
	if described {
		w.describe(ch, topic)
	}
}

// File puts a channel in a sidebar section, made when it isn't there,
// unless the viewer keeps it in another.
func (w *World) File(ch, section, name string) {
	w.mu.Lock()
	var in *liveSection
	for _, s := range w.sections {
		if slices.Contains(s.Channels, ch) {
			w.mu.Unlock()
			return
		}
		if s.ID == section {
			in = s
		}
	}
	if in == nil {
		in = &liveSection{ID: section, Name: name, Type: "standard"}
		w.sections = append(w.sections, in)
	}
	in.Channels = append(in.Channels, ch)
	w.mu.Unlock()
	w.fs.Push(map[string]any{"type": "channel_sections_channels_upserted"})
}

// SetSections replaces the sidebar's sections with what the service has now.
func (w *World) SetSections(secs []Section) {
	w.mu.Lock()
	var was []liveSection
	for _, s := range w.sections {
		was = append(was, *s)
	}
	w.ws.Sections, w.sections = secs, nil
	w.seedSections()
	same := len(was) == len(w.sections)
	for i := 0; same && i < len(was); i++ {
		s := w.sections[i]
		same = was[i].ID == s.ID && was[i].Name == s.Name && slices.Equal(was[i].Channels, s.Channels)
	}
	w.mu.Unlock()
	if !same {
		w.fs.Push(map[string]any{"type": "channel_sections_channels_upserted"})
	}
}

// SetRead sets how far the viewer read ch without telling the client,
// which asks when it connects.
func (w *World) SetRead(ch, ts string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastRead[ch], w.seedRead[ch] = ts, ts
}

// RenameGroup gives a group chat the name it has elsewhere.
func (w *World) RenameGroup(ch, name string) {
	w.Rename(ch, name)
	w.fs.Push(map[string]any{"type": "channel_rename", "channel": map[string]any{"id": ch, "name": name}})
}

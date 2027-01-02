// Package teams puts Microsoft Teams behind Clack: it takes conversations
// and messages in the shape Teams' chat service sends them, translates them
// to Slack's, and turns what the viewer writes back into Teams' HTML.
//
// Teams is read through a browser page the viewer signed in to (browser.go,
// remote.go) and never written to. fixture.go is a made-up tenant for the
// demo and the tests.
package teams

import (
	"strings"

	"github.com/some-du6e/clack/internal/slack"
)

// Message is a chat-service message resource (NewMessage / listMessages).
type Message struct {
	ID               string     `json:"id"`   // ms epoch
	From             string     `json:"from"` // contact URL or bare MRI
	ConversationLink string     `json:"conversationLink"`
	MessageType      string     `json:"messagetype"`
	ContentType      string     `json:"contenttype"`
	Content          string     `json:"content"`
	ClientMessageID  string     `json:"clientmessageid,omitempty"`
	IMDisplayName    string     `json:"imdisplayname,omitempty"`
	Properties       Properties `json:"properties"`

	Event       string             `json:"-"` // a Slack subtype: someone joined, a new name
	Attachments []slack.Attachment `json:"-"`
	Files       []slack.File       `json:"-"`
	acts        map[string]cardAct // what its cards' buttons do
	pics        map[string]string  // and where their pictures are
	pinned      int64              // when, in seconds
	pinnedBy    string             // MRI
	call        *callNote          // a call that ended, in a group
	forwards    []forward
	by          string   // who brought somebody in, or changed the name; MRI
	was         string   // the name there was
	with        []string // the others of the same event, MRIs, before From
}

// others are who an event of people names besides From.
func (m Message) others() []string {
	if m.by == "" {
		return m.with
	}
	return append([]string{m.by}, m.with...)
}

// Properties are the message properties the bridge reads. Mentions is a
// JSON array inside a string, as Teams sends it.
type Properties struct {
	Subject  string    `json:"subject,omitempty"`
	Title    string    `json:"title,omitempty"` // an announcement's, over the subject
	Mentions string    `json:"mentions,omitempty"`
	Emotions []Emotion `json:"emotions,omitempty"`
	EditTime int64     `json:"edittime,omitempty"`
}

type Emotion struct {
	Key   string        `json:"key"`
	Users []EmotionUser `json:"users"`
}

type EmotionUser struct {
	MRI  string `json:"mri"`
	Time int64  `json:"time"`
}

type Mention struct {
	Type        string `json:"@type"`
	ItemID      int    `json:"itemid"`
	MRI         string `json:"mri"`
	MentionType string `json:"mentionType"`
	DisplayName string `json:"displayName,omitempty"`
}

type User struct {
	MRI, Name, Title, Email string
	Presence                string // Available, Busy, Away…
}

type Team struct {
	ID, Name string
	Group    string // its Microsoft 365 group
	Rights   Rights
	Channels []Channel
	Tags     []Tag
}

// Rights is what the viewer may do with a team's channels.
type Rights struct{ Add, AddPrivate, Edit, Delete, People bool }

type Channel struct {
	ID, Name, Description string
	Private               bool
	Shared                bool     // with other teams
	General               bool     // the team's first, which can't be renamed
	Hidden                bool     // not in the viewer's list
	Notify                string   // what of it notifies: demo.NotifyAll, NotifyMentions, NotifyNothing
	Replies               bool     // and the replies too
	Substrate             string   // where a private channel is managed
	Role                  int      `json:",omitempty"` // the viewer's in a private one: roleMember, roleOwner; 0: Teams didn't say
	Members               []string // MRIs; nil is everyone
	Created               int64    `json:",omitempty"` // 0: Teams didn't say
	Tabs                  []Tab    `json:",omitempty"` // the apps and pages pinned to it
}

// Tab is an app or a page at the top of a channel. Link is where it opens
// outside Teams, "" when only Teams shows it.
type Tab struct{ ID, Name, Link string }

// Chat is a 1:1 chat, a group chat or a meeting's chat.
type Chat struct {
	ID, Topic string
	Members   []string // MRIs, the viewer included
	Direct    bool     // a 1:1 chat
	Meeting   bool
	Join      string // a meeting's link
	Open      bool   // in the sidebar; the others are a search away
	Left      bool   `json:",omitempty"` // a group the viewer isn't in any more
	Created   int64  `json:",omitempty"`
}

func (c Chat) oneOnOne() bool { return c.Direct || strings.HasSuffix(c.ID, "@unq.gbl.spaces") }

// other is who a 1:1 chat is with. The id names both people; the member
// list may carry a third (an app, someone who replaced an account).
func (c Chat) other(self string) string {
	if a, z, ok := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(c.ID, "19:"), "@unq.gbl.spaces"), "_"); ok && strings.HasSuffix(c.ID, "@unq.gbl.spaces") {
		for _, oid := range []string{a, z} {
			for _, m := range c.Members {
				if m != self && strings.HasSuffix(m, ":"+oid) {
					return m
				}
			}
		}
	}
	for _, m := range c.Members {
		if m != self {
			return m
		}
	}
	return self
}

// Folder is a section the viewer made in Teams, or their favourites.
type Folder struct {
	ID, Name  string
	Favorites bool
	Convs     []string // conversation ids
}

// Tenant is what the bridge loads at start.
type Tenant struct {
	Name, Domain string
	Self         string // MRI
	Users        []User
	Teams        []Team
	Chats        []Chat
	Folders      []Folder             // the viewer's own sections
	Messages     map[string][]Message // conversation id -> oldest first, replies included
	Unread       map[string]int       // newest messages not read yet
	LastRead     map[string]int64     // or: when the viewer last read an unread conversation (ms)
	Huddles      map[string]underway  `json:"-"` // those going on
}

// mriOf is the MRI at the end of a contact URL, or raw itself.
func mriOf(raw string) string {
	if i := strings.LastIndex(raw, "/contacts/"); i >= 0 {
		return raw[i+len("/contacts/"):]
	}
	return raw
}

// rootOf is the root message a channel reply hangs from ("" for a post or a
// chat message): the ;messageid= suffix of its conversation link.
func rootOf(m Message) string {
	_, root, ok := strings.Cut(m.ConversationLink, ";messageid=")
	if !ok || root == m.ID {
		return ""
	}
	return root
}

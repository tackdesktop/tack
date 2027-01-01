package demo

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// Sections is implemented by a Remote that keeps the sidebar's sections: a
// change is made there first, and the sidebar then shows what it has.
type Sections interface {
	CreateSection(name, emoji string) (id string, err error)
	RenameSection(id, name, emoji string) error
	DeleteSection(id string) error
	// PlaceSection puts a section right before next, or at the end.
	PlaceSection(id, next string) error
	// File puts a conversation in a section (StarsSection: the favourites),
	// out of the one it was in, or takes it out.
	File(ch, section string, in bool) error
}

// StarsSection stands for the favourites.
const StarsSection = "stars"

func (w *World) filing() Sections {
	if w.custom == nil || w.custom.ReadOnly {
		return nil
	}
	s, _ := w.custom.Remote.(Sections)
	return s
}

// file is a section menu's write.
func (w *World) file(s Sections, method string, f url.Values) any {
	refused := failMap("restricted_action")
	id := f.Get("channel_section_id")
	name, emoji := strings.TrimSpace(f.Get("name")), strings.Trim(f.Get("emoji"), ":")
	switch method {
	case "users.channelSections.create":
		if name == "" {
			return failMap("invalid_name")
		}
		id, err := s.CreateSection(name, emoji)
		if err != nil {
			return refused
		}
		if next := f.Get("next_channel_section_id"); next != "" {
			_ = s.PlaceSection(id, next) // it is made, wherever it is
		}
		return okMap("channel_section_id", id)
	case "users.channelSections.set":
		if !f.Has("name") { // its place in the list
			if !f.Has("next_channel_section_id") || s.PlaceSection(id, f.Get("next_channel_section_id")) != nil {
				return refused
			}
			return okMap()
		}
		if name == "" || s.RenameSection(id, name, emoji) != nil {
			return refused
		}
		return okMap()
	case "users.channelSections.delete":
		if s.DeleteSection(id) != nil {
			return refused
		}
		return okMap()
	case "users.channelSections.channels.bulkUpdate":
		type move struct {
			Section  string   `json:"channel_section_id"`
			Channels []string `json:"channel_ids"`
		}
		var ins, rem []move
		if json.Unmarshal([]byte(orJSON(f.Get("insert"), "[]")), &ins) != nil || json.Unmarshal([]byte(orJSON(f.Get("remove"), "[]")), &rem) != nil {
			return failMap("invalid_arguments")
		}
		var moved []string
		for _, m := range ins {
			for _, ch := range m.Channels {
				if s.File(ch, m.Section, true) != nil {
					return refused
				}
				moved = append(moved, ch)
			}
		}
		for _, m := range rem {
			for _, ch := range m.Channels {
				if !slices.Contains(moved, ch) && s.File(ch, m.Section, false) != nil { // a move took it out already
					return refused
				}
			}
		}
		return okMap()
	}
	return refused
}

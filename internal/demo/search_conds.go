package demo

import (
	"slices"
	"strings"
)

// The modifiers that aren't a word, a date, nor whose or where: with:, to:,
// dm:, is:, has:, hasmy:, type:, threads: and any of them, or in: and from:,
// with a minus before.

// cond is one of them.
type cond struct {
	key, val string
	not      bool
}

// scene is what they are about, read once for a search.
type scene struct {
	people map[string][]string        // of each conversation that isn't a channel
	wrote  map[string]map[string]bool // who wrote in each thread, by "channel/first message"
	saved  map[string]string          // what the viewer saved, by "channel/message": a savedItem's todo
}

func (w *World) sceneOf(cs []cond) *scene {
	s := &scene{people: map[string][]string{}, wrote: map[string]map[string]bool{}, saved: map[string]string{}}
	with := false
	for _, c := range cs {
		with = with || c.key == "with"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.convs {
		if c := &w.convs[i]; c.IsIM || c.IsMPIM {
			s.people[c.ID] = w.membersLocked(c)
		} else if with {
			for root, rs := range w.replies[c.ID] {
				by := map[string]bool{}
				for _, m := range rs {
					by[m.User] = true
				}
				s.wrote[c.ID+"/"+root] = by
			}
			for _, m := range w.hist[c.ID] {
				if m.ReplyCount == 0 {
					continue
				}
				by := s.wrote[c.ID+"/"+m.TS]
				if by == nil {
					by = map[string]bool{}
					s.wrote[c.ID+"/"+m.TS] = by
				}
				by[m.User] = true
				for _, u := range m.ReplyUsers {
					by[u] = true
				}
			}
		}
	}
	for k, it := range w.saved {
		if !it.archived {
			s.saved[k] = it.todo
		}
	}
	return s
}

// anyOf are the modifiers of which one is enough: a file is of one type, and a
// message goes to one place. A message can have a link and a file, and a
// conversation is with everybody who is in it.
var anyOf = map[string]bool{"type": true, "to": true, "dm": true, "creator": true}

func (s *scene) match(cs []cond, h searchHit) bool {
	asked, got := map[string]bool{}, map[string]bool{}
	for _, c := range cs {
		yes, known := s.holds(c, h)
		switch {
		case !known: // what isn't known here narrows nothing
		case c.not:
			if yes {
				return false
			}
		case anyOf[c.key]:
			asked[c.key], got[c.key] = true, got[c.key] || yes
		case !yes:
			return false
		}
	}
	for k := range asked {
		if !got[k] {
			return false
		}
	}
	return true
}

func (s *scene) holds(c cond, h searchHit) (yes, known bool) {
	people, direct := s.people[h.ch]
	switch c.key {
	case "in":
		return h.ch == c.val, true
	case "from", "creator":
		return h.m.User == c.val, true
	case "with":
		if direct {
			return hasStr(people, c.val), true
		}
		root := h.m.ThreadTS
		if root == "" {
			root = h.m.TS
		}
		by := s.wrote[h.ch+"/"+root]
		return by[c.val] || h.m.ThreadTS != "" && h.m.User == c.val, true
	case "to":
		return direct && h.m.User != c.val && hasStr(people, c.val), true
	case "dm":
		return direct && len(people) <= 2 && hasStr(people, c.val), true
	case "has":
		return hasKind(h.m, c.val)
	case "hasmy":
		for _, r := range h.m.Reactions {
			if base, _, _ := strings.Cut(r.Name, "::"); base == strings.Trim(c.val, ":") && hasStr(r.Users, SelfID) {
				return true, true
			}
		}
		return false, true
	case "type":
		for _, f := range h.m.Files {
			if (fileQuery{types: map[string]bool{c.val: true}}).wants(fileKind(f)) {
				return true, true
			}
		}
		return false, true
	case "threads":
		return h.m.ThreadTS != "" && h.m.ThreadTS != h.m.TS, c.val == "replies"
	case "is":
		switch todo := s.saved[h.ch+"/"+h.m.TS]; c.val {
		case "thread":
			return h.m.ThreadTS != "", true
		case "dm":
			return direct, true
		case "saved":
			return todo == "saved", true
		case "todos":
			return todo == "to_do", true
		}
	}
	return false, false
}

// shared are the conversations of who is asked for in with:, for the service,
// which doesn't know it: nil for those of the viewer, in all of them, and when
// there are too many to name.
func (s *scene) shared(cs []cond) []string {
	var who []string
	for _, c := range cs {
		if c.key == "with" && !c.not && c.val != SelfID {
			who = append(who, c.val)
		}
	}
	if len(who) == 0 {
		return nil
	}
	var out []string
	for ch, people := range s.people {
		all := true
		for _, u := range who {
			all = all && hasStr(people, u)
		}
		if all {
			out = append(out, ch)
		}
	}
	if len(out) > 30 {
		return nil
	}
	slices.Sort(out) // the same question, in the same words
	return out
}

// named is who v names, by their id, handle or whole name; v when nobody is.
func (w *World) named(v string) string {
	if p, ok := w.person(v); ok {
		return p.ID
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.userLocked(v); ok {
		return v
	}
	name, id := foldText(v), ""
	for _, u := range w.users {
		for _, n := range []string{u.Name, u.RealName, u.Profile.DisplayName} {
			if n != "" && foldText(n) == name && (id == "" || u.ID < id) {
				id = u.ID
			}
		}
	}
	if id == "" {
		return v
	}
	return id
}

// joinedLocked is whether the viewer is in a conversation; a file of theirs may
// be in none.
func (w *World) joinedLocked(ch string) bool {
	if ch == "" {
		return true
	}
	c, _ := w.convLocked(ch)
	return c != nil && (c.IsMember || !c.IsChannel && !c.IsGroup || c.IsIM || c.IsMPIM)
}

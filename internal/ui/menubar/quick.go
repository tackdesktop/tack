package menubar

import (
	"encoding/json"
	"sync"
)

// The two menus outside the menu bar proper: the icon at its right end
// (NSStatusItem) and the Dock icon's. Both are small lists remade when what
// they show changes.

// Entry is one line of a quick menu.
type Entry struct {
	Title                  string
	Sep, Disabled, Checked bool
	Header                 bool // a heading: smaller, can't be chosen
	Sub                    []Entry
	Do                     func() // runs on its own goroutine
}

type entryJSON struct {
	Title    string      `json:"title,omitempty"`
	Sep      bool        `json:"sep,omitempty"`
	Disabled bool        `json:"disabled,omitempty"`
	Checked  bool        `json:"checked,omitempty"`
	Header   bool        `json:"header,omitempty"`
	ID       int         `json:"id,omitempty"`
	Sub      []entryJSON `json:"sub,omitempty"`
}

// quickActs is what a menu's lines do. The set before the last is kept: it
// may be on screen when the menu is remade.
type quickActs struct {
	now, before map[int]func()
}

var quick struct {
	mu   sync.Mutex
	next int
	acts [2]quickActs // the status item's, the Dock's
}

const (
	quickStatus = iota
	quickDock
)

func quickSpec(which int, list []Entry) string {
	quick.mu.Lock()
	defer quick.mu.Unlock()
	acts := map[int]func(){}
	var walk func([]Entry) []entryJSON
	walk = func(list []Entry) []entryJSON {
		out := make([]entryJSON, 0, len(list))
		for _, e := range list {
			j := entryJSON{Title: e.Title, Sep: e.Sep, Disabled: e.Disabled, Checked: e.Checked, Header: e.Header, Sub: walk(e.Sub)}
			if e.Do != nil {
				quick.next++
				j.ID = quick.next
				acts[j.ID] = e.Do
			}
			out = append(out, j)
		}
		return out
	}
	j := walk(list)
	q := &quick.acts[which]
	q.before, q.now = q.now, acts
	raw, _ := json.Marshal(j)
	return string(raw)
}

// chooseQuick runs what line id does. AppKit's main thread: it hands off.
func chooseQuick(id int) {
	quick.mu.Lock()
	defer quick.mu.Unlock()
	for _, q := range quick.acts {
		for _, m := range []map[int]func(){q.now, q.before} {
			if f := m[id]; f != nil {
				go f()
				return
			}
		}
	}
}

// SetStatus shows the icon in the menu bar with label next to it ("" for
// none), tip as its tooltip and list as its menu. Any goroutine.
func SetStatus(label, tip string, list []Entry) { setStatus(label, tip, quickSpec(quickStatus, list)) }

// HideStatus takes the icon away.
func HideStatus() { hideStatus() }

// SetDock makes list the Dock icon's menu, above what macOS puts there.
func SetDock(list []Entry) { setDock(quickSpec(quickDock, list)) }

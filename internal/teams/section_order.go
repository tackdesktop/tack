package teams

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/some-du6e/clack/internal/demo"
)

// The sidebar's order. Teams keeps its folders' among themselves; where the
// teams, the meetings, the conversations and the apps are between them is kept
// here, with the viewer's settings.

const (
	sectionOrderPref = "tack_section_order"
	channelsID       = "L0DEMOCHAN" // Slack's own section, which every sidebar has (demo seedSections)
)

// weave is the order saved, brought up to date with now's: the ones own says are
// in now's order among themselves, and what only now has goes after the one it
// follows there, of own's if it is one.
func weave(saved, now []string, own func(string) bool) []string {
	out := slices.Clone(saved)
	theirs := only(now, func(id string) bool { return own(id) && slices.Contains(saved, id) })
	for i, id := range out {
		if slices.Contains(theirs, id) {
			out[i] = ""
		}
	}
	for i, id := range out {
		if id == "" {
			out[i], theirs = theirs[0], theirs[1:]
		}
	}
	for i, id := range now {
		if slices.Contains(out, id) {
			continue
		}
		before := now[:i]
		if own(id) {
			if mine := only(before, own); len(mine) > 0 {
				before = mine
			} else if first := slices.IndexFunc(out, own); first >= 0 {
				out = slices.Insert(out, first, id)
				continue
			}
		}
		at := 0
		if len(before) > 0 {
			at = slices.Index(out, before[len(before)-1]) + 1
		}
		out = slices.Insert(out, at, id)
	}
	return out
}

func only(ids []string, keep func(string) bool) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !keep(id) })
}

// ownFolders reports the sections that are folders the viewer made.
func (b *Bridge) ownFolders() func(string) bool {
	b.umu.RLock()
	defer b.umu.RUnlock()
	own := map[string]bool{}
	for _, f := range b.tenant.Folders {
		if !f.Favorites {
			own[slackID("L", f.ID)] = true
		}
	}
	return func(id string) bool { return own[id] }
}

// order is every section's place: the ones shown now, and where the ones that
// aren't were.
func (b *Bridge) order(secs []demo.Section) []string {
	var now, saved []string
	for _, s := range secs {
		now = append(now, s.ID)
	}
	if b.sess != nil {
		if v, _ := b.sess.World.Pref(sectionOrderPref).(string); v != "" {
			saved = strings.Split(v, ",")
		}
	}
	if saved == nil {
		return now
	}
	return weave(saved, now, b.ownFolders())
}

// arranged is secs where the viewer put them.
func (b *Bridge) arranged(secs []demo.Section) []demo.Section {
	at := map[string]int{}
	for i, id := range b.order(secs) {
		at[id] = i
	}
	slices.SortStableFunc(secs, func(x, y demo.Section) int { return at[x.ID] - at[y.ID] })
	return secs
}

// PlaceSection is demo.Sections'. The folders' order is Teams' too, and has to
// be taken there first.
func (b *Bridge) PlaceSection(id, next string) error {
	b.placing.Lock()
	defer b.placing.Unlock()
	w := b.sess.World
	kept := w.Pref(sectionOrderPref)
	was := b.order(b.everySection()) // not of them arranged: what is new would be looked for twice
	i := slices.Index(was, id)
	if i < 0 || id == next {
		return errFolder
	}
	now := slices.Delete(slices.Clone(was), i, i+1)
	to := len(now)
	if next != "" {
		if to = slices.Index(now, next); to < 0 {
			return errFolder
		}
	}
	now = slices.Insert(now, to, id)
	w.SetPrefs(map[string]any{sectionOrderPref: strings.Join(now, ",")})
	own := b.ownFolders()
	if mine := only(now, own); !slices.Equal(only(was, own), mine) {
		if err := b.orderFolders(mine); err != nil {
			w.SetPrefs(map[string]any{sectionOrderPref: kept})
			w.SetSections(b.sections())
			return err
		}
	}
	w.SetSections(b.sections())
	return nil
}

// orderFolders has Teams keep the viewer's folders in ids' order, the others
// where they are.
func (b *Bridge) orderFolders(ids []string) error {
	_, now, err := b.refile(func(l folderList) (*folderWrite, error) {
		order := slices.Clone(l.Order)
		if len(order) == 0 {
			for _, f := range l.Folders {
				order = append(order, f.ID)
			}
		}
		was := l.made()
		var want []string
		for _, id := range ids {
			if f, ok := l.find(ownFolder(id)); ok {
				want = append(want, f.ID)
			}
		}
		want = weave(want, was, func(string) bool { return false }) // one made meanwhile stays by its neighbour
		if slices.Equal(was, want) {
			return nil, nil
		}
		for i, id := range order {
			if slices.Contains(was, id) {
				order[i], want = want[0], want[1:]
			}
		}
		return &folderWrite{http.MethodPost, "", obj{"actions": []any{obj{"action": "ReorderFolders", "newFoldersOrder": append(order, want...)}}}}, nil
	})
	if errors.Is(err, errUnseen) {
		return nil
	}
	if err != nil {
		return err
	}
	var got []string
	for _, id := range now.made() {
		got = append(got, slackID("L", id))
	}
	if len(now.Order) > 0 && !slices.Equal(only(got, func(id string) bool { return slices.Contains(ids, id) }), only(ids, func(id string) bool { return slices.Contains(got, id) })) {
		return errFolder
	}
	return nil
}

// made are the folders the viewer made, in order.
func (l folderList) made() []string {
	var out []string
	for _, f := range l.Folders {
		if f.Type == "UserCreated" {
			out = append(out, f.ID)
		}
	}
	return out
}

// FixedSection reports a team's section, or the meetings'.
func (b *Bridge) FixedSection(id string) bool {
	if id == meetingsID {
		return true
	}
	b.umu.RLock()
	defer b.umu.RUnlock()
	for i := range b.tenant.Teams {
		if b.sectionOf(i) == id {
			return true
		}
	}
	return false
}

// HomeSection is the section ch is in while no folder has it ("": its kind's),
// and whether a folder can have it: what is only in this app can't be in one.
func (b *Bridge) HomeSection(ch string) (string, bool) {
	if _, ok := b.convOf(ch); !ok {
		return "", false
	}
	return b.homeOf(ch), true
}

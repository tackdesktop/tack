package teams

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// The viewer's own sections and their favourites are Teams' conversation
// folders: what is filed here is filed there. The requests are Rusty Teams'
// (crates/chatsvc/src/pins).

const (
	starsID     = "L0TEAMSSTARS"
	meetingsID  = "L0TEAMSMEETINGS"
	folderQuery = "supportsAdditionalSystemGeneratedFolders=true&supportsSliceItems=true"
)

var folderPath = regexp.MustCompile(`^/api/csa/[a-z0-9-]+/api/v1/teams/users/me/conversationFolders(/[^/]+)?$`)

// allowedFolders is the rule for these writes, on a host already checked.
func allowedFolders(method string, u *url.URL) bool {
	m := folderPath.FindStringSubmatch(u.EscapedPath())
	if m == nil || u.RawQuery != folderQuery {
		return false
	}
	if m[1] == "" {
		return method == http.MethodPost
	}
	return method == http.MethodPut || method == http.MethodDelete
}

type rawFolder struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"folderType"`
	Deleted bool   `json:"isDeleted"`
	Items   []struct {
		Conversation string `json:"conversationId"`
	} `json:"conversationFolderItems"`
}

func (f rawFolder) has(conv string) bool {
	for _, it := range f.Items {
		if it.Conversation == conv {
			return true
		}
	}
	return false
}

// folderList is every folder, in the viewer's order.
type folderList struct {
	Version json.RawMessage `json:"folderHierarchyVersion"` // a number, or one in a string
	Folders []rawFolder     `json:"conversationFolders"`
	Order   []string        `json:"conversationFolderOrder"`
}

func (l folderList) version() int64 {
	s := strings.Trim(string(l.Version), `" `)
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		f, _ := strconv.ParseFloat(s, 64)
		n = int64(f)
	}
	return n
}

func (l folderList) find(match func(rawFolder) bool) (rawFolder, bool) {
	i := slices.IndexFunc(l.Folders, match)
	if i < 0 {
		return rawFolder{}, false
	}
	return l.Folders[i], true
}

// parseFolders reads a list that came on its own, or as a list's part.
//
// Some lists have the order beside the folders, and not with them: order.
func parseFolders(raw json.RawMessage, order ...string) folderList {
	var l folderList
	if json.Unmarshal(raw, &l) != nil || len(l.Folders) == 0 {
		l = folderList{}
		_ = json.Unmarshal(raw, &l.Folders)
	}
	if len(l.Order) == 0 {
		l.Order = order
	}
	l.Folders = slices.DeleteFunc(l.Folders, func(f rawFolder) bool { return f.Deleted })
	at := map[string]int{}
	for i, id := range l.Order {
		at[id] = i + 1
	}
	sort.SliceStable(l.Folders, func(i, j int) bool { return at[l.Folders[i].ID] < at[l.Folders[j].ID] })
	return l
}

// folders are what raw, the chat list's part, has of them, or Teams' answer.
func (r *Remote) folders(ctx context.Context, raw json.RawMessage, order []string) folderList {
	if l := parseFolders(raw, order...); len(l.Folders) > 0 {
		return l
	}
	l, err := r.readFolders(ctx)
	if err != nil {
		log.Printf("teams: sem as seções: %v", err)
	}
	return l
}

func (r *Remote) foldersURL(id string) string {
	u := r.csa + "/api/v1/teams/users/me/conversationFolders"
	if id != "" {
		u += "/" + url.PathEscape(id)
	}
	return u + "?" + folderQuery
}

func (r *Remote) readFolders(ctx context.Context) (folderList, error) {
	var raw json.RawMessage
	if err := r.do(ctx, "seções", "GET", audCSA, r.foldersURL(""), nil, &raw); err != nil {
		return folderList{}, err
	}
	return parseFolders(raw), nil
}

// shownFolders are the ones the viewer made and their favourites.
func shownFolders(l folderList) []Folder {
	var out []Folder
	for _, f := range l.Folders {
		if f.Type != "Favorites" && f.Type != "UserCreated" {
			continue
		}
		x := Folder{ID: f.ID, Name: f.Name, Favorites: f.Type == "Favorites"}
		for _, it := range f.Items {
			x.Convs = append(x.Convs, it.Conversation)
		}
		out = append(out, x)
	}
	return out
}

// folderWrite is one change: id is the folder's, or none.
type folderWrite struct {
	method, id string
	fields     obj
}

// writeFolders makes the change plan answers for what Teams has now (none: it
// is so already), and returns what Teams has then. A change made elsewhere in
// between has it planned again.
func (r *Remote) writeFolders(ctx context.Context, plan func(folderList) (*folderWrite, error)) (was, now folderList, err error) {
	for try := 0; ; try++ {
		if was, err = r.readFolders(ctx); err != nil {
			return was, was, err
		}
		if was.version() == 0 {
			return was, was, errors.New("teams: as seções vieram sem versão")
		}
		w, err := plan(was)
		if err != nil || w == nil {
			return was, was, err
		}
		body := obj{"folderHierarchyVersion": was.version(), "supportsAdditionalSystemGeneratedFolders": true, "supportsSliceItems": true}
		for k, v := range w.fields {
			body[k] = v
		}
		err = r.do(ctx, "seções", w.method, audCSA, r.foldersURL(w.id), body, nil)
		var st statusError
		if errors.As(err, &st) && st.status == http.StatusPreconditionFailed && try == 0 {
			continue
		}
		if err != nil {
			return was, was, err
		}
		for again := range 3 { // the change is made: only seeing it can fail
			if again > 0 && !sleep(ctx, time.Duration(again)*rereadRest) {
				break
			}
			if now, err = r.readFolders(ctx); err == nil {
				return was, now, nil
			}
		}
		return was, was, errUnseen
	}
}

// errUnseen is a change that was made and couldn't be read back.
var errUnseen = errors.New("teams: a seção mudou, mas não consegui reler as seções")

var rereadRest = time.Second

var errFolder = errors.New("teams: o Teams não guardou a mudança na seção")

// refile is writeFolders with the sidebar following it.
func (b *Bridge) refile(plan func(folderList) (*folderWrite, error)) (was, now folderList, err error) {
	ctx, cancel := context.WithTimeout(b.ctx, 40*time.Second)
	defer cancel()
	b.fileMu.Lock()
	defer b.fileMu.Unlock()
	was, now, err = b.remote.writeFolders(ctx, plan)
	if errors.Is(err, errUnseen) {
		go func() { // the sidebar follows when Teams answers
			if sleep(b.ctx, 20*time.Second) {
				b.refreshChannels(b.ctx)
			}
		}()
	}
	if err != nil {
		log.Printf("teams: %v", err)
		return was, now, err
	}
	b.filed(now)
	return was, now, nil
}

var (
	elsewhereSoon  = time.Second      // notices come in bursts
	elsewhereRest  = 10 * time.Second // and of more than the sections
	elsewhereAgain = 5 * time.Minute  // one may not come at all
)

// changedElsewhere reads the sections again: something of the viewer's changed in
// Teams, which doesn't say what.
func (b *Bridge) changedElsewhere() {
	l := b.live
	l.mu.Lock()
	wait, on := max(elsewhereSoon, elsewhereRest-time.Since(l.filedAt)), l.refiling
	l.refiling = true
	l.mu.Unlock()
	if on {
		return
	}
	go func() {
		ok := sleep(b.ctx, wait)
		l.mu.Lock()
		l.refiling = false // what comes from here on isn't in what is read now
		l.mu.Unlock()
		if ok {
			b.readSections(b.ctx)
		}
	}()
}

// sectionsAreOld reports that nobody has looked at the sections in a while.
func (b *Bridge) sectionsAreOld() bool {
	b.live.mu.Lock()
	defer b.live.mu.Unlock()
	return time.Since(b.live.filedAt) > elsewhereAgain
}

func (b *Bridge) readSections(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b.fileMu.Lock() // a list read before a change of the sections would undo it here
	defer b.fileMu.Unlock()
	b.live.mu.Lock()
	b.live.filedAt = time.Now()
	b.live.mu.Unlock()
	l, err := b.remote.readFolders(ctx)
	if err != nil {
		log.Printf("teams: %v", err)
		return
	}
	if len(l.Folders) > 0 {
		b.filed(l)
	}
}

// filed has the sidebar show l.
func (b *Bridge) filed(l folderList) {
	shown := shownFolders(l)
	b.umu.Lock()
	if len(l.Order) == 0 { // it doesn't say: they stay as they are
		at := func(f Folder) int {
			if i := slices.IndexFunc(b.tenant.Folders, func(x Folder) bool { return x.ID == f.ID }); i >= 0 {
				return i
			}
			return len(b.tenant.Folders)
		}
		slices.SortStableFunc(shown, func(x, y Folder) int { return at(x) - at(y) })
	}
	same := slices.EqualFunc(b.tenant.Folders, shown, func(x, y Folder) bool {
		return x.ID == y.ID && x.Name == y.Name && x.Favorites == y.Favorites && slices.Equal(x.Convs, y.Convs)
	})
	b.tenant.Folders = shown
	b.umu.Unlock()
	if !same {
		b.sess.World.SetSections(b.sections())
	}
}

// folderOrder is the order that a general list may have beside the folders. What
// isn't a list of ids is none, and the rest of the answer stands.
type folderOrder []string

func (o *folderOrder) UnmarshalJSON(raw []byte) error {
	var ids []string
	if json.Unmarshal(raw, &ids) == nil {
		*o = ids
	}
	return nil
}

func ownFolder(id string) func(rawFolder) bool {
	return func(f rawFolder) bool { return f.Type == "UserCreated" && slackID("L", f.ID) == id }
}

func (b *Bridge) sectionName(name, emoji string) string {
	e := ""
	for _, x := range strings.Split(b.hexByEmoji[emoji], "-") {
		if n, err := strconv.ParseInt(x, 16, 32); err == nil {
			e += string(rune(n))
		}
	}
	return strings.TrimSpace(e + " " + name) // Teams' sections have no emoji of their own that maps to one
}

// CreateSection, RenameSection, DeleteSection and File are demo.Sections.
func (b *Bridge) CreateSection(name, emoji string) (string, error) {
	name = b.sectionName(name, emoji)
	was, now, err := b.refile(func(folderList) (*folderWrite, error) {
		return &folderWrite{http.MethodPost, "", obj{"folderName": name, "emojiMetadataId": "", "actions": []any{obj{"action": "AddFolder"}}}}, nil
	})
	if err != nil {
		return "", err
	}
	made, ok := now.find(func(f rawFolder) bool {
		_, old := was.find(func(o rawFolder) bool { return o.ID == f.ID })
		return !old && f.Type == "UserCreated" && f.Name == name
	})
	if !ok {
		return "", errFolder
	}
	return slackID("L", made.ID), nil
}

func (b *Bridge) RenameSection(id, name, emoji string) error {
	name = b.sectionName(name, emoji)
	_, now, err := b.refile(func(l folderList) (*folderWrite, error) {
		f, ok := l.find(ownFolder(id))
		if !ok {
			return nil, errFolder
		}
		return &folderWrite{http.MethodPut, f.ID, obj{"folderName": name, "emojiMetadataId": ""}}, nil
	})
	if errors.Is(err, errUnseen) {
		return nil
	}
	if err != nil {
		return err
	}
	if f, ok := now.find(ownFolder(id)); !ok || f.Name != name {
		return errFolder
	}
	return nil
}

func (b *Bridge) DeleteSection(id string) error {
	_, now, err := b.refile(func(l folderList) (*folderWrite, error) {
		f, ok := l.find(ownFolder(id))
		if !ok {
			return nil, errFolder
		}
		return &folderWrite{http.MethodDelete, f.ID, nil}, nil
	})
	if errors.Is(err, errUnseen) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, still := now.find(ownFolder(id)); still {
		return errFolder
	}
	return nil
}

func (b *Bridge) File(ch, section string, in bool) error {
	if onlyHere(ch) {
		return b.fileHere(ch, section, in)
	}
	conv, ok := b.convOf(ch)
	if !ok {
		return errFolder
	}
	target := ownFolder(section)
	if section == demo.StarsSection || section == starsID {
		target = func(f rawFolder) bool { return f.Type == "Favorites" }
	} else if !strings.HasPrefix(section, "L") {
		return errFolder
	}
	filing := func(f rawFolder) bool { return (f.Type == "Favorites" || f.Type == "UserCreated") && f.has(conv) }
	home := b.homeOf(ch) == section // its team's, or the meetings': out of any folder is in it
	_, now, err := b.refile(func(l folderList) (*folderWrite, error) {
		to, found := l.find(target)
		if !found && !home {
			return nil, errFolder
		}
		var acts []any
		if in && found && !to.has(conv) {
			acts = append(acts, obj{"action": "AddItem", "folderId": to.ID, "itemId": conv})
		}
		for _, f := range l.Folders { // a conversation is in one of them
			if filing(f) && (in && f.ID != to.ID || !in && f.ID == to.ID) {
				acts = append(acts, obj{"action": "RemoveItem", "folderId": f.ID, "itemId": conv})
			}
		}
		if len(acts) == 0 {
			return nil, nil
		}
		return &folderWrite{http.MethodPost, "", obj{"actions": acts}}, nil
	})
	if errors.Is(err, errUnseen) {
		return nil
	}
	if err != nil {
		return err
	}
	to, found := now.find(target)
	if found && to.has(conv) != in {
		return errFolder
	}
	return nil
}

// homeOf is the section ch is in when no folder has it.
func (b *Bridge) homeOf(ch string) string {
	c, _, inTeam := b.channel(ch)
	conv, _ := b.convOf(ch)
	b.umu.RLock()
	defer b.umu.RUnlock()
	if inTeam {
		return b.sectionOf(c.team)
	}
	if slices.ContainsFunc(b.tenant.Chats, func(c Chat) bool { return c.ID == conv && c.Meeting }) {
		return meetingsID
	}
	return ""
}

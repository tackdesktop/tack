package demo

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// Files: every file shared in the demo's history (pictures, PDFs, the
// canvases and lists posted in channels), for the channel's Files & links
// tab (search.modules.files with search_context desktop_files_channel_tab),
// search's Files results, files.info and the tab's Links
// (conversations.searchLinks). The Files page's canvases and lists are
// the fake's (fakeslack's canvas and list stores hold the demo's own).

// sharedFile is a file and where it was shared.
type sharedFile struct {
	f      slack.File
	ch, ts string
	kept   bool // in the conversation's folder, in no message here
}

// filesLocked is every shared file, newest first, each once (where it
// was first shared).
func (w *World) filesLocked() []sharedFile {
	var out []sharedFile
	seen := map[string]bool{}
	add := func(ch string, m slack.Message) {
		for _, f := range m.Files {
			if f.ID == "" || seen[f.ID] {
				continue
			}
			seen[f.ID] = true
			if f.User == "" {
				f.User = m.User // who shared it
			}
			out = append(out, sharedFile{f: f, ch: ch, ts: m.TS})
		}
	}
	var chans []string
	for ch := range w.hist {
		chans = append(chans, ch)
	}
	sort.Strings(chans)
	for _, ch := range chans {
		ms := w.hist[ch]
		for i := len(ms) - 1; i >= 0; i-- { // oldest first: the first share wins
			add(ch, ms[i])
		}
		for _, rs := range w.replies[ch] {
			for _, r := range rs {
				add(ch, r)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return tsBefore(out[j].ts, out[i].ts) })
	return out
}

// bareLink is a link to compare: without what comes after "?".
func bareLink(link string) string {
	link, _, _ = strings.Cut(link, "?")
	return strings.ToLower(link)
}

// shelvedWith adds to the shared files the ones kept for ch no message here
// has (kept for no conversation, with ch ""), by when they were last changed.
func shelvedWith(shared []sharedFile, ch string, shelf []slack.File) []sharedFile {
	if len(shelf) == 0 {
		return shared
	}
	seen := map[string]bool{}
	for _, s := range shared {
		if s.ch == ch || ch == "" {
			seen[bareLink(s.f.URLPrivate)] = true
		}
	}
	out := shared
	for _, f := range shelf {
		if !seen[bareLink(f.URLPrivate)] {
			out = append(out, sharedFile{f: f, ch: ch, ts: strconv.FormatInt(f.Created, 10) + ".000000", kept: true})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return tsBefore(out[j].ts, out[i].ts) })
	return out
}

// fileItemLocked is a file as search.modules.files and files.info carry
// it: the file, with when and where it was shared.
func (w *World) fileItemLocked(sf sharedFile) map[string]any {
	b, _ := json.Marshal(sf.f)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["timestamp"] = tsMicros(sf.ts) / 1e6
	if m["created"] == nil || m["created"] == float64(0) {
		m["created"] = tsMicros(sf.ts) / 1e6
	}
	key := "channels"
	if c, ok := w.convLocked(sf.ch); ok {
		switch {
		case c.IsIM:
			key = "ims"
		case c.IsMPIM || c.IsPrivate:
			key = "groups"
		}
	}
	m[key] = []string{sf.ch}
	m["shares"] = map[string]any{map[bool]string{true: "private", false: "public"}[key != "channels"]: map[string]any{
		sf.ch: []any{map[string]any{"ts": sf.ts, "channel_name": w.convNameLocked(sf.ch), "reply_count": 0}}}}
	if sf.kept {
		m["shares"] = map[string]any{}
	}
	if sf.ch == "" {
		delete(m, key)
	}
	m["is_public"] = key == "channels"
	m["file_access"] = "visible"
	return m
}

func (w *World) convNameLocked(id string) string {
	if c, ok := w.convLocked(id); ok {
		return c.Name
	}
	return ""
}

// fileQuery is a search.modules.files query: a searchQuery, and the types
// and the author as files have them.
type fileQuery struct {
	searchQuery
	mine            bool // creator: the viewer
	types, notTypes map[string]bool
}

func (w *World) parseFileQuery(q string) fileQuery {
	o := fileQuery{searchQuery: w.parseQuery(q), types: map[string]bool{}, notTypes: map[string]bool{}}
	for _, c := range o.conds {
		switch {
		case c.key == "type" && c.not:
			o.notTypes[c.val] = true
		case c.key == "type":
			o.types[c.val] = true
		case c.key == "creator" && !c.not && c.val == SelfID:
			o.mine = true
		}
	}
	return o
}

// where is the one conversation asked for, "" for none or more than one.
func (o fileQuery) where() string {
	if len(o.in) == 1 {
		return o.in[0]
	}
	return ""
}

// of is whether a file is by, where and when it was asked for; its type and
// its words are for others to say.
func (o fileQuery) of(sf sharedFile) bool {
	if len(o.in) > 0 && !hasStr(o.in, sf.ch) || len(o.from) > 0 && !hasStr(o.from, sf.f.User) {
		return false
	}
	at := time.Unix(max(sf.f.Timestamp, sf.f.Created, sf.f.Updated), 0)
	if at.Unix() == 0 { // one that came with a message, as fileItemLocked has it
		at = time.UnixMicro(tsMicros(sf.ts))
	}
	if at.Before(o.from0) || !o.to0.IsZero() && !at.Before(o.to0) {
		return false
	}
	asked, by := false, false // creator: one of them is enough
	for _, c := range o.conds {
		switch c.key {
		case "with", "in", "from", "creator":
			yes, _ := o.scene.holds(c, searchHit{ch: sf.ch, m: slack.Message{User: sf.f.User, TS: sf.ts}})
			if c.key == "creator" && !c.not {
				asked, by = true, by || yes
			} else if yes == c.not {
				return false
			}
		}
	}
	return !asked || by
}

// fileKind is a file's search type: images, videos, pdfs, quip (canvas),
// lists, documents.
func fileKind(f slack.File) string {
	switch {
	case f.Mode == "quip" || f.Filetype == "quip":
		return "quip"
	case f.Mode == "list" || f.Filetype == "list":
		return "lists"
	case strings.HasPrefix(f.Mimetype, "image/"):
		return "images"
	case strings.HasPrefix(f.Mimetype, "video/"):
		return "videos"
	case strings.HasPrefix(f.Mimetype, "audio/"):
		return "audio"
	case f.Filetype == "pdf":
		return "pdfs"
	}
	switch strings.ToLower(f.Filetype) {
	case "eml", "msg":
		return "emails"
	case "xls", "xlsx", "xlsm", "xlsb", "csv", "ods", "tsv", "numbers":
		return "spreadsheets"
	case "ppt", "pptx", "pptm", "ppsx", "odp", "key":
		return "presentations"
	}
	return "documents"
}

// wants reports whether a file of kind k is asked for. Asked for documents
// alone, spreadsheets and the like are documents too.
func (o fileQuery) wants(k string) bool {
	if o.notTypes[k] {
		return false
	}
	if len(o.types) == 0 || o.types[k] {
		return true
	}
	switch k {
	case "emails":
		return o.types["documents"]
	case "spreadsheets", "presentations", "pdfs":
		return o.types["documents"] && !o.types["spreadsheets"] && !o.types["presentations"] && !o.types["pdfs"]
	}
	return false
}

// searchFiles answers search.modules.files for the channel tab and the
// search results; the Files page's canvas and list browsers (type:quip,
// type:lists) go on to the fake, which has the demo's.
func (w *World) searchFiles(f url.Values) (any, bool) {
	q := f.Get("query")
	tab := f.Get("search_context") == "desktop_files_channel_tab"
	if !tab && w.custom == nil && (strings.Contains(q, "type:quip") || strings.Contains(q, "type:lists")) {
		return nil, false
	}
	o := w.parseFileQuery(q)
	count, _ := strconv.Atoi(f.Get("count"))
	if count <= 0 && f.Get("count") != "0" {
		count = 20
	}
	page, _ := strconv.Atoi(f.Get("page"))
	page = max(page, 1)
	where, mine := o.where(), f.Get("search_only_my_channels") == "true"
	more := tab && w.deepen(where, q, page*count, func() int {
		w.mu.Lock()
		defer w.mu.Unlock()
		n := 0
		for _, sf := range w.filesLocked() {
			if sf.ch == where && o.wants(fileKind(sf.f)) {
				n++
			}
		}
		return n
	})
	var shelf []slack.File
	late := false
	if tab && w.custom != nil && w.custom.Shelf != nil && where != "" {
		shelf = w.custom.Shelf(where)
	}
	found := map[string]bool{} // by what is inside them too, which only who found them knows
	others := f.Get("shared_with_you") == "1"
	if w.custom != nil && w.custom.Docs != nil && !tab && len(o.in) == 0 && (len(o.from) == 0 || o.text != "") && !(others && o.text == "") {
		shelf, late = w.custom.Docs(o.text, o.mine || o.text == "")
		for _, f := range shelf {
			found[bareLink(f.URLPrivate)] = true
		}
	}
	w.mu.Lock()
	var items []map[string]any
	for _, sf := range shelvedWith(w.filesLocked(), where, shelf) {
		if !o.of(sf) || others && sf.f.User == SelfID || mine && !w.joinedLocked(sf.ch) {
			continue
		}
		if !o.wants(fileKind(sf.f)) {
			continue
		}
		text := foldText(sf.f.Title + " " + sf.f.Name)
		match := true
		for _, wd := range o.terms {
			match = match && strings.Contains(text, wd)
		}
		match = match || found[bareLink(sf.f.URLPrivate)]
		if !match || slices.ContainsFunc(o.not, func(wd string) bool { return strings.Contains(text, wd) }) {
			continue
		}
		items = append(items, w.fileItemLocked(sf))
	}
	w.mu.Unlock()
	if f.Get("sort") == "timestamp" && f.Get("sort_dir") == "asc" {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	}
	total := len(items)
	pages := 1
	if count > 0 {
		pages = max(1, (total+count-1)/count)
		from := min((page-1)*count, total)
		items = items[from:min(from+count, total)]
	} else {
		items = nil
	}
	if items == nil {
		items = []map[string]any{}
	}
	if more { // older ones are still to be read
		pages = max(pages, page+1)
	}
	return okMap("items", items, "pagination", map[string]any{"total_count": total, "page": page, "page_count": pages,
		"per_page": count, "first": 1, "last": total, "late": late}), true
}

// fileInfo answers files.info for a picture or PDF from the history; the
// canvases and lists are the fake's.
func (w *World) fileInfo(f url.Values) (any, bool) {
	id := f.Get("file")
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, sf := range w.filesLocked() {
		if sf.f.ID != id {
			continue
		}
		if k := fileKind(sf.f); k == "quip" || k == "lists" {
			return nil, false
		}
		return okMap("file", w.fileItemLocked(sf), "comments", []any{}, "response_metadata", map[string]any{"next_cursor": ""}), true
	}
	return nil, false
}

var linkRE = regexp.MustCompile(`<(https?://[^|>]+)(?:\|([^>]*))?>`)

// searchLinks answers conversations.searchLinks: the links in a
// channel's messages, newest first, titled by their unfurl or text.
func (w *World) searchLinks(f url.Values) any {
	ch := f.Get("channel_id")
	q := strings.ToLower(strings.TrimSpace(f.Get("query")))
	page, _ := strconv.Atoi(f.Get("page"))
	page = max(page, 1)
	more := w.deepen(ch, "links", page*linksPage, func() int { return w.linksIn(ch) })
	w.mu.Lock()
	var all []slack.Message
	all = append(all, w.hist[ch]...)
	for _, rs := range w.replies[ch] {
		all = append(all, rs...)
	}
	w.mu.Unlock()
	sort.SliceStable(all, func(i, j int) bool { return tsBefore(all[j].TS, all[i].TS) })
	items := []map[string]any{}
	seen := map[string]bool{}
	for _, m := range all {
		titles := map[string]string{}
		for _, a := range m.Attachments {
			if a.FromURL != "" {
				titles[a.FromURL] = a.Title
			}
		}
		for _, l := range linkRE.FindAllStringSubmatch(m.Text, -1) {
			u := l[1]
			if seen[u] {
				continue
			}
			title := titles[u]
			if title == "" {
				title = l[2]
			}
			if title == "" {
				title = u
			}
			if q != "" && !strings.Contains(strings.ToLower(title+" "+u), q) {
				continue
			}
			seen[u] = true
			items = append(items, map[string]any{"url": u, "title": title, "timestamp": m.TS, "ts": m.TS, "user": m.User, "channel_id": ch})
		}
	}
	if w.custom == nil {
		return okMap("items", items, "pagination", map[string]any{"page": 1, "page_count": 1, "total_count": len(items), "next_cursor": ""})
	}
	total := len(items)
	pages := max(1, (total+linksPage-1)/linksPage)
	if more {
		pages = max(pages, page+1)
	}
	items = items[min((page-1)*linksPage, total):min(page*linksPage, total)]
	return okMap("items", items, "pagination", map[string]any{"page": page, "page_count": pages, "total_count": total, "next_cursor": ""})
}

const (
	linksPage = 50
	deepest   = 6 // pages of history read for one page of files or links
	digAgain  = 10 * time.Minute
)

func (w *World) linksIn(ch string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range w.hist[ch] {
		n += len(linkRE.FindAllStringIndex(m.Text, -1))
	}
	return n
}

// deepen reads back in a conversation's history until have is want: its files
// and links are those of the messages here. It reports whether there is more
// to read. The same what isn't looked for further back at every message that
// comes: one that has few would end up read whole.
func (w *World) deepen(ch, what string, want int, have func() int) bool {
	if w.custom == nil || w.custom.Load == nil || ch == "" || want <= 0 {
		return false
	}
	more, err := w.custom.Load(ch, false)
	if err != nil || !more || have() >= want {
		return more && err == nil
	}
	key := fmt.Sprint(ch, " ", want, " ", what)
	d, mine := w.digs(key)
	if !mine { // it was looked for, or is being
		<-d.done
		more, err = w.custom.Load(ch, false)
		return more && err == nil
	}
	whole := false
	defer func() {
		if !whole {
			w.mu.Lock()
			delete(w.dug, key)
			w.mu.Unlock()
		}
		close(d.done)
	}()
	for range deepest {
		if more, err = w.custom.Load(ch, true); err != nil || !more || have() >= want {
			break
		}
	}
	whole = err == nil
	return more && whole
}

// dig is a looking back in a conversation.
type dig struct {
	at   time.Time
	done chan struct{}
}

// digs is the last looking for key, and whether it is the caller's to do.
func (w *World) digs(key string) (d *dig, mine bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(w.dug, func(_ string, d *dig) bool { return now.Sub(d.at) > digAgain })
	if d = w.dug[key]; d != nil {
		return d, false
	}
	if w.dug == nil {
		w.dug = map[string]*dig{}
	}
	d = &dig{now, make(chan struct{})}
	w.dug[key] = d
	return d, true
}

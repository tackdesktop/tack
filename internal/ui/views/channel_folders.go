package views

import (
	"context"
	"image"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// Folders, one more Attachment type, where a channel keeps its files in folders (Tack:
// its team's site). Slack's channels have none. The rows are the tab's own, the folders
// first; over them is where one is, as Slack's Breadcrumbs (ui/bbm.go).

const cfFolders = "folders"

// cfInFolder begins the IDs of its rows: the same file can be in another browser too.
const cfInFolder = "in:"

// cfPagesAgain is how many pages are read at once, to have as much as there was.
const cfPagesAgain = 20

// cfPlace is a folder on the way to the one shown.
type cfPlace struct {
	id, name, web string
	at            layout.Position // where its list was left
	had           int             // and how much of it there was
	gap           bool            // the ones between, that a search doesn't tell
	crumb         widget.Clickable
}

type cfFolderBrowser struct {
	data  async[core.FolderPage]
	way   []*cfPlace // from the channel's own folder on
	items []fileItem
	of    map[string]core.FolderItem // by the row's ID
	next  string
	shown string // the folder and the words items are of
	asked string // what was asked last
	taken bool   // and its answer is in items
	back  bool   // the list goes where it was left
	kind  widget.Clickable
	web   widget.Clickable
}

func (b *cfFolderBrowser) here() *cfPlace { return b.way[len(b.way)-1] }

func (b *cfFolderBrowser) loading() bool { _, ok, _ := b.data.get(); return !ok || b.data.busy() }

func (v *ChannelFiles) hasFolders() bool {
	a := v.h.Core()
	return a != nil && !v.preview && a.HasFolder(v.ch)
}

// loadFolder reads the folder one is in, or what follows what was read of it.
func (v *ChannelFiles) loadFolder(next string) {
	a, b := v.h.Core(), &v.folders
	if a == nil {
		return
	}
	if len(b.way) == 0 {
		name := v.ch
		if c, ok := a.Conv(v.ch); ok {
			name = c.Name
		}
		b.way = []*cfPlace{{name: name}}
	}
	ask := core.FolderAsk{Channel: v.ch, ID: b.here().id, Words: v.query, Next: next}
	again := 0                                                // as far as it was read before
	if what := ask.ID + "\x00" + ask.Words; what != b.shown { // else it is read again under what is shown
		b.shown, b.items, b.of, b.next = what, nil, nil, ""
		if b.back {
			again = b.here().had
		}
	} else if next == "" {
		again = len(b.items)
	}
	b.asked, b.taken = next, false
	b.data.load(v.h, next != "", func(ctx context.Context) (core.FolderPage, error) {
		p, err := a.InFolder(ctx, ask)
		for n := 1; err == nil && p.Next != "" && len(p.Items) < again && n < cfPagesAgain; n++ {
			ask.Next = p.Next
			more, err := a.InFolder(ctx, ask)
			if err != nil {
				break // the rest is there to ask for
			}
			p.Items, p.Next = append(p.Items, more.Items...), more.Next
		}
		return p, err
	})
}

func (b *cfFolderBrowser) apply() {
	p, ok, err := b.data.get()
	if !ok || b.taken || b.data.busy() {
		return
	}
	b.taken = true
	if err != nil {
		return
	}
	if b.asked == "" {
		b.items, b.of = nil, map[string]core.FolderItem{}
	}
	for _, it := range p.Items {
		f := fileItem{it.File}
		f.ID = cfInFolder + f.ID
		if _, twice := b.of[f.ID]; twice {
			continue
		}
		b.of[f.ID] = it
		b.items = append(b.items, f)
	}
	b.next = p.Next
	if len(b.way) == 1 && p.Web != "" {
		b.way[0].web = p.Web
	}
}

// enter goes into a folder; what was found in a search is left behind.
func (v *ChannelFiles) enter(it core.FolderItem) {
	b := &v.folders
	if v.query == "" {
		b.here().at, b.here().had = v.list.Position, len(b.items)
	} else {
		b.here().at, b.here().had = layout.Position{}, 0
	}
	if it.Below {
		b.way = append(b.way, &cfPlace{name: "…", gap: true})
	}
	b.way = append(b.way, &cfPlace{id: it.ID, name: it.Name, web: it.Permalink})
	v.list.Position = layout.Position{}
	v.goThere()
}

// backTo goes back to the i-th folder of the way.
func (v *ChannelFiles) backTo(i int) {
	b := &v.folders
	if i < 0 || i >= len(b.way)-1 && v.query == "" || b.way[i].gap {
		return
	}
	b.back = i < len(b.way)-1
	b.way = b.way[:i+1]
	v.goThere()
}

// goThere reads the folder one went to, with the search box empty.
func (v *ChannelFiles) goThere() {
	v.search.ed.SetText("")
	v.search.last, v.sug.open = "", false
	if v.query != "" {
		v.resetSearch() // the other browsers had the words too
		return
	}
	v.loadFolder("")
}

// updateFolders answers the folders' clicks.
func (v *ChannelFiles) updateFolders(gtx C) {
	b := &v.folders
	if b.kind.Clicked(gtx) {
		v.setType(cfFolders)
	}
	if v.typ != cfFolders {
		return
	}
	b.apply()
	if b.back && b.taken {
		b.back = false
		v.list.Position = b.here().at
	}
	if b.web.Clicked(gtx) && len(b.way) > 0 && b.here().web != "" {
		v.openLink(b.here().web)
	}
	for i, p := range b.way {
		if p.crumb.Clicked(gtx) {
			v.backTo(i)
			return
		}
	}
	for i := range b.items {
		it := &b.items[i]
		c := v.rows[it.ID]
		if c == nil {
			continue
		}
		dl, menu := c.download.Clicked(gtx), c.menu.Clicked(gtx)
		if ph, ok := v.h.(popups.Host); ok && dl {
			popups.DownloadFile(ph, cfStored(it))
		}
		if menu {
			v.openFolderMenu(it, v.fv.buttonRect(&c.menu, c.menuSize))
		}
		if c.row.Clicked(gtx) && !dl && !menu {
			v.openInFolder(it)
			return
		}
	}
}

// cfStored is a row's file to download.
func cfStored(it *fileItem) *richtext.File {
	f := cfRich(it)
	f.ID = strings.TrimPrefix(f.ID, cfInFolder)
	return f
}

// openInFolder is a row's click: into a folder, or the file.
func (v *ChannelFiles) openInFolder(it *fileItem) {
	if e := v.folders.of[it.ID]; e.Folder {
		v.enter(e)
		return
	}
	f := *it
	f.ID = strings.TrimPrefix(f.ID, cfInFolder)
	v.open(f)
}

func (v *ChannelFiles) openFolderMenu(it *fileItem, btn image.Rectangle) {
	ph, ok := v.h.(popups.Host)
	if !ok || it.Permalink == "" {
		return
	}
	link := it.Permalink
	items := []popups.MenuItem{
		{Label: nsFiles.T("Open in browser"), Do: func() { v.openLink(link) }},
		{Label: nsExplorerLnk.T("Copy link"), DoCtx: func(gtx layout.Context) {
			cdCopy(gtx, link)
			v.h.Toast(nsExplorerLnk.T("Link copied to clipboard"))
		}},
	}
	ph.ShowOverlay(popups.NewMenuOpts(ph, items, popups.MenuOpts{Anchor: btn, Width: 240,
		Popover: "right-bottom", OffsetX: 4, TryOpposite: true}))
}

// folderRows are the rows of the folder one is in.
func (v *ChannelFiles) folderRows() []cfRow {
	b := &v.folders
	rows := []cfRow{{key: "way", kind: cfrWay}}
	_, _, err := b.data.get()
	switch {
	case len(b.items) > 0:
		for i := range b.items {
			rows = append(rows, cfRow{key: b.items[i].ID, kind: cfrFile, file: &b.items[i], first: i == 0, last: i == len(b.items)-1})
		}
		if b.next != "" {
			rows = append(rows, cfRow{key: "pagination", kind: cfrPagination})
		}
	case b.loading() || !b.taken:
		rows = append(rows, cfRow{key: "list-loading", kind: cfrLoading})
	case err != nil:
		rows = append(rows, cfRow{key: "list-failed", kind: cfrFailed, title: i18n.Own("This folder couldn’t be opened", "Não foi possível abrir esta pasta")})
	case v.query != "":
		rows = append(rows, cfRow{key: "list-empty", kind: cfrEmpty, empty: i18n.Own("Nothing in this folder for “", "Nada nesta pasta para “") + v.query + "”."})
	default:
		rows = append(rows, cfRow{key: "list-empty", kind: cfrEmpty, empty: i18n.Own("This folder is empty.", "Esta pasta está vazia.")})
	}
	return rows
}

// wayRow is where one is: each folder but the last goes back to it. When they don't all
// fit, the ones after the first give their place to "…", which goes to the last of them.
func (v *ChannelFiles) wayRow(gtx C) D {
	b := &v.folders
	w := gtx.Constraints.Max.X
	open := nsFiles.T("Open in browser")
	if b.here().web == "" {
		open = ""
	} else {
		w -= v.th.Measure(gtx, 13, wReg, open) + gtx.Dp(16)
	}
	sep := gtx.Dp(16 + 2*4)
	width := func(p *cfPlace, last bool) int {
		if last {
			return v.th.Measure(gtx, 15, wBold, p.name)
		}
		return v.th.Measure(gtx, 15, wReg, p.name)
	}
	total := 0
	for i, p := range b.way {
		total += width(p, i == len(b.way)-1)
		if i > 0 {
			total += sep
		}
	}
	from := 1 // the first shown after the channel's own
	dots := v.th.Measure(gtx, 15, wReg, "…")
	for total > w && from < len(b.way)-1 {
		total -= width(b.way[from], false) + sep
		if from == 1 {
			total += dots + sep
		}
		from++
	}
	var ch []layout.FlexChild
	link := func(gtx C, c *widget.Clickable, size unit.Sp, label string) D {
		return c.Layout(gtx, func(gtx C) D {
			pointerCursor(gtx)
			d := v.label(gtx, size, wReg, v.p.Link, label)
			if c.Hovered() {
				y := d.Size.Y - gtx.Dp(2)
				fill(gtx, image.Rect(0, y, d.Size.X, y+max(1, gtx.Dp(1))), v.p.Link)
			}
			return d
		})
	}
	crumb := func(p *cfPlace, label string, last bool) {
		if len(ch) > 0 {
			ch = append(ch, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx C) D { return v.icon(gtx, "caret-right", 16, v.p.Muted) })
			}))
		}
		if last {
			ch = append(ch, layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = 0
				return v.label(gtx, 15, wBold, v.p.Text, label)
			}))
			return
		}
		if p.gap {
			ch = append(ch, layout.Rigid(func(gtx C) D { return v.label(gtx, 15, wReg, v.p.Muted, label) }))
			return
		}
		ch = append(ch, layout.Rigid(func(gtx C) D { return link(gtx, &p.crumb, 15, label) }))
	}
	for i, p := range b.way {
		switch {
		case i == 0 || i >= from:
			crumb(p, p.name, i == len(b.way)-1)
		case i == from-1:
			for j := i; j > 0 && p.gap; j-- { // the last of them that can be gone to
				if !b.way[j].gap {
					p = b.way[j]
				}
			}
			crumb(p, "…", false)
		}
	}
	if open != "" {
		ch = append(ch, hgap(16), layout.Rigid(func(gtx C) D { return link(gtx, &b.web, 13, open) }))
	}
	return layout.Inset{Top: 4, Bottom: 12, Left: 2}.Layout(gtx, func(gtx C) D { return row(gtx, layout.Middle, ch...) })
}

// inFolderDetail is the line under a row's name.
func (v *ChannelFiles) inFolderDetail(it *fileItem, hover bool) string {
	e := v.folders.of[it.ID]
	switch {
	case e.Folder && hover:
		return i18n.Own("Open folder", "Abrir pasta")
	case e.Folder:
		return i18n.F("{count, plural, =0 {Empty} one {# item} other {# items}}", "count", e.Inside)
	case hover:
		return cfActionText(it)
	}
	when := v.dayOf(it)
	if it.User == "" {
		return when
	}
	return strings.TrimSpace(i18n.Own("Changed by ", "Alterado por ") + v.userName(it.User) + " " + when)
}

// ShowFolders is a click on Folders.
func (v *ChannelFiles) ShowFolders() { v.folders.kind.Click() }

// OpenInFolder is a click on what is called name in the folder one is in.
func (v *ChannelFiles) OpenInFolder(name string) bool {
	for i := range v.folders.items {
		if it := &v.folders.items[i]; it.Name == name {
			v.openInFolder(it)
			return true
		}
	}
	return false
}

// BackInFolders is a click on the folder that the one shown is in.
func (v *ChannelFiles) BackInFolders() {
	if b := &v.folders; len(b.way) > 1 {
		b.way[len(b.way)-2].crumb.Click()
	}
}

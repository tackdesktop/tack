package core

import (
	"context"

	"github.com/some-du6e/clack/internal/slack"
)

// FolderItem is a file, or a folder, of the one a channel keeps its files in (Tack: a
// team's site in SharePoint).
type FolderItem struct {
	ID     string // the service's own, to go into it
	Folder bool
	Inside int  // what a folder has in it
	Below  bool // found further down than in the folder that was asked about
	File
}

// FolderPage is a page of a folder.
type FolderPage struct {
	Items []FolderItem
	Next  string // asks for the next page; "" with none
	Web   string // the folder's own page
}

// FolderAsk is which: the channel's own folder without an ID, what follows Next, or with
// Words what has them there and in the folders inside it.
type FolderAsk struct{ Channel, ID, Words, Next string }

// FolderEntry is a FolderItem as the service gives it.
type FolderEntry struct {
	ID     string
	Folder bool
	Inside int
	Below  bool
	File   slack.File
}

// HasFolder is whether ch keeps its files in folders that InFolder reads.
func (a *App) HasFolder(ch string) bool {
	if a.Folder == nil || a.TeamOf == nil {
		return false
	}
	team, _, _ := a.TeamOf(ch)
	return team != ""
}

// InFolder reads a page of a folder, the folders first.
func (a *App) InFolder(ctx context.Context, ask FolderAsk) (FolderPage, error) {
	list, next, web, err := a.Folder(ctx, ask)
	if err != nil {
		return FolderPage{}, err
	}
	raws := make([]browseFileRaw, len(list))
	for i, e := range list {
		f := e.File
		raws[i] = browseFileRaw{ID: f.ID, Created: f.Created, Name: f.Name, Title: f.Title, Mimetype: f.Mimetype, Filetype: f.Filetype,
			PrettyType: f.PrettyType, User: f.User, Size: f.Size, URLPrivate: f.URLPrivate, Permalink: f.Permalink,
			IsExternal: f.IsExternal, ExtType: f.ExternalType, Mode: f.Mode}
	}
	p := FolderPage{Next: next, Web: web}
	for i, f := range a.filePage(ctx, raws) {
		p.Items = append(p.Items, FolderItem{ID: list[i].ID, Folder: list[i].Folder, Inside: list[i].Inside, Below: list[i].Below, File: f})
	}
	return p, nil
}

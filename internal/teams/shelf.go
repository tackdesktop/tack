package teams

import (
	"context"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// A channel's files are in a folder of its team's site: the Files tab shows
// what is there too, not only what the messages read so far have.

const (
	shelfPage  = "200"
	shelfFresh = time.Minute
	shelfWait  = 2 * time.Second // SharePoint can take many: the tab doesn't
)

type shelf struct {
	at    time.Time
	files []slack.File
	busy  chan struct{} // closed once the folder was read; nil when nobody reads it
}

type driveItem struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Web     string    `json:"webUrl"`
	Changed time.Time `json:"lastModifiedDateTime"`
	Folder  *struct{} `json:"folder"`
	By      struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"createdBy"`
}

// onShelf are the files in ch's folder, at most a page of them, the ones
// changed last first. A folder that takes long is read behind, and shows the
// next time; failing is only having none to add.
func (b *Bridge) onShelf(ch string) []slack.File {
	conv, ok := b.convOf(ch)
	if _, t, channel := b.channel(ch); !ok || !channel || t.Group == "" || b.remote == nil {
		return nil
	}
	b.mu.Lock()
	if b.shelves == nil {
		b.shelves = map[string]*shelf{}
	}
	s := b.shelves[ch]
	if s == nil {
		s = &shelf{}
		b.shelves[ch] = s
	}
	if s.busy == nil && time.Since(s.at) >= shelfFresh {
		s.busy = make(chan struct{})
		go b.fillShelf(s, conv)
	}
	busy := s.busy
	b.mu.Unlock()
	if busy != nil {
		select {
		case <-busy:
		case <-time.After(shelfWait):
		case <-b.ctx.Done():
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return s.files
}

func (b *Bridge) fillShelf(s *shelf, conv string) {
	files, err := b.folderFiles(conv)
	b.mu.Lock()
	if s.at = time.Now(); logged(err) == nil {
		s.files = files
	}
	close(s.busy)
	s.busy = nil
	b.mu.Unlock()
}

func (b *Bridge) folderFiles(conv string) ([]slack.File, error) {
	ctx, cancel := context.WithTimeout(b.ctx, 40*time.Second)
	defer cancel()
	folder, err := b.folderFor(ctx, conv)
	if err != nil {
		return nil, err
	}
	var list struct {
		Value []driveItem `json:"value"`
	}
	if err := b.remote.do(ctx, "arquivos do canal", "GET", audGraph, strings.TrimSuffix(folder, ":")+"/children?$top="+shelfPage+
		"&$orderby="+url.QueryEscape("lastModifiedDateTime desc")+"&$select=id,name,size,webUrl,lastModifiedDateTime,folder,createdBy", nil, &list); err != nil {
		return nil, err
	}
	files := []slack.File{}
	for _, it := range list.Value {
		if it.ID == "" || it.Name == "" || !safeURL(it.Web) {
			continue
		}
		kind := strings.ToLower(strings.TrimPrefix(path.Ext(it.Name), "."))
		pretty := strings.ToUpper(kind)
		if it.Folder != nil {
			kind, pretty = "folder", say("Folder", "Pasta")
		}
		f := slack.File{ID: slackID("F", "shelf"+it.ID), Name: it.Name, Title: it.Name, Filetype: kind, PrettyType: pretty, Size: it.Size,
			Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: it.Web, Permalink: it.Web, Created: it.Changed.Unix()}
		id := b.userID("8:orgid:" + it.By.User.ID)
		if _, known := b.person(id); known {
			f.User = id
		}
		files = append(files, f)
	}
	return files, nil
}

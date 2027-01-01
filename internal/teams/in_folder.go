package teams

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// A channel's folder, one level at a time, as it is in the team's site. What is changed
// last is in the tab without it (shelf.go).

// FolderEntry is what a folder has: a file, or a folder of its own.
type FolderEntry struct {
	ID     string
	Folder bool
	Inside int
	Below  bool // what has the words is further down than in the folder that was asked about
	File   slack.File
}

const folderFields = "id,name,size,webUrl,lastModifiedDateTime,folder,createdBy,lastModifiedBy,parentReference"

var graphSearch = regexp.MustCompile(`^/v1\.0/drives/[^/]+/items/[^/]+/search(?:\(|%28)q=(?:'|%27)[^/]*(?:'|%27)(?:\)|%29)$`)

// InFolder reads a page of ch's folder, or of the one in it that is id: what follows next,
// or with words what has them in it and below.
func (b *Bridge) InFolder(ctx context.Context, ch, id, words, next string) (list []FolderEntry, more, page string, err error) {
	conv, ok := b.convOf(ch)
	_, t, channel := b.channel(ch)
	if channel && b.remote == nil {
		return madeUpFolder(id, words), "", "https://contoso.example/files", nil
	}
	if !ok || !channel || t.Group == "" || b.remote == nil {
		return nil, "", "", errNotHere
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	root, err := b.rootOf(ctx, ch, t.Group, conv)
	if err != nil {
		return nil, "", "", err
	}
	drive, _, _ := strings.Cut(root.at, "/items/")
	at := root.at
	web := root.web
	if id != "" { // its page came with the folder it is in
		at, web = drive+"/items/"+url.PathEscape(id), ""
	}
	ask, query := at+"/children", "$top="+shelfPage+"&$orderby=name&$select="+folderFields
	if words = strings.Join(strings.Fields(strings.ReplaceAll(words, "/", " ")), " "); words != "" {
		ask, query = at+"/search(q='"+url.PathEscape(strings.ReplaceAll(words, "'", "''"))+"')", "$top="+shelfPage+"&$select="+folderFields
	}
	if next != "" {
		query = next
	}
	var got struct {
		Value []struct {
			driveItem
			Folder *struct {
				Inside int `json:"childCount"`
			} `json:"folder"`
			Last struct {
				User struct {
					ID string `json:"id"`
				} `json:"user"`
			} `json:"lastModifiedBy"`
			In struct {
				ID string `json:"id"`
			} `json:"parentReference"`
		} `json:"value"`
		Next string `json:"@odata.nextLink"`
	}
	if err := b.remote.do(ctx, "pasta", http.MethodGet, audGraph, ask+"?"+query, nil, &got); err != nil {
		if id == "" { // the channel may have another by now
			b.mu.Lock()
			delete(b.roots, ch)
			b.mu.Unlock()
		}
		return nil, "", "", err
	}
	for _, it := range got.Value {
		e := FolderEntry{ID: it.ID, Below: words != "" && it.In.ID != "" && !strings.HasSuffix(at, "/items/"+url.PathEscape(it.In.ID))}
		if it.Folder != nil {
			e.Folder, e.Inside, it.driveItem.Folder = true, it.Folder.Inside, new(struct{})
		}
		if e.File, ok = it.file(); !ok {
			continue
		}
		by := it.Last.User.ID
		if by == "" {
			by = it.By.User.ID
		}
		if who := b.userID("8:orgid:" + by); by != "" {
			if _, known := b.person(who); known {
				e.File.User = who
			}
		}
		list = append(list, e)
	}
	if words == "" {
		slices.SortStableFunc(list, func(x, y FolderEntry) int {
			switch {
			case x.Folder == y.Folder:
				return 0
			case x.Folder:
				return -1
			}
			return 1
		})
	}
	if u, err := url.Parse(got.Next); err == nil { // where it is is known: only what it asks for is taken
		more = u.RawQuery
	}
	return list, more, web, nil
}

// channelRoot is a channel's own folder: its address, and its page.
type channelRoot struct{ at, web string }

// rootOf is ch's, asked for once.
func (b *Bridge) rootOf(ctx context.Context, ch, group, conv string) (r channelRoot, err error) {
	b.mu.Lock()
	r = b.roots[ch]
	b.mu.Unlock()
	if r.at != "" {
		return r, nil
	}
	if r.at, r.web, err = b.remote.channelFolder(ctx, group, conv); err != nil {
		return r, err
	}
	b.mu.Lock()
	if b.roots == nil {
		b.roots = map[string]channelRoot{}
	}
	b.roots[ch] = r
	b.mu.Unlock()
	return r, nil
}

package teams

import (
	"context"
	"log"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// The Files page. What the messages read so far have is only a part of
// somebody's files: Microsoft's search knows the documents they made, in
// OneDrive and in every team's site, and finds any other they may open.

const (
	graphFind  = "/v1.0/search/query"
	docsPage   = 100
	docsFresh  = time.Minute
	docsWait   = 12 * time.Second
	docsLookup = 32 // lookups kept
)

// docsHold is how long the page waits for them: it shows without them after this.
var docsHold = 4 * time.Second

// docsFound is one question to Graph, and what it had: files once done is closed.
type docsFound struct {
	at    time.Time
	done  chan struct{}
	files []slack.File
	was   []slack.File // the time before, while there is nothing newer
}

// findDocs are documents by when they were last changed: the viewer's own
// with mine, else any with the words. Failing is having none to add. An answer
// that takes too long is late: it is there when they are asked for again.
func (b *Bridge) findDocs(words string, mine bool) (files []slack.File, late bool) {
	q := docsQuery(words, mine, b.remote.me.Name)
	if q == "" {
		return nil, false
	}
	b.mu.Lock()
	d := b.docs[q]
	if d == nil || time.Since(d.at) >= docsFresh {
		now := &docsFound{at: time.Now(), done: make(chan struct{})}
		if d != nil {
			select {
			case <-d.done:
				now.was = d.files
			default:
				now.was = d.was
			}
		}
		if d = now; len(b.docs) >= docsLookup || b.docs == nil {
			b.docs = map[string]*docsFound{}
		}
		b.docs[q] = d
		go func() {
			files, err := b.askDocs(q, words == "", mine)
			if err != nil {
				log.Printf("teams: %v", err)
				files = now.was
			}
			now.files = files
			close(now.done)
		}()
	}
	b.mu.Unlock()
	hold := time.NewTimer(docsHold)
	defer hold.Stop()
	select {
	case <-d.done:
		return d.files, false
	case <-hold.C:
		return d.was, true
	}
}

func (b *Bridge) askDocs(q string, newest, mine bool) ([]slack.File, error) {
	ctx, cancel := context.WithTimeout(b.ctx, docsWait)
	defer cancel()
	begun := time.Now()
	ask := obj{"entityTypes": []string{"driveItem"}, "query": obj{"queryString": q}, "from": 0, "size": docsPage}
	if newest { // else what fits the words best comes first
		ask["sortProperties"] = []any{obj{"name": "lastModifiedDateTime", "isDescending": true}}
	}
	var res struct {
		Value []struct {
			Containers []struct {
				Hits []struct {
					Resource struct {
						driveItem
						By struct {
							User struct {
								Name  string `json:"displayName"`
								Email string `json:"email"`
							} `json:"user"`
						} `json:"createdBy"`
					} `json:"resource"`
				} `json:"hits"`
			} `json:"hitsContainers"`
		} `json:"value"`
	}
	if err := b.remote.do(ctx, "documentos", "POST", audGraph, "https://graph.microsoft.com"+graphFind, obj{"requests": []any{ask}}, &res); err != nil {
		return nil, err
	}
	files := []slack.File{}
	for _, v := range res.Value {
		for _, c := range v.Containers {
			for _, h := range c.Hits {
				f, ok := h.Resource.file()
				if !ok {
					continue
				}
				who := h.Resource.By.User
				if who.Email != "" {
					f.User = b.byEmail(who.Email)
				}
				if mine && f.User == "" && (who.Name == "" || strings.EqualFold(who.Name, b.remote.me.Name)) {
					f.User = demo.SelfID // Graph finds authors by name, and somebody's may have the viewer's in it
				}
				files = append(files, f)
			}
		}
	}
	log.Printf("teams: %d documents in %s", len(files), time.Since(begun).Round(time.Millisecond))
	return files, nil
}

// docsQuery is what is asked, in the search's own language: nothing somebody
// types can be more than words in it.
func docsQuery(words string, mine bool, name string) string {
	clean := func(s string) string {
		s = strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-_.'", r) {
				return r
			}
			return ' '
		}, s)
		return strings.Join(strings.Fields(s), " ")
	}
	all := []string{"isDocument=true"}
	if mine {
		if name = clean(name); name == "" {
			return ""
		}
		all = append(all, `Author:"`+name+`"`)
	}
	n := 0
	for _, w := range strings.Fields(clean(words)) {
		if w = strings.Trim(w, "-_.'"); w != "" && n < 12 {
			all = append(all, `"`+w+`*"`)
			n++
		}
	}
	if !mine && n == 0 {
		return ""
	}
	return strings.Join(all, " AND ")
}

// file is the item as one of Slack's.
func (it driveItem) file() (slack.File, bool) {
	if it.ID == "" || it.Name == "" || !safeURL(it.Web) {
		return slack.File{}, false
	}
	kind := strings.ToLower(strings.TrimPrefix(path.Ext(it.Name), "."))
	pretty := strings.ToUpper(kind)
	if it.Folder != nil {
		kind, pretty = "folder", say("Folder", "Pasta")
	}
	return slack.File{ID: slackID("F", "shelf"+it.ID), Name: it.Name, Title: it.Name, Filetype: kind, PrettyType: pretty, Size: it.Size,
		Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: it.Web, Permalink: it.Web, Created: it.Changed.Unix()}, true
}

func (b *Bridge) byEmail(mail string) string {
	if strings.EqualFold(mail, b.remote.me.Email) {
		return demo.SelfID
	}
	b.umu.RLock()
	defer b.umu.RUnlock()
	for id, u := range b.users {
		if strings.EqualFold(u.Email, mail) {
			return id
		}
	}
	return ""
}

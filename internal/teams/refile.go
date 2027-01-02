package teams

import (
	"encoding/json"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// An edit that changes a message's files: the viewer takes some out, puts others in, or
// puts them in another order. Teams has the pictures at the end of the text and the
// documents in a list, so each kind has its own order.

// refiling is what an edit leaves of a message's files.
type refiling struct {
	id    string       // the message's, in Teams
	shown []slack.File // those the viewer saw before them
	files []refiled
}

type refiled struct {
	own               slack.File
	picture, document string // a new one's, as enclose has it
}

// EditFiles is Edit with the message's files as the viewer left them.
func (b *Bridge) EditFiles(ch, ts string, text func() slack.Message, files []demo.EditedFile, had []slack.File) ([]slack.File, error) {
	conv, ok := b.convOf(ch)
	if !ok {
		return nil, logged(errNotHere)
	}
	size := 0
	for _, f := range files {
		if f.New != nil {
			size += len(f.New.Data)
		}
	}
	ctx, cancel := b.sending(size)
	defer cancel()
	to := &refiling{id: teamsID(ts), shown: had}
	if size > 0 { // before the new ones go to the viewer's OneDrive, if it can't be changed
		if _, _, _, _, err := b.asEdited(ctx, ch, conv, ts, text(), nil); err != nil {
			return nil, logged(err)
		}
	}
	for _, f := range files {
		r := refiled{own: f.Own}
		if f.New != nil {
			var err error
			if r.picture, r.document, err = b.enclose(ctx, ch, conv, []demo.Upload{*f.New}); err != nil {
				return nil, logged(err)
			}
		}
		to.files = append(to.files, r)
	}
	now, err := b.sendAgain(ctx, ch, conv, ts, text, to)
	if err != nil {
		return nil, logged(err)
	}
	return b.withTexts(append(b.pictures(to.id, now.Content), b.inline(ch, ts, filesOf(now))...)), nil
}

// place puts has in the order of the files, with the new ones among them. One that nobody
// saw here stays, after them; one that the viewer took out goes. Twice the same are one here.
func (r *refiling) place(has []string, is func(i int, f slack.File) bool, fresh func(refiled) []string) (out []string) {
	used := make([]bool, len(has))
	for _, f := range r.files {
		if n := fresh(f); len(n) > 0 {
			out = append(out, n...)
			continue
		}
		for i := range has {
			if f.own.ID != "" && !used[i] && is(i, f.own) {
				out, used[i] = append(out, has[i]), true
			}
		}
	}
	for i := range has {
		if !used[i] && !slices.ContainsFunc(r.shown, func(f slack.File) bool { return is(i, f) }) {
			out = append(out, has[i])
		}
	}
	return out
}

// pictures are the message's, which are now.
func (r *refiling) pictures(now []*html.Node) []string {
	has, ids := make([]string, len(now)), make([]string, len(now))
	for i, n := range now {
		src := attr(n, "src")
		if n.Data == "img" {
			src = pictureAt(src)
		}
		has[i], ids[i] = "<p>"+outer(n)+"</p>", slackID("F", r.id+src)
	}
	return r.place(has, func(i int, f slack.File) bool { return ids[i] == f.ID },
		func(f refiled) []string {
			if f.picture == "" {
				return nil
			}
			return []string{f.picture}
		})
}

// documents is the message's list of them, "" when it has none and gets none. Its place in
// the list isn't a document's mark, as another may have left since: what it leads to is.
func (r *refiling) documents(now rawMessage) string {
	var list []json.RawMessage
	inner(now.Properties["files"], &list)
	has, at := make([]string, len(list)), make([]slack.File, len(list))
	for i, one := range list {
		has[i] = string(one)
		raw, _ := json.Marshal([]json.RawMessage{one})
		if f := filesOf(rawMessage{ID: r.id, Properties: map[string]json.RawMessage{"files": raw}}); len(f) == 1 {
			at[i] = f[0]
		}
	}
	left := r.place(has, func(i int, f slack.File) bool {
		return at[i].Name != "" && at[i].URLPrivate == f.URLPrivate && at[i].Name == f.Name
	}, func(f refiled) (out []string) {
		var news []json.RawMessage
		_ = json.Unmarshal([]byte(f.document), &news)
		for _, n := range news {
			out = append(out, string(n))
		}
		return out
	})
	if len(list) == 0 && len(left) == 0 {
		return ""
	}
	return "[" + strings.Join(left, ",") + "]"
}

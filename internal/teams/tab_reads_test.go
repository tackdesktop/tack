package teams

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/store"
)

// A channel's Files & links is read again as messages come. In one that has few of them it
// looks further back once, not at every message.
func TestTabLooksBackOnce(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	svc := core.New(c, store.New(t.TempDir()))
	svc.NotSlack = true
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	var pages atomic.Int32
	id := int64(1700000000000)
	p.mu.Lock()
	p.hook = func(method, u, _ string, _ bool) (int, string) {
		if method != "GET" || !strings.Contains(u, teamID+"/messages") {
			return 0, ""
		}
		pages.Add(1)
		var ms []string
		for range 20 {
			id -= 60000
			ms = append(ms, fmt.Sprintf(`{"id":"%d","messagetype":"RichText/Html","content":"<p>x</p>","from":"8:orgid:ana"}`, id))
		}
		return 200, `{"messages":[` + strings.Join(ms, ",") + `],"_metadata":{"backwardLink":"https://teams.cloud.microsoft/x?syncState=` + fmt.Sprint(id) + `"}}`
	}
	p.mu.Unlock()
	ch, _ := b.idOf(teamID)
	read := func(page int) int32 {
		t.Helper()
		was := pages.Load()
		for _, media := range []bool{true, false} {
			if _, err := svc.ChannelFiles(ctx, core.ChannelFilesOpts{Channel: ch, Media: media, Sort: core.ChannelFilesNewest, Page: page}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := svc.ChannelLinks(ctx, ch, "", core.ChannelFilesNewest, page); err != nil {
			t.Fatal(err)
		}
		return pages.Load() - was
	}
	if n := read(1); n < 6 {
		t.Errorf("the first time it looked %d pages back", n)
	}
	if n := read(1); n > 0 {
		t.Errorf("after a message, %d pages more", n)
	}
	if n := read(2); n < 6 { // somebody asked for more
		t.Errorf("for the second page it looked %d pages back", n)
	}
}

// Two that look at once, as the tab opened while its preview reads, both have what is found.
func TestTabWhileItsPreviewReads(t *testing.T) {
	c := closes(t, 20*time.Millisecond)
	svc := c.client()
	var pages atomic.Int32
	id := int64(1700000000000)
	c.hook(func(method, u, _ string) (int, string) {
		if method != "GET" || !strings.Contains(u, teamID+"/messages") {
			return 0, ""
		}
		page := pages.Add(1)
		time.Sleep(50 * time.Millisecond)
		var ms []string
		for i := range 20 {
			id -= 60000
			text := "x"
			if page == 4 {
				text = fmt.Sprintf(`<a href=\"https://example.com/%d\">l</a>`, i)
			}
			ms = append(ms, fmt.Sprintf(`{"id":"%d","messagetype":"RichText/Html","content":"<p>%s</p>","from":"8:orgid:ana"}`, id, text))
		}
		return 200, `{"messages":[` + strings.Join(ms, ",") + `],"_metadata":{"backwardLink":"https://teams.cloud.microsoft/x?syncState=` + fmt.Sprint(id) + `"}}`
	})
	ch, _ := c.b.idOf(teamID)
	links := func() int {
		p, err := svc.ChannelLinks(context.Background(), ch, "", core.ChannelFilesNewest, 1)
		if err != nil {
			t.Error(err)
		}
		return len(p.Links)
	}
	peek := make(chan int, 1)
	go func() { peek <- links() }()
	eventually(t, "the preview reading", func() bool { return pages.Load() > 0 })
	tab := links()
	if p := <-peek; tab == 0 || tab != p {
		t.Errorf("the tab has %d links, its preview %d", tab, p)
	}
}

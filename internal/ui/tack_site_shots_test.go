package ui

import (
	"image"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/teams"
)

// TestTackSiteShots takes the pictures of tackdesktop.github.io, of the
// made-up company and at twice the size:
//
//	TACK_SITE_SHOTS=/tmp/shots go test ./internal/ui -run TestTackSiteShots
func TestTackSiteShots(t *testing.T) {
	dir := os.Getenv("TACK_SITE_SHOTS")
	if dir == "" {
		t.Skip("TACK_SITE_SHOTS not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"dark", "light"} {
		t.Run(mode, func(t *testing.T) {
			b := teams.New(teams.Fixture(time.Now()), nil)
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			if err := b.Serve(ln); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(b.Close)
			s, home := b.Session(), t.TempDir()
			if err := os.WriteFile(filepath.Join(home, "ui.json"), []byte(`{"realtime":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			e := &perfEnv{tb: t, fs: s.FS, home: home, size: image.Pt(2560, 1600), scale: 2, now: time.Now(), start: time.Now()}
			images := imgcache.New(s.Fetch, "", nil)
			e.a = New(Options{ConfigDir: home, Started: e.start}, images)
			c, err := s.NewClient()
			if err != nil {
				t.Fatal(err)
			}
			cache := filepath.Join(home, "cache")
			e.a.Attach(core.New(c, store.New(cache)), cache)
			images.SetInvalidate(func() {})
			e.a.th.Images = images
			if installHooks != nil {
				installHooks(e.a)
			}
			e.a.data.start(e.a)
			if e.gpu, err = headless.NewWindow(e.size.X, e.size.Y); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(e.shutdown)
			e.waitReady()
			e.setDark(mode == "dark")
			ids := map[string]string{}
			e.until("the sidebar", 20*time.Second, func() bool {
				for _, id := range e.a.data.core.S.ConvIDs() {
					if c, ok := e.a.data.core.S.Conv(id); ok {
						ids[c.Name] = id
					}
				}
				return ids["engenharia-geral"] != "" && e.sidebarHas(ids["engenharia-geral"])
			})
			shot := func(name string) {
				e.movePtr(image.Pt(2300, 40))
				e.settle(1500 * time.Millisecond)
				e.shotTo(t, dir, name+"-"+mode)
			}
			find := func(part string) string {
				for n, id := range ids {
					if strings.Contains(n, part) {
						return id
					}
				}
				t.Fatalf("no %s in %v", part, ids)
				return ""
			}
			open := func(ch string) {
				e.openChannel(ch)
				e.until(ch, 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
				e.settle(600 * time.Millisecond)
				e.toLatest()
			}
			e.a.Navigate("activity")
			shot("activity")
			open(find("engenharia-geral"))
			shot("main")
			open(find("alertas"))
			for range 4 { // up to the alert with buttons
				e.scroll(e.listPoint(), -330)
				e.settle(100 * time.Millisecond)
			}
			shot("cards")
			inc := find("incidentes")
			open(inc)
			for _, m := range s.World.History(inc) {
				if m.ReplyCount > 1 {
					e.a.OpenThread(inc, m.TS)
					break
				}
			}
			shot("thread")
			e.a.CloseSecondary()
			open(find("engenharia-geral"))
			e.a.OpenQuickSwitcher()
			e.settle(300 * time.Millisecond)
			e.r.Queue(key.EditEvent{Range: key.Range{}, Text: "an"})
			shot("search")
		})
	}
}

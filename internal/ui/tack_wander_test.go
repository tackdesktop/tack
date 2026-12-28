package ui

import (
	"fmt"
	"image"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/teams"
)

// TestTackWander uses the whole app at random over the made-up company, with
// every frame drawn: pages, conversations, threads, clicks, menus, keys,
// text, scrolling and the window's size. It looks for what no other test
// would think of, as a crash of the renderer:
//
//	TACK_WANDER=7 TACK_WANDER_FOR=3m go test ./internal/ui -run TestTackWander
//
// The number is the walk; the same one starts the same way, though what loads
// when isn't the same twice. A click may open a link or copy something, so it
// is for a machine nobody is using: CI's, on a try/ branch. With
// TACK_WANDER_SLACK=1 the company is on Slack, where the app has more to show.
func TestTackWander(t *testing.T) {
	seed, err := strconv.ParseUint(os.Getenv("TACK_WANDER"), 10, 64)
	if err != nil {
		t.Skip("TACK_WANDER not set")
	}
	long, err := time.ParseDuration(os.Getenv("TACK_WANDER_FOR"))
	if err != nil {
		long = time.Minute
	}
	e, s := wanderEnv(t, seed%2 == 1)
	var convs []string
	e.until("the conversations", 20*time.Second, func() bool {
		convs = e.a.data.core.S.ConvIDs()
		return len(convs) > 3
	})

	r := rand.New(rand.NewPCG(seed, 1))
	var did []string
	note := func(f string, args ...any) { did = append(did, fmt.Sprintf(f, args...)) }
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("walk %d, after %d steps: %v\nthe last ones:\n  %s\n%s", seed, len(did), p, strings.Join(did[max(0, len(did)-25):], "\n  "), debug.Stack())
		}
	}()
	at := func() image.Point { return image.Pt(r.IntN(e.size.X), r.IntN(e.size.Y)) }
	pages := []string{"home", "dms", "activity", "later", "threads", "unreads", "files", "people", "drafts", "channels", "canvases"}
	names := []key.Name{key.NameEscape, key.NameEscape, key.NameReturn, key.NameUpArrow, key.NameDownArrow, key.NameTab, key.NamePageUp, key.NameHome, key.NameEnd, key.NameDeleteBackward}
	words := []string{"oi", "é isso", "@an", "#eng", ":sm", "/", "*b* ", "`x` ", "\n", "https://contoso.example "}
	for end := time.Now().Add(long); time.Now().Before(end); {
		switch n := r.IntN(100); {
		case n < 38:
			p := at()
			note("click %v", p)
			e.click(p)
		case n < 46:
			p := at()
			note("right click %v", p)
			e.rightClick(p)
		case n < 58:
			p, d := at(), float32(r.IntN(1600)-900)
			note("scroll %v %v", p, d)
			e.scroll(p, d)
		case n < 66:
			ch := convs[r.IntN(len(convs))]
			note("conversation %s", ch)
			e.a.Navigate("c/" + ch)
		case n < 72:
			p := pages[r.IntN(len(pages))]
			note("page %s", p)
			e.a.Navigate(p)
		case n < 77:
			ch := convs[r.IntN(len(convs))]
			for _, m := range s.World.History(ch) {
				if m.ReplyCount > 0 && r.IntN(3) == 0 {
					note("thread %s %s", ch, m.TS)
					e.a.OpenThread(ch, m.TS)
					break
				}
			}
		case n < 87:
			k := names[r.IntN(len(names))]
			note("key %s", k)
			e.key(k, 0)
		case n < 94:
			w := words[r.IntN(len(words))]
			note("text %q", w)
			e.typeText(w)
		case n < 97:
			e.size = image.Pt(500+r.IntN(1400), 360+r.IntN(1000))
			note("size %v", e.size)
		case n < 98:
			note("dark %v", len(did)%2 == 0)
			e.setDark(len(did)%2 == 0)
		default:
			note("search")
			e.a.OpenQuickSwitcher()
		}
		for range 1 + r.IntN(4) {
			e.movePtr(at())
		}
		if r.IntN(12) == 0 {
			e.settle(150 * time.Millisecond) // what was asked for lands
		}
		if r.IntN(25) == 0 {
			e.a.closeOverlays()
		}
	}
	t.Logf("walk %d: %d steps", seed, len(did))
}

// wanderEnv is the app on the made-up company.
func wanderEnv(t *testing.T, portuguese bool) (*perfEnv, *demo.Session) {
	gpu := func(e *perfEnv) {
		var err error
		if e.gpu, err = headless.NewWindow(2000, 1400); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		i18n.SetLocale(i18n.EnUS, nil)
		i18n.SetBrand("")
	})
	if os.Getenv("TACK_WANDER_SLACK") != "" {
		if portuguese {
			i18n.SetLocale("pt-BR", nil)
		}
		e, s := demoEnv(t, demo.Options{})
		gpu(e)
		return e, s
	}
	b := teams.New(teams.Fixture(time.Now()), func(string, string, any) {})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Serve(ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	s, home := b.Session(), t.TempDir()
	if portuguese {
		s.World.SetPrefs(map[string]any{"locale": "pt-BR"})
		i18n.SetLocale("pt-BR", nil)
	}
	i18n.SetBrand("Tack")
	if err := os.WriteFile(filepath.Join(home, "ui.json"), []byte(`{"realtime":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &perfEnv{tb: t, fs: s.FS, home: home, size: image.Pt(1280, 800), scale: 1, now: time.Now(), start: time.Now()}
	images := imgcache.New(s.Fetch, "", nil)
	e.a = New(Options{ConfigDir: home, Started: e.start, Service: shotService{b}}, images)
	c, err := s.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(home, "cache")
	svc := core.New(c, store.New(cache))
	svc.NotSlack = true
	e.a.Attach(svc, cache)
	images.SetInvalidate(func() {})
	e.a.th.Images = images
	if installHooks != nil {
		installHooks(e.a)
	}
	e.a.data.start(e.a)
	gpu(e)
	t.Cleanup(e.shutdown)
	e.waitReady()
	return e, s
}

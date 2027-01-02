package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

// TestTackSiteShots takes the pictures of tackdesktop.github.io, of the
// made-up company and at twice the size:
//
//	TACK_SITE_SHOTS=/tmp/shots go test ./internal/ui -run TestTackSiteShots
//
// TACK_SITE_LANG=pt-BR takes them in that language, and the menus and the
// Preferences too, to read what the interface says; with TACK_SITE_DARK=1 in
// dark mode as well, as the page has them.
func TestTackSiteShots(t *testing.T) {
	dir := os.Getenv("TACK_SITE_SHOTS")
	if dir == "" {
		t.Skip("TACK_SITE_SHOTS not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	modes, lang := []string{"dark", "light"}, os.Getenv("TACK_SITE_LANG")
	if lang != "" {
		if os.Getenv("TACK_SITE_DARK") == "" {
			modes = modes[1:]
		}
		defer i18n.SetLocale(i18n.EnUS, nil)
		defer i18n.SetBrand("")
		var mu sync.Mutex
		missing := map[string]bool{}
		i18n.Missing = func(s string) {
			mu.Lock()
			missing[s] = true
			mu.Unlock()
		}
		defer func() {
			i18n.Missing = nil
			raw, _ := json.MarshalIndent(slices.Sorted(maps.Keys(missing)), "", " ")
			_ = os.WriteFile(filepath.Join(dir, "missing.json"), raw, 0o644)
		}()
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			e, s, ids := tackWindow(t, lang, image.Pt(2560, 1600), 2)
			e.setDark(mode == "dark")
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
			if lang != "" {
				e.a.closeOverlays()
				for _, page := range []string{"notifications", "availability", "appearance", "messages_media", "language_region", "video_audio", "advanced", "clack"} {
					e.a.OpenPreferences(page)
					shot("prefs-" + page)
					if page == "clack" {
						for i := range 3 {
							for range 4 {
								e.scroll(image.Pt(1500, 1100), -200)
								e.settle(60 * time.Millisecond)
							}
							shot(fmt.Sprintf("prefs-%s-%d", page, i+2))
						}
					}
				}
			}
		})
	}
}

// tackWindow is Tack's window on the made-up company, with its conversations
// by name.
func tackWindow(t *testing.T, lang string, size image.Point, scale float32) (e *perfEnv, s *demo.Session, ids map[string]string) {
	t.Helper()
	t.Cleanup(func() { i18n.SetLocale(i18n.EnUS, nil); i18n.SetBrand("") })
	if lang == "" {
		lang = i18n.EnUS
	}
	i18n.SetLocale(lang, nil) // first: the bridge writes some of the names
	i18n.SetBrand("Tack")
	b := teams.New(teams.Fixture(time.Now()), nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Serve(ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	home := t.TempDir()
	s = b.Session()
	s.World.SetPrefs(map[string]any{"locale": lang})
	if err := os.WriteFile(filepath.Join(home, "ui.json"), []byte(`{"realtime":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e = &perfEnv{tb: t, fs: s.FS, home: home, size: size, scale: scale, now: time.Now(), start: time.Now()}
	images := imgcache.New(func(ctx context.Context, raw string) ([]byte, error) {
		if teams.IsGIF(raw) {
			return b.GIFAt(ctx, raw)
		}
		return s.Fetch(ctx, raw)
	}, "", nil)
	e.a = New(Options{ConfigDir: home, Started: e.start, Service: shotService{b}, Agenda: b.MadeUpAgenda(time.Now())}, images)
	c, err := s.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(home, "cache")
	svc := core.New(c, store.New(cache))
	// as cmd/clack's tackRun.session has it
	svc.SetExperimentGroup("mpdm_naming", "on")
	svc.SetExperimentGroup("session_channels", "off")
	svc.NotSlack = true
	svc.GIF = b.GIFAt
	svc.Translator = core.TranslatorOf(b.Translate, teams.ErrNothingToTranslate, teams.ErrTranslationOff)
	svc.TeamOf = b.TeamOf
	svc.FixedSection, svc.HomeSection = b.FixedSection, b.HomeSection
	svc.Folder = func(ctx context.Context, q core.FolderAsk) (out []core.FolderEntry, next, web string, err error) {
		list, next, web, err := b.InFolder(ctx, q.Channel, q.ID, q.Words, q.Next)
		for _, f := range list {
			out = append(out, core.FolderEntry(f))
		}
		return out, next, web, err
	}
	svc.Standing = func() core.Standing { return core.Standing(b.Standing()) }
	svc.Stand, svc.WorkFrom = b.Stand, b.WorkFrom
	svc.TakesEmoji = true
	svc.Awaits = core.Await{State: b.AwaitState, Ask: b.Await}
	svc.Places = func() (out []core.ChannelPlace) {
		for _, p := range b.Places() {
			out = append(out, core.ChannelPlace(p))
		}
		return out
	}
	e.a.Attach(svc, cache)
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
	ids = map[string]string{}
	e.until("the sidebar", 20*time.Second, func() bool {
		for _, id := range e.a.data.core.S.ConvIDs() {
			if c, ok := e.a.data.core.S.Conv(id); ok {
				ids[c.Name] = id
			}
		}
		return ids["engenharia-geral"] != "" && e.sidebarHas(ids["engenharia-geral"])
	})
	return e, s, ids
}

// shotService has what Preferences shows of Teams, all of it on.
type shotService struct{ b *teams.Bridge }

func (shotService) Connected() (bool, string) { return true, "" }
func (shotService) Clear() error              { return nil }
func (s shotService) Reminder() int           { return s.b.Reminder() }
func (s shotService) SetReminder(m int)       { s.b.SetReminder(m) }
func (s shotService) Brief() string           { return s.b.Brief() }
func (s shotService) SetBrief(at string)      { s.b.SetBrief(at) }
func (shotService) CallLanguage() string      { return "pt-BR" }
func (shotService) SetCallLanguage(string)    {}
func (shotService) MeetingsHere() bool        { return false }
func (shotService) SetMeetingsHere(bool)      {}
func (shotService) Document(context.Context, string) ([]byte, error) {
	return nil, errors.New("made up")
}
func (shotService) Claude() (bool, bool)             { return true, true }
func (shotService) SetClaude(bool) error             { return nil }
func (shotService) ServeAgents(bool) (string, error) { return "", nil }
func (shotService) ClaudeConv() string               { return "" }
func (shotService) AgentServers() []AgentServer {
	return []AgentServer{{"chamados", "chamados.contoso.example", true}, {"documentos", "docs-mcp", false}}
}
func (shotService) SetAgentServer(string, bool) error { return nil }

package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// TestTackTour photographs the pages, menus and dialogs of Tack on the
// made-up company, to be looked at beside Slack's, and lists in
// missing-<part>.json the texts that weren't translated:
//
//	TACK_TOUR=/tmp/tour TACK_TOUR_LANG=pt-BR go test ./internal/ui -run TestTackTour/pages
//
// TACK_TOUR_DARK=1 takes them in dark mode. TACK_TOUR_ALOUD=1 also writes what a
// screen reader says of each, with the buttons that have no words. The parts can
// run side by side.
func TestTackTour(t *testing.T) {
	dir := os.Getenv("TACK_TOUR")
	if dir == "" {
		t.Skip("TACK_TOUR not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	lang, dark := os.Getenv("TACK_TOUR_LANG"), os.Getenv("TACK_TOUR_DARK") != ""
	if lang == "" {
		lang = i18n.EnUS
	}
	only := os.Getenv("TACK_TOUR_ONLY")
	for part, steps := range map[string]func(tr *tour){"pages": tourPages, "menus": tourMenus, "dialogs": tourDialogs, "prefs": tourPrefs} {
		t.Run(part, func(t *testing.T) {
			var mu sync.Mutex
			missing := map[string]bool{}
			i18n.Missing = func(s string) {
				mu.Lock()
				missing[s] = true
				mu.Unlock()
			}
			defer func() {
				i18n.Missing = nil
				i18n.SetLocale(i18n.EnUS, nil)
				i18n.SetBrand("")
				raw, _ := json.MarshalIndent(slices.Sorted(maps.Keys(missing)), "", " ")
				_ = os.WriteFile(filepath.Join(dir, "missing-"+part+".json"), raw, 0o644)
			}()
			size := image.Pt(1440, 900)
			if part == "prefs" {
				size.Y = 740
			}
			if s := os.Getenv("TACK_TOUR_SIZE"); s != "" { // 1000x680
				if _, err := fmt.Sscanf(s, "%dx%d", &size.X, &size.Y); err != nil {
					t.Fatalf("TACK_TOUR_SIZE: %v", err)
				}
			}
			e, _, ids := tackWindow(t, lang, size, 1)
			e.setDark(dark)
			if os.Getenv("TACK_TOUR_ALOUD") != "" {
				aloud.Set(true)
				aloud.Nameless = true
				defer func() { aloud.Set(false); aloud.Nameless = false }()
			}
			name := AppName
			SetAppName("Tack")
			i18n.SetBrand("Tack")
			defer SetAppName(name)
			drawn := map[string]bool{}
			theme.DrawHook = func(s string) { drawn[strings.TrimSpace(s)] = true }
			cut := map[string]int{}
			theme.CutHook = func(s string, room int) { cut[s] = max(cut[s], room) }
			defer func() {
				theme.DrawHook, theme.CutHook = nil, nil
				cuts, _ := json.MarshalIndent(cut, "", " ")
				_ = os.WriteFile(filepath.Join(dir, "cut-"+part+".json"), cuts, 0o644)
				raw, _ := json.MarshalIndent(stillEnglish(t, lang, drawn), "", " ")
				_ = os.WriteFile(filepath.Join(dir, "english-"+part+".json"), raw, 0o644)
				raw, _ = json.MarshalIndent(slices.Sorted(maps.Keys(drawn)), "", " ")
				_ = os.WriteFile(filepath.Join(dir, "drawn-"+part+".json"), raw, 0o644)
			}()
			steps(&tour{t: t, e: e, ids: ids, dir: dir, only: only})
		})
	}
}

var englishWords = regexp.MustCompile(`(?i)\b(the|to|your|you|with|and|of|from|are|this|when|new|all|by|for|at|minutes?|hours?|days?|on|off|or|is|not|time)\b`)

// stillEnglish are the drawn texts that have a translation they weren't given,
// and those that look English.
func stillEnglish(t *testing.T, lang string, drawn map[string]bool) []string {
	raw, err := os.ReadFile(filepath.Join("..", "i18n", "locales", lang+".json"))
	if err != nil {
		return nil // the source's own language
	}
	var texts map[string]string
	if err := json.Unmarshal(raw, &texts); err != nil {
		t.Fatal(err)
	}
	theirs := map[string]bool{}
	for _, v := range texts {
		theirs[v] = true
	}
	var out []string
	for s := range drawn {
		if theirs[s] {
			continue
		}
		if to, ok := texts[s]; ok && to != s {
			out = append(out, s+" => "+to)
		} else if englishWords.MatchString(strings.ReplaceAll(s, "do time", "")) { // the team's, in Portuguese
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

type tour struct {
	t         *testing.T
	e         *perfEnv
	ids       map[string]string
	dir, only string
}

func (tr *tour) find(part string) string {
	for _, n := range slices.Sorted(maps.Keys(tr.ids)) {
		if strings.Contains(n, part) {
			return tr.ids[n]
		}
	}
	tr.t.Fatalf("no %s in %v", part, tr.ids)
	return ""
}

// section is the id of the sidebar's section with that name.
func (tr *tour) section(name string) string {
	for _, s := range tr.e.a.model().Sections {
		if s.Name == name {
			return s.ID
		}
	}
	tr.t.Fatalf("no section %s", name)
	return ""
}

// robot is the conversation with an app.
func (tr *tour) robot() string {
	c := tr.e.a.data.core
	for _, id := range c.S.ConvIDs() {
		cv, _ := c.S.Conv(id)
		if u, ok := c.User(cv.User); ok && cv.IsIM && u.IsBot {
			return id
		}
	}
	tr.t.Fatal("no app's conversation")
	return ""
}

func (tr *tour) open(ch string) {
	tr.e.openChannel(ch)
	tr.e.until(ch, 20*time.Second, func() bool { return tr.e.loadedMessages(ch) > 0 })
	tr.e.settle(300 * time.Millisecond)
	tr.e.toLatest()
}

// shot does what a step does and photographs what is there then.
func (tr *tour) shot(name string, do func()) {
	if tr.only != "" && !strings.Contains(name, tr.only) {
		return
	}
	tr.e.a.closeOverlays()
	tr.e.movePtr(image.Pt(1435, 895))
	if do != nil {
		do()
	}
	tr.e.settle(700 * time.Millisecond)
	tr.e.shotTo(tr.t, tr.dir, name)
	if aloud.On() {
		var b strings.Builder
		for _, it := range aloud.Read(&tr.e.r, tr.e.size) {
			kind := [...]string{"text", "button", "field", "check", "choice"}[it.Kind]
			if it.On {
				kind += " on"
			}
			if it.Selected {
				kind += " open"
			}
			if it.Name == "" {
				kind = "NAMELESS " + kind
			}
			fmt.Fprintf(&b, "%s %v %q %q\n", kind, it.At, it.Name, it.Help)
		}
		_ = os.WriteFile(filepath.Join(tr.dir, "aloud-"+name+".txt"), []byte(b.String()), 0o644)
	}
}

func (tr *tour) direct() (ch, user string) {
	for _, id := range tr.e.a.data.core.S.ConvIDs() {
		if c, ok := tr.e.a.data.core.S.Conv(id); ok && c.IsIM && c.User != "" && c.User != tr.e.a.data.core.S.Self.ID {
			if ch == "" || id < ch {
				ch, user = id, c.User
			}
		}
	}
	return ch, user
}

func (tr *tour) last(ch string) core.Message {
	c := tr.e.a.data.core
	ms := c.S.Timeline(ch).Msgs
	return c.MessageFromSlack(ch, &ms[len(ms)-1])
}

func tourPages(tr *tour) {
	a := tr.e.a
	dm, _ := tr.direct()
	tr.shot("p01-channel", func() { tr.open(tr.find("engenharia-geral")) })
	tr.shot("p02-dm", func() { tr.open(dm) })
	tr.shot("p03-group", func() { tr.open(tr.find("App da loja")) })
	tr.shot("p04-app", func() { tr.open(tr.robot()) })
	tr.shot("p05-app-profile", func() {
		cv, _ := a.data.core.S.Conv(tr.robot())
		a.OpenProfile(image.Pt(700, 500), cv.User)
	})
	a.CloseSecondary()
	tr.shot("p06-thread", func() {
		ch := tr.find("engenharia-geral")
		tr.open(ch)
		for _, m := range a.data.core.S.Timeline(ch).Msgs {
			if m.ReplyCount > 0 {
				a.OpenThread(ch, m.TS)
			}
		}
		tr.e.settle(600 * time.Millisecond)
	})
	a.CloseSecondary()
	for _, name := range []string{"alertas", "engenharia-geral"} {
		ch := tr.find(name)
		tr.open(ch)
		if name == "engenharia-geral" {
			if err := a.data.core.Pin(context.Background(), ch, tr.last(ch).TS); err != nil {
				tr.t.Errorf("pin: %v", err)
			}
			tr.e.settle(600 * time.Millisecond)
		}
		tab := func(is func(chTab) bool) func() {
			return func() {
				tr.open(ch)
				tr.e.until("the tabs", 5*time.Second, func() bool { return len(a.channelTabs(ch)) > 1 })
				for i, t := range a.channelTabs(ch) {
					if is(t) {
						a.selectChannelTab(ch, i, t)
					}
				}
				tr.e.settle(900 * time.Millisecond)
			}
		}
		tr.shot("p07-files-tab-"+name, tab(isFilesTab))
		if a.data.core.HasFolder(ch) {
			tr.shot("p07-folders-"+name, func() { a.filesTab(ch).ShowFolders(); tr.e.settle(600 * time.Millisecond) })
		}
		if name == "engenharia-geral" {
			tr.shot("p08-pins-tab", tab(isPinsTab))
			tr.shot("p09-bookmarks-tab", tab(isFolderTab))
		}
		a.selectChannelTab(ch, 0, a.channelTabs(ch)[0])
	}
	for i, name := range []string{"engenharia-geral", "deploys", "vendas-geral"} {
		tr.open(tr.find(name)) // its messages load as it opens
		m, due := tr.last(tr.find(name)), int64(0)
		if i == 1 {
			due = time.Now().Add(26 * time.Hour).Unix()
		}
		if err := a.data.core.Save(context.Background(), m.Channel, m.TS, due); err != nil {
			tr.t.Errorf("save: %v", err)
		}
	}
	for i, page := range []string{"dms", "activity", "saved", "later", "threads", "drafts", "huddles", "unreads", "files", "calendar", "directories?tab=people", "directories?tab=channels", "directories?tab=groups", "search?q=deploy"} {
		tr.shot("p"+string(rune('a'+i))+"-"+strings.Map(func(r rune) rune {
			if r == '?' || r == '=' {
				return '-'
			}
			return r
		}, page), func() { a.Navigate(page); tr.e.settle(900 * time.Millisecond) })
		if strings.HasPrefix(page, "directories") {
			tr.shot("p"+string(rune('a'+i))+"-sort", func() { tr.e.clickAt(image.Pt(1380, 203), 300*time.Millisecond) })
		}
	}
}

func tourMenus(tr *tour) {
	a := tr.e.a
	ch := tr.find("engenharia-geral")
	dm, user := tr.direct()
	tr.open(ch)
	at := image.Pt(500, 300)
	tr.shot("m01-team", func() { a.openTeamMenu(image.Pt(80, 60)) })
	tr.shot("m02-self", func() { a.openSelfMenu(image.Pt(20, 860)) })
	tr.shot("m03-more", func() { a.openMoreMenu(image.Pt(80, 400)) })
	tr.shot("m04-channel", func() { a.openChannelMenu(ch, at) })
	tr.shot("m05-create", func() { a.openCreateMenu(image.Rect(20, 800, 56, 836)) })
	tr.shot("m06-section", func() { a.openSectionMenu(tr.section("Plantão"), image.Pt(200, 300)) })
	last := tr.last(ch)
	tr.shot("m07-message", func() { a.OpenMessageMenu(image.Pt(900, 400), last) })
	tr.shot("m08-emoji", func() { a.OpenEmojiPicker(image.Pt(900, 400), func(string) {}) })
	tr.shot("m09-profilecard", func() { a.OpenProfileCard(image.Pt(500, 300), user) })
	tr.shot("m10-profile", func() { a.OpenUserProfile(user) })
	a.CloseSecondary()
	tr.shot("m11-dmmenu", func() { tr.open(dm); a.openChannelMenu(dm, at) })
	tr.shot("m12-mention", func() {
		tr.open(ch)
		tr.e.click(image.Pt(900, 810))
		tr.e.settle(200 * time.Millisecond)
		tr.e.typeText("@")
	})
	tr.shot("m13-slash", func() {
		tr.e.key(key.NameDeleteBackward, 0)
		tr.e.settle(100 * time.Millisecond)
		tr.e.typeText("/")
	})
	tr.shot("m14-hash", func() {
		tr.e.key(key.NameDeleteBackward, 0)
		tr.e.settle(100 * time.Millisecond)
		tr.e.typeText("#")
	})
	tr.shot("m15-colon", func() {
		tr.e.key(key.NameDeleteBackward, 0)
		tr.e.settle(100 * time.Millisecond)
		tr.e.typeText(":rir")
	})
}

func tourDialogs(tr *tour) {
	a := tr.e.a
	ch := tr.find("engenharia-geral")
	dm, _ := tr.direct()
	tr.open(ch)
	tr.shot("d01-status", func() { a.openStatusFromShortcut() })
	tr.shot("d02-create-channel", func() { a.OpenCreateChannel() })
	for i, tab := range []string{"Overview", "Members", "Settings"} {
		tr.shot("d03-details-"+string(rune('a'+i))+"-"+tab, func() { a.OpenDetailsTab(ch, tab) })
	}
	tr.shot("d04-details-dm", func() { a.OpenDetailsTab(dm, "about") })
	tr.shot("d05-notifications", func() { a.openNotifPrefs(ch) })
	tr.shot("d06-switcher", func() { a.OpenQuickSwitcher() })
	tr.shot("d07-shortcuts", func() { a.toggleKeyboardShortcuts() })
	tr.shot("d08-huddle", func() { a.toggleKeyboardShortcuts(); a.openHuddleStart() })
	tr.shot("d09-invite-channel", func() { a.OpenInviteToChannel(ch, nil) })
	tr.shot("d09-invite-dm", func() { a.OpenInviteToChannel(dm, nil) })
	tr.shot("d09-invite-group", func() { a.OpenInviteToChannel(tr.find("App da loja"), nil) })
	tr.shot("d10-section", func() { a.openCreateSectionWith(ch) })
	tr.shot("d11-down", func() { a.data.core.SetServiceDown(true, nil) })
	tr.shot("d12-signin", func() { a.data.core.SetServiceDown(true, func() {}) })
	a.data.core.SetServiceDown(false, nil)
	tr.shot("d13-forward", func() {
		a.ShowOverlay(popups.NewForwardModal(a, tr.last(ch)))
	})
}

func tourPrefs(tr *tour) {
	a := tr.e.a
	tr.open(tr.find("engenharia-geral"))
	for i, t := range (&prefsModal{a: a}).pages() {
		name := fmt.Sprintf("s%02d-%s", i, t.id)
		if tr.only != "" && !strings.Contains(name, tr.only) {
			continue
		}
		tr.shot(name, func() { a.openPrefsSection(t.id) })
		for part := 2; part < 6; part++ { // the rest of the page
			s := &a.prefsDlg.scroll
			was := s.y
			s.y += 500
			tr.e.settle(200 * time.Millisecond)
			if s.y <= was {
				break
			}
			tr.e.shotTo(tr.t, tr.dir, fmt.Sprintf("%s-%d", name, part))
		}
	}
}

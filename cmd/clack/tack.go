package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"

	tackicon "github.com/some-du6e/clack/assets/tackicon"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/report"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/slack/tlsfp"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/teams"
	"github.com/some-du6e/clack/internal/ui"
	"github.com/some-du6e/clack/internal/ui/inputidle"
	"github.com/some-du6e/clack/internal/ui/openurl"
	"github.com/some-du6e/clack/internal/ui/sharelink"
	"github.com/some-du6e/clack/internal/workspaces"
)

// tackRun is Microsoft Teams as one of the client's accounts. The bridge
// serves it from this process for as long as the app runs, whichever
// workspace the window shows; the account is made anew at every start, so
// nothing of it is saved.
type tackRun struct {
	archive *teams.Archive // nil: no messages stay on disk
	sealed  []byte         // the key of what is kept
	setKeep sync.Mutex     // one answer about keeping at a time
	creds   slack.Creds
	name    string // the company's
	bridge  *teams.Bridge
	browser *teams.Browser // nil for the made-up company
	ctx     context.Context
	start   tackStart
	close1  func()
	links   *desktop.SchemeLoan // slack:// while a sign-in needs it
}

type tackStart struct {
	report                 *report.Reporter
	dir                    string
	made, readOnly, claude bool
}

// tack is nil in plain Clack. Its methods that say so take a nil one.
var tack *tackRun

var (
	errOnlyTeams = errors.New("Slack não abre na demonstração nem no modo só leitura.")
)

// is reports whether c is the Teams account.
func (t *tackRun) is(c slack.Creds) bool {
	return t != nil && c.Team == t.creds.Team && c.UserID == t.creds.UserID
}

func (t *tackRun) key() string { return workspaces.Key(t.creds) }

// onDisk is what creds.json holds for c: for Teams only that it was the
// workspace open last, never the way in.
func (t *tackRun) onDisk(c slack.Creds) slack.Creds {
	if !t.is(c) {
		return c
	}
	return slack.Creds{Team: c.Team, UserID: c.UserID, Token: "teams"}
}

// slackHosts are where a Slack workspace's client connects.
var slackHosts = []string{"slack.com", "slack-edge.com", "slack-imgs.com", "slack-files.com", "chime.aws", "secure.gravatar.com"}

func slackHost(host string) bool {
	for _, h := range slackHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

// allowSlack opens the way to Slack, which is shut until the viewer has a
// workspace there or signs in to one.
func (t *tackRun) allowSlack() error {
	if t == nil {
		return nil
	}
	if t.start.made || t.start.readOnly {
		return errOnlyTeams
	}
	tlsfp.Allow(slackHost)
	return nil
}

// tackStore is the saved accounts with Teams among them, kept in memory.
type tackStore struct {
	inner accountStore // nil when the file can't be used
	t     *tackRun
}

func (s *tackStore) List() []workspaces.Account {
	out := []workspaces.Account{{ID: s.t.key(), Name: s.t.name, Creds: s.t.creds}}
	if s.inner == nil {
		return out
	}
	for _, a := range s.inner.List() {
		if !s.t.is(a.Creds) && s.t.allowSlack() == nil {
			out = append(out, a)
		}
	}
	return out
}

func (s *tackStore) Upsert(c slack.Creds, name string) error {
	if s.t.is(c) {
		return nil
	}
	if s.inner == nil {
		return errSavedUnavailable
	}
	return s.inner.Upsert(c, name)
}

func (s *tackStore) Remove(id string) error {
	if id == s.t.key() {
		return s.t.signOut()
	}
	if s.inner == nil {
		return errSavedUnavailable
	}
	return s.inner.Remove(id)
}

// startTack signs in to Teams and serves it.
func startTack(st tackStart) (*tackRun, error) {
	if err := finishSignOut(st.dir); err != nil {
		return nil, fmt.Errorf("sair da conta do Teams: %w", err)
	}
	// the client's own cache is in the clear: only while the app runs. What
	// stays for the next start is encrypted (keepMessages)
	cacheDir := filepath.Join(st.dir, "cache")
	if err := os.RemoveAll(cacheDir); err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	t := &tackRun{ctx: ctx, start: st, links: &desktop.SchemeLoan{Scheme: "slack"}}
	if _, err := os.Stat("/Applications/Slack.app"); err == nil {
		t.links.Home = "/Applications/Slack.app"
	}
	go t.links.Return()
	var once sync.Once
	t.close1 = func() {
		once.Do(func() {
			stop()
			if t.bridge != nil && t.bridge.Session() != nil {
				t.bridge.Close()
			}
			if t.browser != nil {
				t.browser.Close()
			}
			_ = os.RemoveAll(cacheDir)
		})
	}
	if err := t.open(); err != nil {
		t.close1()
		return nil, err
	}
	return t, nil
}

func (t *tackRun) open() error {
	var err error
	later := false // the window comes before Teams answers
	list := filepath.Join(t.start.dir, "list.json")
	if t.start.made {
		t.bridge = teams.New(teams.Fixture(time.Now()), func(string, string, any) {})
	} else {
		t.browser = teams.NewBrowser(filepath.Join(t.start.dir, "browser"))
		if t.bridge = teams.Resume(list, t.browser, !t.start.readOnly); t.bridge == nil {
			if err := t.browser.Start(); err != nil {
				return err
			}
			// a signal here only has the sign-in to end; the window has its own
			signIn, cancel := signal.NotifyContext(t.ctx, os.Interrupt, syscall.SIGTERM)
			defer cancel()
			signIn, late := context.WithTimeout(signIn, 10*time.Minute)
			defer late()
			if t.bridge, err = teams.Open(signIn, t.browser, !t.start.readOnly); err != nil {
				return err
			}
		} else {
			later = true
		}
	}
	ln, err := teams.Listen()
	if err != nil {
		return err
	}
	b := t.bridge
	b.WithAgent = t.start.claude
	if err := b.Serve(ln); err != nil {
		return err
	}
	t.creds, t.name = b.Session().Creds(), b.Name()
	openurl.Keep(t.creds.TeamURL)
	b.OpenCall = openInBrowser
	if t.browser != nil {
		win := func(u string, hidden bool) {
			cx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
			defer cancel()
			err := t.browser.Call(cx, u, hidden)
			if errors.Is(err, teams.ErrNoWindow) {
				if !hidden {
					openInBrowser(teams.WebURL(u))
				}
				return
			}
			if err != nil {
				log.Printf("teams: janela de chamada: %v", err)
			}
		}
		b.OpenCall = func(u string) { win(u, false) }
		b.WarmCall = func() { win("", true) }
	}
	if b.Keep(filepath.Join(t.start.dir, "state.json")) { // somebody else's
		for _, n := range []string{"messages", "calls", "drafts"} {
			if err := os.RemoveAll(filepath.Join(t.start.dir, n)); err != nil {
				return err
			}
		}
	}
	if t.start.made {
		b.Live(t.ctx)
		return nil
	}
	b.SnapshotTo(list)
	t.keepMessages()
	b.AgentDir = filepath.Join(t.start.dir, "agent")
	if t.start.claude {
		if err := b.Agent(b.AgentDir); err != nil {
			log.Print(err)
		}
	}
	b.ClaudeAsLeft()
	if !later {
		t.follow(6 * time.Second)
		return nil
	}
	go func() {
		err := t.browser.Start()
		if err == nil { // from here on it comes back by itself
			t.browser.KeepOpen(b.Reconnected, b.Lost)
		}
		for try := 1; err == nil; try++ {
			begun := time.Now()
			if err = b.Arrive(t.ctx, t.browser); err == nil {
				t.start.report.Took("connect", begun, time.Since(begun))
			}
			if t.ctx.Err() == nil {
				b.Arriving(err)
			}
			if err == nil || errors.Is(err, teams.ErrOtherAccount) || try > 2 && teams.Moved(err) {
				break
			}
			// no network yet, or Teams having a bad moment: what is kept
			// stays on the screen for as long as it takes
			rest, sooner := min(time.Duration(5*try)*time.Second, 2*time.Minute), b.Awake()
			if errors.Is(err, teams.ErrShut) { // they closed it: only they bring it back before that
				rest, sooner = 10*time.Minute, b.SignInAsked()
				b.SignInLater()
			}
			log.Printf("teams: %v (nova tentativa em %s)", err, rest)
			select {
			case <-t.ctx.Done():
			case <-sooner:
			case <-time.After(rest):
			}
			if err = t.ctx.Err(); err != nil {
				return
			}
		}
		if err == nil {
			t.follow(2 * time.Second)
			return
		}
		if t.ctx.Err() != nil {
			return
		}
		t.start.report.Error("connect", err)
		// another account, or addresses that no longer hold: start over
		// without the list, where the sign-in and its errors are shown
		log.Printf("teams: recomeçando sem a lista guardada: %v", err)
		_ = os.Remove(list)
		b.SnapshotTo("")
		if errors.Is(err, teams.ErrOtherAccount) {
			_ = t.archive.Wipe()
		}
		t.close()
		again()
	}()
	return nil
}

// signedOut is the file that says the viewer signed out of Teams: what the
// account left here goes at the start that finds it, before anything reads it.
const signedOut = "signed-out"

// signOut forgets the Teams account and starts over with the sign-in. The
// Slack workspaces stay.
func (t *tackRun) signOut() error {
	if t.start.made {
		return errOnlyTeams
	}
	if err := os.WriteFile(filepath.Join(t.start.dir, signedOut), nil, 0o600); err != nil {
		return err
	}
	go func() { // the browser takes seconds to end, and this is the window's own goroutine
		t.close()
		again()
	}()
	return nil
}

// finishSignOut removes the account's sign-in, its lists and messages, and
// what the viewer set up under it. It is done only when all of it is gone.
func finishSignOut(dir string) error {
	mark := filepath.Join(dir, signedOut)
	if _, err := os.Stat(mark); err != nil {
		return nil
	}
	names := []string{"browser", "messages", "calls", "drafts", "agent", "cache", "backgrounds", "list.json", "state.json"}
	aside, _ := filepath.Glob(filepath.Join(dir, "state-*.json")) // of accounts that were here before
	for _, f := range aside {
		names = append(names, filepath.Base(f))
	}
	for _, name := range names {
		var err error
		for range 10 { // the browser may be writing its last files
			if err = os.RemoveAll(filepath.Join(dir, name)); err == nil {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if err != nil {
			return err
		}
	}
	if err := dropArchiveKey(); err != nil {
		return err
	}
	return os.Remove(mark)
}

// again replaces this process with a new one of the same command.
func again() {
	exe, err := os.Executable()
	if err == nil {
		err = syscall.Exec(exe, os.Args, os.Environ())
	}
	log.Fatal(err)
}

// here has Teams know that somebody uses the computer, whatever workspace is
// in front.
func (t *tackRun) here() {
	every := time.NewTicker(10 * time.Second)
	defer every.Stop()
	for {
		idle := inputidle.Since() // the app's own windows: Linux says nothing of the others
		if runtime.GOOS != "linux" {
			idle = time.Duration(desktop.SystemIdleTime()) * time.Second
		}
		t.bridge.Here(idle, desktop.ScreenLocked())
		select {
		case <-t.ctx.Done():
			return
		case <-every.C:
		}
	}
}

// follow keeps the workspace up to date; what the window needs first goes
// first.
func (t *tackRun) follow(rest time.Duration) {
	if t.browser != nil {
		t.browser.KeepOpen(t.bridge.Reconnected, t.bridge.Lost)
	}
	go t.bridge.Follow(t.ctx)
	go t.bridge.Realtime(t.ctx)
	go t.here()
	go func() {
		select {
		case <-t.ctx.Done():
		case <-time.After(rest):
			t.bridge.Catchup(t.ctx)
			t.bridge.Tags(t.ctx)
			t.bridge.Belongings(t.ctx)
			go t.bridge.Briefs(t.ctx)
			t.bridge.Calendar(t.ctx)
		}
	}()
}

func (t *tackRun) close() {
	if t != nil {
		if t.links != nil {
			t.links.Return()
		}
		t.close1()
	}
}

// session is a client and core on the bridge, with its cache in cacheDir.
func (t *tackRun) session(cacheDir string) session {
	dir := filepath.Join(cacheDir, "teams")
	c, err := t.bridge.Session().NewClient()
	if err != nil { // its address isn't the loopback: can't be
		panic(err)
	}
	// the bridge has its own limits, a file's longer than a Slack request's:
	// given up on earlier, one would arrive after it was said to have failed
	c.HTTP.Timeout = 11 * time.Minute
	st := store.New(dir)
	svc := core.New(c, st)
	svc.SetExperimentGroup("mpdm_naming", "on")                  // group chats keep their Teams title
	svc.SetExperimentGroup("session_channels", "off")            // no code channels in Teams
	svc.SetExperimentGroup("huddles_missed_notification", "off") // the bridge tells of every missed call
	svc.NotSlack = true
	svc.NetworkChanged = t.bridge.Woke
	t.bridge.Reach(svc.SetServiceDown)
	svc.Site = func(path string) string {
		if strings.HasPrefix(strings.TrimPrefix(path, "/"), "account") {
			return "https://myaccount.microsoft.com/"
		}
		return "https://teams.microsoft.com/"
	}
	svc.TeamOf = t.bridge.TeamOf
	svc.FixedSection, svc.HomeSection = t.bridge.FixedSection, t.bridge.HomeSection
	svc.Stored, svc.CantJoin = t.bridge.DocumentFrom, t.bridge.CantJoin
	svc.Folder = func(ctx context.Context, q core.FolderAsk) (out []core.FolderEntry, next, web string, err error) {
		list, next, web, err := t.bridge.InFolder(ctx, q.Channel, q.ID, q.Words, q.Next)
		for _, e := range list {
			out = append(out, core.FolderEntry(e))
		}
		return out, next, web, err
	}
	t.bridge.OnRights(svc.ForgetGrants)
	t.bridge.Session().World.SetQueue(func() (out []demo.Queued) {
		for _, o := range svc.Queued() {
			out = append(out, demo.Queued{Channel: o.Channel, Thread: o.ThreadTS, Text: o.Text, ID: o.ClientMsgID, Broadcast: o.Broadcast, Blocks: slack.WithGIFs(o.Blocks, o.Attachments),
				At: o.At, Failed: o.Failed, Back: o.Back, Written: o.Written})
		}
		return out
	})
	if !t.start.made && !t.start.readOnly {
		svc.Standing = func() core.Standing { return core.Standing(t.bridge.Standing()) }
		svc.Stand, svc.WorkFrom = t.bridge.Stand, t.bridge.WorkFrom
		svc.TakesEmoji = true
	}
	svc.GIF = t.bridge.GIFAt
	svc.Translator = core.TranslatorOf(t.bridge.Translate, teams.ErrNothingToTranslate, teams.ErrTranslationOff)
	svc.LookAt = t.bridge.LookAt
	svc.Awaits = core.Await{State: t.bridge.AwaitState, Ask: t.bridge.Await}
	svc.Places = func() (out []core.ChannelPlace) {
		for _, p := range t.bridge.Places() {
			out = append(out, core.ChannelPlace(p))
		}
		return out
	}
	svc.GroupsIn = core.Groups{
		Places: func() (out []core.GroupPlace) {
			for _, p := range t.bridge.GroupPlaces() {
				out = append(out, core.GroupPlace(p))
			}
			return out
		},
		Home: func(id string) (core.GroupHome, bool) {
			h, ok := t.bridge.GroupHome(id)
			return core.GroupHome{Place: core.GroupPlace(h.Place), ID: h.ID, May: h.May}, ok
		},
		People: t.bridge.GroupPeople,
	}
	return session{c: c, svc: svc, st: st, creds: t.creds, dir: dir}
}

// pictures loads the pictures session s shows, and those of a huddle of a
// workspace behind it, which slack finds (nil for none). All of Teams' come
// through the bridge, the standard emoji too: their address is a public one,
// which would send them to the network, where Tack asks for nothing.
func pictures(s session, slack func(raw string) (session, bool)) imgcache.Fetcher {
	teams, own := tack.is(s.creds), slackPictures(s)
	return func(ctx context.Context, raw string) ([]byte, error) {
		switch {
		case teams && slack != nil && slackPicture(raw):
			if s, ok := slack(raw); ok {
				return slackPictures(s)(ctx, raw)
			}
			fallthrough
		case teams, tack.serves(raw):
			return tack.fetch(ctx, raw)
		}
		return own(ctx, raw)
	}
}

// slackPicture is somebody's picture or a file in a Slack workspace. The
// standard emoji have a Slack address too, and come from this computer.
func slackPicture(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "avatars.slack-edge.com", "ca.slack-edge.com", "secure.gravatar.com", "emoji.slack-edge.com", "files.slack.com":
		return true
	}
	return false
}

// serves reports whether raw is a picture of Teams', at the bridge's address.
func (t *tackRun) serves(raw string) bool {
	return t != nil && t.bridge != nil && strings.HasPrefix(raw, t.bridge.Session().FS.URL)
}

func slackPictures(s session) imgcache.Fetcher {
	return imgcache.SessionFetch(s.c.CredentialsOK, func(ctx context.Context, raw string) ([]byte, error) {
		b, _, err := s.svc.Fetch(ctx, raw)
		return b, err
	})
}

func (t *tackRun) fetch(ctx context.Context, raw string) ([]byte, error) {
	if b, ok := teams.Emoji(raw); ok {
		return b, nil
	}
	if teams.InStorage(raw) { // a picture attached as a document, whole
		return t.bridge.Picture(ctx, raw)
	}
	if teams.IsGIF(raw) { // one in a message being written
		return t.bridge.GIFAt(ctx, raw)
	}
	return t.bridge.Session().Fetch(ctx, raw)
}

// reports is a Reporter as the interface asks for it.
type reports struct{ r *report.Reporter }

func (s reports) Asked() bool       { return s.r.Answer() != report.Unasked }
func (s reports) On() bool          { return s.r.Answer() == report.Yes }
func (s reports) Set(on bool) error { return s.r.Allow(on) }
func (s reports) Host() string      { return s.r.Host() }

// options makes the window Tack's.
func (t *tackRun) options(o *ui.Options) error {
	switch {
	case t.start.made:
		o.DemoTitle, o.Demo = "Demonstração", "Empresa e pessoas inventadas, sem conexão com o Teams."
		o.Agenda = t.bridge.MadeUpAgenda(time.Now())
	case t.start.readOnly:
		o.DemoTitle, o.Demo = "Só leitura", "O que você escrever aqui não é enviado ao Teams."
	}
	if r := t.start.report; r != nil {
		o.Reports = reports{r}
		o.Opened = func(d time.Duration) { r.Took("open", time.Now().Add(-d), d) }
		teams.Failed = func(err error) { r.Error("teams", err) }
	}
	if t.archive != nil {
		o.Keeping = keeping{t}
	}
	desktop.StayResponsive()
	o.QuickMenus = true
	o.HelpURL, o.ReleasesURL = "https://tackdesktop.github.io/", "https://github.com/tackdesktop/tack/releases"
	if t.browser != nil {
		o.Service = service{t}
		o.Busy = t.bridge.Busy
		o.Agenda = t.bridge.Agenda()
	}
	// a language is a public file of Slack's: asked for once, when chosen,
	// even with no Slack account
	i18n.DefaultLoader.Fetch = fetchLanguage
	if desktop.SetLaunchID("app.tack.desktop"); !t.start.made && desktop.LaunchOnLoginSupported() {
		o.LaunchOnLogin, o.SetLaunchOnLogin = desktop.LaunchOnLogin, desktop.SetLaunchOnLogin
		go func() {
			if err := desktop.RefreshLaunchOnLogin(); err != nil {
				log.Printf("desktop: launch on login: %v", err)
			}
		}()
	}
	png := [][]byte{tackicon.PNG32, tackicon.PNG64, tackicon.PNG128, tackicon.PNG512}
	o.OnWindowEvent = func(e event.Event) {
		desktop.SetWindowIcon(e, png...)
		if c, ok := e.(app.ConfigEvent); ok {
			t.bridge.Focus(c.Config.Focused)
		}
	}
	sharelink.Use(&sharelink.Translator{Out: t.bridge.LinkOut, App: t.bridge.LinkApp, In: func(team, user, u string) (string, bool) {
		if team != t.creds.Team || user != t.creds.UserID {
			return u, false
		}
		return t.bridge.LinkIn(u)
	}})
	// Slack hands the sign-in over in a link; its own app would take it
	o.EnsureLinkHandler = func() { go t.links.Take(10 * time.Minute) }
	o.SetAppIcon = func(custom []byte) { desktop.SetAppIcon(custom, png...) }
	if t.browser != nil {
		show := t.browser.Notifier(t.ctx)
		o.Notes = func(n desktop.UserNotification, clicked func()) error {
			body := n.Body
			if n.Subtitle != "" {
				body = n.Subtitle + "\n" + body
			}
			return show(n.ID, n.Title, body, true, clicked) // the app plays its own sound
		}
	}
	if teamsRepo == "" || t.start.made || !desktop.Released(version) && os.Getenv("CLACK_UPDATE_URL") == "" {
		return nil
	}
	keys, err := releaseKeys()
	if err != nil {
		return err
	}
	desktop.SetProduct(desktop.Product{Name: teamsName, Exe: "tack", Repo: teamsRepo, Keys: keys})
	u := newUpdates(filepath.Join(t.start.dir, "updates"))
	u.dl.Transport = desktop.UpdateTransport()
	o.CheckUpdate, o.DownloadUpdate, o.InstallUpdate = u.check, u.download, u.install
	o.InstallUpdateOnQuit, o.UpdateDialog, o.ShowVersion = u.installOnQuit, true, true
	if quietKind(u.inst.Kind) && desktop.UpdateUnsupported(u.inst) == "" {
		o.InstallUpdateIdle = u.installIdle
	}
	return nil
}

// signedIn is called when a Slack sign-in worked.
func (t *tackRun) signedIn() {
	if t != nil && t.links != nil {
		go t.links.Return()
	}
}

// ready is called once the window has its first workspace; open is Teams', in
// front or not, nil without it.
func (t *tackRun) ready(a *ui.App, open func() *core.App) {
	a.SetHuddleLine(t.bridge.Line)
	a.SetHuddleListen(t.bridge.Hear)
	t.bridge.StartCall = func(ch string, otherwise func()) { a.CallIn(open(), ch, otherwise) }
	desktop.OnShare(func(text, path string) {
		a.Raise()
		if path != "" {
			a.ShareIn("", []string{path})
			return
		}
		a.ShareIn(text, nil)
	})
}

package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"

	tackicon "github.com/some-du6e/clack/assets/tackicon"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/slack/tlsfp"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/teams"
	"github.com/some-du6e/clack/internal/ui"
	"github.com/some-du6e/clack/internal/workspaces"
)

// tackRun is Microsoft Teams as one of the client's accounts. The bridge
// serves it from this process for as long as the app runs, whichever
// workspace the window shows; the account is made anew at every start, so
// nothing of it is saved.
type tackRun struct {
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
	dir                    string
	made, readOnly, claude bool
}

// tack is nil in plain Clack. Its methods that say so take a nil one.
var tack *tackRun

var (
	errTeamsStays = errors.New("O Teams não sai do Tack por aqui. Para trocar de conta, saia dela na janela do navegador do Tack.")
	errOnlyTeams  = errors.New("Slack não abre na demonstração nem no modo só leitura.")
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
		return errTeamsStays
	}
	if s.inner == nil {
		return errSavedUnavailable
	}
	return s.inner.Remove(id)
}

// startTack signs in to Teams and serves it.
func startTack(st tackStart) (*tackRun, error) {
	// messages from Teams are kept on disk only while the app runs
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
	if t.start.made {
		t.bridge = teams.New(teams.Fixture(time.Now()), func(string, string, any) {})
	} else {
		if t.browser, err = teams.OpenBrowser(filepath.Join(t.start.dir, "browser")); err != nil {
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
	b.OpenCall = openInBrowser
	if t.browser != nil {
		win := func(u string, hidden bool) {
			cx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
			defer cancel()
			if err := t.browser.Call(cx, u, hidden); err != nil {
				log.Printf("teams: janela de chamada: %v", err)
			}
		}
		b.OpenCall = func(u string) { win(u, false) }
		b.WarmCall = func() { win("", true) }
	}
	b.Keep(filepath.Join(t.start.dir, "state.json"))
	if t.start.made {
		b.Live(t.ctx)
		return nil
	}
	if t.start.claude {
		if err := b.Agent(filepath.Join(t.start.dir, "agent")); err != nil {
			log.Print(err)
		}
	}
	go b.Follow(t.ctx)
	go b.Realtime(t.ctx)
	go func() { // what the window needs first goes first
		select {
		case <-t.ctx.Done():
		case <-time.After(6 * time.Second):
			b.Catchup(t.ctx)
		}
	}()
	return nil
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
	st := store.New(dir)
	svc := core.New(c, st)
	svc.SetExperimentGroup("mpdm_naming", "on")       // group chats keep their Teams title
	svc.SetExperimentGroup("session_channels", "off") // no code channels in Teams
	return session{c: c, svc: svc, st: st, creds: t.creds, dir: dir}
}

func (t *tackRun) fetch(ctx context.Context, raw string) ([]byte, error) {
	if b, ok := teams.Emoji(raw); ok {
		return b, nil
	}
	return t.bridge.Session().Fetch(ctx, raw)
}

// options makes the window Tack's.
func (t *tackRun) options(o *ui.Options) error {
	switch {
	case t.start.made:
		o.DemoTitle, o.Demo = "Demonstração", "Empresa e pessoas inventadas, sem conexão com o Teams."
	case t.start.readOnly:
		o.DemoTitle, o.Demo = "Só leitura", "O que você escrever aqui não é enviado ao Teams."
	}
	png := [][]byte{tackicon.PNG32, tackicon.PNG64, tackicon.PNG128, tackicon.PNG512}
	o.OnWindowEvent = func(e event.Event) {
		desktop.SetWindowIcon(e, png...)
		if c, ok := e.(app.ConfigEvent); ok {
			t.bridge.Focus(c.Config.Focused)
		}
	}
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
	key, err := base64.StdEncoding.DecodeString(teamsKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("a chave das versões está errada neste build")
	}
	desktop.SetProduct(desktop.Product{Name: teamsName, Exe: "tack", Repo: teamsRepo, Key: key})
	u := newUpdates(filepath.Join(t.start.dir, "updates"))
	u.dl.Transport = desktop.UpdateTransport()
	o.CheckUpdate, o.DownloadUpdate, o.InstallUpdate = u.check, u.download, u.install
	o.InstallUpdateOnQuit = u.installOnQuit
	return nil
}

// signedIn is called when a Slack sign-in worked.
func (t *tackRun) signedIn() {
	if t != nil && t.links != nil {
		go t.links.Return()
	}
}

// ready is called once the window has its first workspace.
func (t *tackRun) ready(a *ui.App) { a.SetHuddleLine(t.bridge.Line) }

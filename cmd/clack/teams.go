package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"

	icon "github.com/some-du6e/clack/assets/tackicon"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
	"github.com/some-du6e/clack/internal/teams"
	"github.com/some-du6e/clack/internal/ui"
)

// defaultMode is what the app does without arguments: "" is Slack, "teams"
// is Microsoft Teams. The Teams build sets it with
// -ldflags "-X main.defaultMode=teams".
var defaultMode string

// teamsName is the Teams app's name, wherever it shows.
const teamsName = "Tack"

// teamsRepo is the GitHub repository that publishes the Teams app's
// versions; without one the app doesn't look for updates. The release
// script sets it with -X main.teamsRepo=owner/name.
var teamsRepo string

// teamsKey is the public half of the key that signs those versions
// (packaging/release).
const teamsKey = "7jDwbAQLi+TMP1yvlJVeYYPHTDvFag3h41nQU2zKnZQ="

// teamsArgs are the arguments after "teams", and whether this run is
// `clack teams` (or the Teams build).
func teamsArgs(args []string) ([]string, bool) {
	if len(args) > 0 && args[0] == "teams" {
		return args[1:], true
	}
	return args, defaultMode == "teams"
}

// teamsUpdate is `tack --update`: the way out for a version that doesn't open.
func teamsUpdate(fail func(error) int) int {
	if teamsRepo == "" {
		return fail(errors.New("esta compilação não tem um canal de atualização"))
	}
	key, err := base64.StdEncoding.DecodeString(teamsKey)
	if err != nil {
		return fail(err)
	}
	desktop.SetProduct(desktop.Product{Name: teamsName, Exe: "tack", Repo: teamsRepo, Key: key})
	dir, err := teamsDir(false)
	if err != nil {
		return fail(err)
	}
	u := newUpdates(filepath.Join(dir, "updates"))
	u.dl.Transport = desktop.UpdateTransport()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	c := &desktop.CLI{Version: version, Yes: true, In: os.Stdin, Out: os.Stdout, Install: desktop.DetectInstall(), Updater: u.dl}
	if err := c.Run(ctx); err != nil {
		return fail(err)
	}
	return 0
}

// teamsMain is `clack teams`: Clack showing the viewer's Microsoft Teams.
// internal/teams reads Teams through a browser page the viewer
// signed in to and serves it to the client as a Slack workspace, all in
// this process, which itself opens no connection beyond the loopback.
func teamsMain(args []string, stderr io.Writer) int {
	demo.LockNetwork()
	fs := flag.NewFlagSet("clack teams", flag.ContinueOnError)
	fs.SetOutput(stderr)
	made := fs.Bool("demo", false, "a made-up company: no sign-in, no connection")
	dark := fs.Bool("dark", false, "start in dark mode")
	readOnly := fs.Bool("read-only", false, "never change anything in Teams: no messages, reactions or read marks")
	claude := fs.Bool("claude", false, "the Claude app, an assistant for your conversations (experimental)")
	showVersion := fs.Bool("version", false, "print the version")
	update := fs.Bool("update", false, "install the newest version without opening the window")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Println(version)
		return 0
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "clack teams:", err)
		if fi, e := os.Stdin.Stat(); defaultMode == "teams" && (e != nil || fi.Mode()&os.ModeCharDevice == 0) {
			alert(err.Error()) // opened from the Finder: nobody reads stderr
		}
		return 1
	}
	if *update {
		return teamsUpdate(fail)
	}
	dir, err := teamsDir(*made)
	if err != nil {
		return fail(err)
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return fail(err)
	}
	defer unlock()
	out := stderr
	if f, err := os.OpenFile(filepath.Join(dir, "tack.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		defer f.Close()
		out = io.MultiWriter(stderr, f)
	}
	log.SetOutput(slack.RedactWriter(out))
	// messages are kept on disk only while the app runs
	cacheDir := filepath.Join(dir, "cache")
	if err := os.RemoveAll(cacheDir); err != nil {
		return fail(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var bridge *teams.Bridge
	var browser *teams.Browser
	title, note := "", ""
	if *readOnly {
		title, note = "Só leitura", "O que você escrever aqui não é enviado ao Teams."
	}
	if *made {
		title, note = "Demonstração", "Empresa e pessoas inventadas, sem conexão com o Teams."
		bridge = teams.New(teams.Fixture(time.Now()), func(string, string, any) {})
	} else {
		if browser, err = teams.OpenBrowser(filepath.Join(dir, "browser")); err != nil {
			return fail(err)
		}
		signIn, cancel := context.WithTimeout(ctx, 10*time.Minute)
		bridge, err = teams.Open(signIn, browser, !*readOnly)
		cancel()
		if err != nil {
			browser.Close()
			return fail(err)
		}
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			stop()
			if bridge != nil && bridge.Session() != nil {
				bridge.Close()
			}
			if browser != nil {
				browser.Close()
			}
			_ = os.RemoveAll(cacheDir)
		})
	}
	defer cleanup()
	ln, err := teams.Listen()
	if err != nil {
		return fail(err)
	}
	bridge.WithAgent = *claude
	if err := bridge.Serve(ln); err != nil {
		return fail(err)
	}
	bridge.OpenCall = openInBrowser
	if browser != nil {
		win := func(u string, hidden bool) {
			cx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			if err := browser.Call(cx, u, hidden); err != nil {
				log.Printf("teams: janela de chamada: %v", err)
			}
		}
		bridge.OpenCall = func(u string) { win(u, false) }
		bridge.WarmCall = func() { win("", true) }
	}
	bridge.Keep(filepath.Join(dir, "state.json"))
	if *made {
		bridge.Live(ctx)
	} else {
		if *claude {
			if err := bridge.Agent(filepath.Join(dir, "agent")); err != nil {
				log.Print(err)
			}
		}
		go bridge.Follow(ctx)
		go bridge.Realtime(ctx)
		go func() { // what the window needs first goes first
			select {
			case <-ctx.Done():
			case <-time.After(6 * time.Second):
				bridge.Catchup(ctx)
			}
		}()
	}
	sess := bridge.Session()
	c, err := sess.NewClient()
	if err != nil {
		return fail(err)
	}
	fetch := func(ctx context.Context, raw string) ([]byte, error) {
		if b, ok := teams.Emoji(raw); ok {
			return b, nil
		}
		return sess.Fetch(ctx, raw)
	}
	app.ID = "tack"
	ui.SetVersion(version)
	ui.SetAppName(teamsName)
	opts := ui.Options{ConfigDir: dir, Dark: *dark, Started: started, DemoTitle: title, Demo: note,
		SignOut: func() error { return nil },
		OnWindowEvent: func(e event.Event) {
			desktop.SetWindowIcon(e, icon.PNG32, icon.PNG64, icon.PNG128, icon.PNG512)
			if c, ok := e.(app.ConfigEvent); ok {
				bridge.Focus(c.Config.Focused)
			}
		},
		SetAppIcon:  func(png []byte) { desktop.SetAppIcon(png, icon.PNG32, icon.PNG64, icon.PNG128, icon.PNG512) },
		UserDefault: desktop.UserDefault,
	}
	if browser != nil {
		show := browser.Notifier(ctx)
		opts.Notes = func(n desktop.UserNotification, clicked func()) error {
			body := n.Body
			if n.Subtitle != "" {
				body = n.Subtitle + "\n" + body
			}
			return show(n.ID, n.Title, body, true, clicked) // the app plays its own sound
		}
	}
	if teamsRepo != "" && !*made && (desktop.Released(version) || os.Getenv("CLACK_UPDATE_URL") != "") {
		key, err := base64.StdEncoding.DecodeString(teamsKey)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return fail(errors.New("a chave das versões está errada neste build"))
		}
		desktop.SetProduct(desktop.Product{Name: teamsName, Exe: "tack", Repo: teamsRepo, Key: key})
		u := newUpdates(filepath.Join(dir, "updates"))
		u.dl.Transport = desktop.UpdateTransport()
		opts.CheckUpdate, opts.DownloadUpdate, opts.InstallUpdate = u.check, u.download, u.install
		opts.InstallUpdateOnQuit = u.installOnQuit
	}
	a := ui.New(opts, imgcache.New(fetch, filepath.Join(cacheDir, "img"), nil))
	svc := core.New(c, store.New(cacheDir))
	svc.SetExperimentGroup("mpdm_naming", "on")       // group chats keep their Teams title
	svc.SetExperimentGroup("session_channels", "off") // no code channels in Teams
	a.SetHuddleLine(bridge.Line)
	a.Attach(svc, cacheDir)
	a.SetLoginHandler(func(slack.SignInInput) error { return errors.New("o login é feito na janela do Teams") })
	var quitting sync.Once
	quit := func(code int) {
		quitting.Do(func() { // a downloaded version goes in as the app closes
			if tag, err := a.InstallUpdateOnQuit(); tag != "" {
				log.Printf("teams: versão %s ao fechar: %v", tag, err)
			}
		})
		cleanup()
		os.Exit(code)
	}
	go func() {
		if err := a.Run(); err != nil {
			log.Print(err)
			quit(1)
		}
		quit(0)
	}()
	go func() {
		<-ctx.Done()
		quit(0)
	}()
	for e := range app.Events { // macOS: the main thread's event loop
		if _, ok := e.(app.TerminateEvent); ok {
			go quit(0)
		}
	}
	return 0
}

// teamsDir is the folder of the Teams mode: the interface's settings and
// the sign-in browser's profile. Clack's own Slack folder is never used.
func teamsDir(made bool) (string, error) {
	dir := os.Getenv("CLACK_TEAMS_HOME")
	if dir == "" {
		conf, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(conf, teamsName)
		// the app's first name; keeps the sign-in
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			old := filepath.Join(conf, "clack-teams")
			if _, err := os.Stat(old); err == nil {
				unlock, err := lockDir(old)
				if err != nil { // still open: moving it would break both
					return "", errors.New("feche o Clack Teams antes de abrir o " + teamsName)
				}
				unlock()
				if err := os.Rename(old, dir); err != nil {
					return "", err
				}
			}
		}
	}
	if made {
		dir = filepath.Join(dir, "demo")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "ui.json")
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		return dir, os.WriteFile(p, []byte(`{"realtime":true}`+"\n"), 0o600)
	}
	return dir, nil
}

// openInBrowser opens an https address in the viewer's own browser.
func openInBrowser(u string) {
	if !strings.HasPrefix(u, "https://") {
		return
	}
	cmd := exec.Command("open", u)
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "linux":
		cmd = exec.Command("xdg-open", u)
	}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		log.Print(err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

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
	"time"

	"gioui.org/app"

	"github.com/some-du6e/clack/internal/applog"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/report"
	"github.com/some-du6e/clack/internal/slack"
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

// teamsKeys are the public halves of the keys that may sign those versions
// (packaging/release): the one that does, and the one that takes its place.
var teamsKeys = []string{
	"7jDwbAQLi+TMP1yvlJVeYYPHTDvFag3h41nQU2zKnZQ=", // until 0.7.19
	"w9fVTxRp2GKkOvGSsSqFJ3vszVYXX1CkrPbG5mBfS6k=",
}

func releaseKeys() ([]ed25519.PublicKey, error) {
	var out []ed25519.PublicKey
	for _, s := range teamsKeys {
		k, err := base64.StdEncoding.DecodeString(s)
		if err != nil || len(k) != ed25519.PublicKeySize {
			return nil, errors.New("a chave das versões está errada neste build")
		}
		out = append(out, k)
	}
	return out, nil
}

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
	keys, err := releaseKeys()
	if err != nil {
		return fail(err)
	}
	desktop.SetProduct(desktop.Product{Name: teamsName, Exe: "tack", Repo: teamsRepo, Keys: keys})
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

// reportDSN is where error reports go, set by the release build
// (packaging/macos/build-tack.sh); without it there are none.
var reportDSN string

// teamsMain is `clack teams`: Clack showing the viewer's Microsoft Teams.
// internal/teams reads Teams through a browser page the viewer signed in to
// and serves it to the client as a Slack workspace, all in this process.
// tack.go puts that workspace next to the viewer's real Slack ones.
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
	quiet := fs.String(desktop.QuietFlag, "", "started again by an update, with nobody at the computer: \""+desktop.QuietShown+"\" or \""+desktop.QuietHidden+"\"")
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
	link := desktop.URLArg(fs.Args())
	if desktop.Forward(dir, desktop.Request{URL: link}) {
		return 0 // the one already open comes to the front
	}
	unlock, err := lockDir(dir, 10*time.Second)
	if err != nil {
		return fail(err)
	}
	defer unlock()
	locked := time.Now() // after the one that an update closes
	if os.Getenv("CLACK_LOG_DIR") == "" {
		os.Setenv("CLACK_LOG_DIR", filepath.Join(dir, "logs"))
	}
	var rep *report.Reporter
	if !*made {
		rep = report.New(reportDSN, "tack@"+version, dir)
		rep.Crash(filepath.Join(os.Getenv("CLACK_LOG_DIR"), applog.CrashFileName)) // before it starts afresh
	}
	logs := applog.Start(stderr)
	applog.StartTimeline(started)
	applog.MarkAt("main", mainAt, "") // what comes before is the system's: it checks a program that is new
	applog.MarkAt("locked", locked, "")
	if note := captureCrashes(logs.CaptureCrashes, nil, fmt.Sprintf("tack %s %s/%s pid %d, started %s", version, runtime.GOOS, runtime.GOARCH, os.Getpid(), time.Now().Format(time.RFC3339))); note != "" {
		log.Print(note)
	}
	startProfiler()
	if startTrim != nil {
		startTrim()
	}
	t, err := startTack(tackStart{dir: dir, made: *made, readOnly: *readOnly, claude: *claude, report: rep})
	if errors.Is(err, teams.ErrShut) { // closed instead of signing in: that is quitting
		logs.Exit("the sign-in window was closed", time.Second)
		return 0
	}
	if err != nil {
		logs.Exit("Teams didn't open", time.Second)
		return fail(err)
	}
	applog.Mark("teams", "")
	tack = t
	app.ID = "tack"
	slack.SetVersion(version)
	ui.SetAppName(teamsName)
	runClient(clientRun{logs: logs, cfg: dir, credsPath: filepath.Join(dir, "creds.json"), dark: *dark, link: link, quiet: *quiet})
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
				unlock, err := lockDir(old, 0)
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

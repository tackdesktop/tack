package teams

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/desktop"
)

// Browser is the browser window the viewer signs in to Teams with. It has a
// profile of its own, and Clack drives it over a pipe only this process
// holds: no debugging port is open to other programs.
type Browser struct {
	dir     string
	started chan struct{} // closed once cmd and in are set
	cmd     *exec.Cmd
	in      *os.File

	mu        sync.Mutex
	next      int
	pending   map[int]chan cdpReply
	dead      error
	session   string // the attached Teams page
	target    string
	listeners map[string]func(string)
	boundTo   string          // the page session that has
	bound     map[string]bool // these bindings
	notices   notices
	callWin   string // the calls' window
	first     bool   // the profile is new: the viewer has to sign in
	ended     chan struct{}
}

type cdpReply struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

const (
	teamsURL = "https://teams.cloud.microsoft/"
	// parkURL has Teams' origin (so its storage) without running Teams web.
	parkURL = "https://teams.cloud.microsoft/robots.txt"
)

// teamsHost reports whether h serves Teams web, directly or through
// Defender for Cloud Apps.
func teamsHost(h string) bool {
	h = strings.TrimSuffix(h, ".mcas.ms")
	return h == "teams.cloud.microsoft" || h == "teams.microsoft.com"
}

func browserPath() (string, error) {
	var paths []string
	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
			for _, b := range []string{"Google Chrome", "Microsoft Edge", "Brave Browser", "Chromium"} {
				paths = append(paths, filepath.Join(dir, b+".app", "Contents", "MacOS", b))
			}
		}
	case "linux":
		for _, b := range []string{"google-chrome", "google-chrome-stable", "microsoft-edge", "chromium", "chromium-browser", "brave-browser"} {
			if p, err := exec.LookPath(b); err == nil {
				paths = append(paths, p)
			}
		}
	default:
		return "", fmt.Errorf("o login do Teams ainda não funciona em %s", runtime.GOOS)
	}
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("preciso do Chrome, Edge, Brave ou Chromium instalado para o login do Teams")
}

// NewBrowser is the browser with its profile in dir. It isn't running until
// Start; what is asked of it before waits.
func NewBrowser(dir string) *Browser {
	_, err := os.Stat(filepath.Join(dir, "Default"))
	return &Browser{dir: dir, first: errors.Is(err, os.ErrNotExist), pending: map[int]chan cdpReply{}, started: make(chan struct{}), ended: make(chan struct{})}
}

// OpenBrowser is NewBrowser, started.
func OpenBrowser(dir string) (*Browser, error) {
	b := NewBrowser(dir)
	return b, b.Start()
}

// Start runs the browser.
func (b *Browser) Start() error {
	err := b.launch()
	if err != nil {
		b.mu.Lock()
		b.dead = err
		b.mu.Unlock()
		close(b.ended)
		close(b.started)
		return err
	}
	close(b.started)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// a session that still holds needs neither a window nor Teams web, which
	// takes seconds to load
	page := obj{"url": parkURL, "newWindow": true, "background": true, "windowState": "minimized"}
	if b.first {
		page = obj{"url": teamsURL, "newWindow": true}
	}
	if err := b.call(ctx, "", "Target.createTarget", page, nil); err != nil {
		if err := b.call(ctx, "", "Target.createTarget", obj{"url": teamsURL}, nil); err != nil {
			b.Close()
			return fmt.Errorf("abrir o Teams no navegador: %w", err)
		}
	}
	return nil
}

func (b *Browser) launch() error {
	path, err := browserPath()
	if err != nil {
		return err
	}
	dir := b.dir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	childIn, in, err := os.Pipe()
	if err != nil {
		return err
	}
	out, childOut, err := os.Pipe()
	if err != nil {
		childIn.Close()
		in.Close()
		return err
	}
	cmd := exec.Command(path, "--remote-debugging-pipe", "--user-data-dir="+dir, "--no-first-run", "--no-default-browser-check",
		"--disable-sync", "--window-size=1100,800",
		// no window until there is something to show, and as little else
		// running as the browser allows
		"--no-startup-window", "--disable-background-networking", "--disable-component-update", "--disable-default-apps",
		"--disable-features=Translate,OptimizationHints,MediaRouter,SpareRendererForSitePerProcess")
	cmd.WaitDelay = 5 * time.Second
	cmd.ExtraFiles = []*os.File{childIn, childOut} // fds 3 and 4, where the pipe mode looks
	// Chrome touches its own bundle as it starts; in Tack's name, macOS warns
	// that Tack was "prevented from modifying apps on your Mac"
	desktop.Apart(cmd)
	err = cmd.Start()
	childIn.Close()
	childOut.Close()
	if err != nil {
		in.Close()
		out.Close()
		return fmt.Errorf("abrir o navegador: %w", err)
	}
	b.cmd, b.in = cmd, in
	go b.read(out)
	return nil
}

func (b *Browser) read(out *os.File) {
	defer out.Close()
	r := bufio.NewReaderSize(out, 1<<20)
	var err error
	for {
		var line []byte
		if line, err = r.ReadBytes(0); err != nil {
			break
		}
		var m cdpReply
		if json.Unmarshal(line[:len(line)-1], &m) != nil {
			continue
		}
		if m.ID == 0 { // an event
			var c struct{ Name, Payload string }
			if m.Method == "Runtime.bindingCalled" && json.Unmarshal(m.Params, &c) == nil {
				b.mu.Lock()
				fn := b.listeners[c.Name]
				b.mu.Unlock()
				if fn != nil {
					fn(c.Payload)
				}
			}
			continue
		}
		b.mu.Lock()
		ch := b.pending[m.ID]
		delete(b.pending, m.ID)
		b.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	}
	if errors.Is(err, io.EOF) {
		err = errors.New("o navegador do Teams foi fechado")
	}
	b.mu.Lock()
	b.dead = err
	for id, ch := range b.pending {
		close(ch)
		delete(b.pending, id)
	}
	b.mu.Unlock()
	_ = b.cmd.Wait()
	close(b.ended)
}

// listen has the page's window.<binding>(text) call fn, on the goroutine
// that reads the browser. Safe to repeat: a new page needs it again.
func (b *Browser) listen(ctx context.Context, binding string, fn func(string)) error {
	s, err := b.page(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	if b.listeners == nil {
		b.listeners = map[string]func(string){}
	}
	b.listeners[binding] = fn
	if b.boundTo != s {
		b.boundTo, b.bound = s, map[string]bool{}
	}
	done := b.bound[binding]
	b.mu.Unlock()
	if done {
		return nil
	}
	if err := b.call(ctx, s, "Runtime.enable", nil, nil); err != nil {
		return err
	}
	if err := b.call(ctx, s, "Runtime.addBinding", obj{"name": binding}, nil); err != nil {
		return err
	}
	b.mu.Lock()
	b.bound[binding] = true
	b.mu.Unlock()
	return nil
}

// Close closes the browser and waits for it to save its profile.
func (b *Browser) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if b.call(ctx, "", "Browser.close", nil, nil) != nil && b.in == nil {
		return // never ran
	}
	b.in.Close() // the browser also ends when its pipe does
	select {
	case <-b.ended:
	case <-time.After(5 * time.Second):
	}
}

// Reveal shows the window, for the viewer to sign in.
func (b *Browser) Reveal(ctx context.Context) error {
	var ts struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	if err := b.call(ctx, "", "Target.getTargets", nil, &ts); err != nil {
		return err
	}
	for _, t := range ts.TargetInfos {
		if t.Type == "page" && t.TargetID != b.callWindow() {
			if err := b.windowOf(ctx, t.TargetID, "normal"); err != nil {
				return err
			}
			return b.call(ctx, "", "Target.activateTarget", obj{"targetId": t.TargetID}, nil)
		}
	}
	return b.call(ctx, "", "Target.createTarget", obj{"url": teamsURL}, nil)
}

func (b *Browser) call(ctx context.Context, session, method string, params, out any) error {
	select {
	case <-b.started:
	case <-ctx.Done():
		return ctx.Err()
	}
	b.mu.Lock()
	if b.dead != nil {
		b.mu.Unlock()
		return b.dead
	}
	b.next++
	id, ch := b.next, make(chan cdpReply, 1)
	b.pending[id] = ch
	msg := obj{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	raw, err := json.Marshal(msg)
	if err == nil {
		_, err = b.in.Write(append(raw, 0))
	}
	if err != nil {
		delete(b.pending, id)
	}
	b.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
		return ctx.Err()
	case m, ok := <-ch:
		switch {
		case !ok:
			return errors.New("o navegador do Teams foi fechado")
		case m.Error != nil:
			return fmt.Errorf("%s: %s", method, m.Error.Message)
		case out != nil:
			return json.Unmarshal(m.Result, out)
		}
		return nil
	}
}

var errNoPage = errors.New("nenhuma página do Teams aberta ainda")

// page attaches to the Teams page. Pages on any other host, Microsoft's
// sign-in included, are never touched.
func (b *Browser) page(ctx context.Context) (string, error) {
	var ts struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
			URL      string `json:"url"`
		} `json:"targetInfos"`
	}
	if err := b.call(ctx, "", "Target.getTargets", nil, &ts); err != nil {
		return "", err
	}
	found, pages := "", 0
	b.mu.Lock()
	target, session, callWin := b.target, b.session, b.callWin
	b.mu.Unlock()
	for _, t := range ts.TargetInfos {
		if t.Type != "page" || t.TargetID == callWin {
			continue
		}
		pages++
		u, err := url.Parse(t.URL)
		if err != nil || u.Scheme != "https" || !teamsHost(u.Hostname()) {
			continue
		}
		if t.TargetID == target && session != "" {
			return session, nil
		}
		if found == "" {
			found = t.TargetID
		}
	}
	if pages == 0 { // the window was closed but the browser still runs
		if err := b.call(ctx, "", "Target.createTarget", obj{"url": teamsURL}, nil); err != nil {
			return "", err
		}
	}
	if found == "" {
		return "", errNoPage
	}
	var at struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.call(ctx, "", "Target.attachToTarget", obj{"targetId": found, "flatten": true}, &at); err != nil {
		return "", err
	}
	b.mu.Lock()
	b.target, b.session = found, at.SessionID
	b.mu.Unlock()
	return at.SessionID, nil
}

// eval runs an expression in the Teams page and decodes what it resolves to.
func (b *Browser) eval(ctx context.Context, expr string, out any) error {
	s, err := b.page(ctx)
	if err != nil {
		return err
	}
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := b.call(ctx, s, "Runtime.evaluate", obj{"expression": expr, "awaitPromise": true, "returnByValue": true}, &r); err != nil {
		b.mu.Lock()
		b.session = "" // the page may have gone: attach again next time
		b.mu.Unlock()
		return err
	}
	if e := r.ExceptionDetails; e != nil {
		first, _, _ := strings.Cut(e.Exception.Description, "\n")
		return fmt.Errorf("página do Teams: %s %s", e.Text, first)
	}
	return json.Unmarshal(r.Result.Value, out)
}

// Park leaves Teams web, which keeps the session but stops running, and
// minimizes the window.
func (b *Browser) Park(ctx context.Context) error {
	s, err := b.page(ctx)
	if err != nil {
		return err
	}
	if err := b.call(ctx, s, "Page.navigate", obj{"url": parkURL}, nil); err != nil {
		return err
	}
	return b.window(ctx, "minimized")
}

// Load opens Teams web, which renews a session by itself when it can.
func (b *Browser) Load(ctx context.Context) error {
	s, err := b.page(ctx)
	if err != nil {
		return err
	}
	return b.call(ctx, s, "Page.navigate", obj{"url": teamsURL}, nil)
}

// Show brings Teams web back for the viewer to sign in again.
func (b *Browser) Show(ctx context.Context) error {
	s, err := b.page(ctx)
	if err != nil {
		return err
	}
	if err := b.call(ctx, s, "Page.navigate", obj{"url": teamsURL}, nil); err != nil {
		return err
	}
	return b.window(ctx, "normal")
}

func (b *Browser) window(ctx context.Context, state string) error {
	b.mu.Lock()
	target := b.target
	b.mu.Unlock()
	return b.windowOf(ctx, target, state)
}

func (b *Browser) windowOf(ctx context.Context, target, state string) error {
	var w struct {
		WindowID int `json:"windowId"`
	}
	if err := b.call(ctx, "", "Browser.getWindowForTarget", obj{"targetId": target}, &w); err != nil {
		return err
	}
	return b.call(ctx, "", "Browser.setWindowBounds", obj{"windowId": w.WindowID, "bounds": obj{"windowState": state}}, nil)
}

func (b *Browser) callWindow() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.callWin
}

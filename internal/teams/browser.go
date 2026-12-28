package teams

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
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
	quit      chan struct{} // closed by Close
	closing   bool
	signing   bool // the window is up for the viewer to sign in
	shut      bool // and the viewer closed it

	// what KeepOpen was given, and how the reopening goes
	back     func()
	trouble  func()
	reviving bool
	falls    int
	openedAt time.Time

	replacing bool // the page was closed, another is on its way

	making int             // pages being asked for
	made   map[string]bool // those there are because we asked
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

// browserPath finds the browser; a var for tests.
var browserPath = findBrowser

func findBrowser() (string, error) {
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
	return "", errors.New(tr("preciso do Chrome, Edge, Brave ou Chromium instalado para o login do Teams"))
}

// NewBrowser is the browser with its profile in dir. It isn't running until
// Start; what is asked of it before waits.
func NewBrowser(dir string) *Browser {
	_, err := os.Stat(filepath.Join(dir, "Default"))
	return &Browser{dir: dir, first: errors.Is(err, os.ErrNotExist), pending: map[int]chan cdpReply{}, started: make(chan struct{}), ended: make(chan struct{}), quit: make(chan struct{})}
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
	page := parked()
	if b.first {
		page = obj{"url": teamsURL, "newWindow": true}
	}
	if err := b.create(ctx, page, nil); err != nil {
		if err := b.create(ctx, obj{"url": teamsURL}, nil); err != nil {
			b.Close()
			return fmt.Errorf("abrir o Teams no navegador: %w", err)
		}
	}
	if b.first {
		b.mu.Lock()
		b.signing = true
		b.mu.Unlock()
	}
	return nil
}

// parked is a page that keeps the session, out of the way.
func parked() obj {
	return obj{"url": parkURL, "newWindow": true, "background": true, "windowState": "minimized"}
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
	b.mu.Lock()
	b.cmd, b.in, b.dead, b.ended, b.openedAt = cmd, in, nil, make(chan struct{}), time.Now()
	b.session, b.target, b.callWin, b.boundTo, b.replacing = "", "", "", "", false
	b.making, b.made = 0, map[string]bool{}
	ended, closing := b.ended, b.closing
	b.mu.Unlock()
	go b.read(out, cmd, ended)
	go func() { // tells when a page is closed; the answer is read by read
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = b.send(ctx, "", "Target.setDiscoverTargets", obj{"discover": true}, nil)
	}()
	if closing { // Close came meanwhile, and saw the one before
		in.Close()
		return errClosed
	}
	return nil
}

var errClosed = errors.New("o navegador do Teams foi fechado")

var (
	reviveAfter = time.Second     // the first wait before opening it again
	pageAnswers = 5 * time.Second // a page that takes longer to say "1" has crashed
)

// KeepOpen has the browser opened again whenever it ends by itself: it
// crashed, or somebody quit it from a call's window. back is called each
// time it is up again, trouble once when it doesn't come back.
func (b *Browser) KeepOpen(back, trouble func()) {
	b.mu.Lock()
	b.back, b.trouble = back, trouble
	gone := b.dead != nil
	b.mu.Unlock()
	if gone {
		go b.revive()
	}
}

func (b *Browser) revive() {
	b.mu.Lock()
	if b.reviving || b.closing || b.back == nil {
		b.mu.Unlock()
		return
	}
	b.reviving = true
	if time.Since(b.openedAt) > time.Minute { // else it falls as soon as it opens: wait longer each time
		b.falls = 0
	}
	back, trouble := b.back, b.trouble
	b.mu.Unlock()
	for {
		b.mu.Lock()
		n := b.falls
		b.falls++
		b.mu.Unlock()
		if n == 3 && trouble != nil {
			trouble()
		}
		wait := reviveAfter << min(n, 7)
		log.Printf("teams: o navegador do Teams fechou; abro de novo em %s", wait)
		var err error
		select {
		case <-b.quit:
			err = errClosed
		case <-time.After(wait):
			err = b.reopen()
		}
		b.mu.Lock()
		closing := b.closing
		if err == nil && b.dead != nil && !closing { // it fell again already, when revive was still here
			err = b.dead
		}
		if err == nil || closing {
			b.reviving = false
		}
		b.mu.Unlock()
		switch {
		case closing:
			return
		case err == nil:
			log.Print("teams: navegador do Teams de volta")
			back()
			return
		}
		log.Printf("teams: abrir o navegador de novo: %v", err)
	}
}

func (b *Browser) reopen() error {
	if err := b.launch(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err := b.create(ctx, parked(), nil)
	if err != nil {
		b.mu.Lock()
		in, ended := b.in, b.ended
		b.mu.Unlock()
		in.Close()
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
		}
	}
	return err
}

// checkPage replaces the page when it no longer answers at all, which the
// browser itself survives.
func (b *Browser) checkPage(session, target string) {
	ctx, cancel := context.WithTimeout(context.Background(), pageAnswers)
	defer cancel()
	if b.call(ctx, session, "Runtime.evaluate", obj{"expression": "1"}, nil) == nil {
		return
	}
	b.mu.Lock()
	mine := b.dead == nil && !b.closing && b.target == target && b.back != nil && !b.signing
	if mine {
		b.target, b.session = "", ""
	}
	back := b.back
	b.mu.Unlock()
	if !mine {
		return
	}
	log.Print("teams: a página do Teams parou de responder; abro outra")
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = b.create(ctx, parked(), nil) // first, or the last window's end could end the browser
	_ = b.call(ctx, "", "Target.closeTarget", obj{"targetId": target}, nil)
	back()
}

// closed is the end of a page. The one that keeps the session is replaced at
// once: until there is another, nobody's call rings here.
func (b *Browser) closed(target string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.made, target)
	switch target {
	case "":
	case b.callWin:
		b.callWin = ""
	case b.target:
		b.target, b.session = "", ""
		if b.dead == nil && !b.closing && !b.signing && !b.replacing && b.back != nil {
			b.replacing = true
			go b.replace(b.back)
		}
	}
}

func (b *Browser) replace(back func()) {
	log.Print("teams: a janela que fala com o Teams foi fechada; abro outra")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err := b.create(ctx, parked(), nil)
	b.mu.Lock()
	b.replacing = false
	b.mu.Unlock()
	for err == nil {
		if _, err = b.page(ctx); !errors.Is(err, errNoPage) {
			break
		}
		select { // it is still loading
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(50 * time.Millisecond):
			err = nil
		}
	}
	if err != nil {
		log.Printf("teams: abrir a janela de novo: %v", err)
	}
	back()
}

func (b *Browser) read(out *os.File, cmd *exec.Cmd, ended chan struct{}) {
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
			var c struct{ Name, Payload, TargetID string }
			if m.Method == "Target.targetDestroyed" && json.Unmarshal(m.Params, &c) == nil {
				b.closed(c.TargetID)
			} else if m.Method == "Target.targetCreated" {
				b.opened(m.Params)
			} else if m.Method == "Runtime.bindingCalled" && json.Unmarshal(m.Params, &c) == nil {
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
		err = errClosed
	}
	b.mu.Lock()
	b.dead = err
	for id, ch := range b.pending {
		close(ch)
		delete(b.pending, id)
	}
	b.mu.Unlock()
	_ = cmd.Wait()
	close(ended)
	b.revive()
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
	b.mu.Lock()
	if !b.closing {
		b.closing = true
		close(b.quit)
	}
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if b.call(ctx, "", "Browser.close", nil, nil) != nil && b.in == nil {
		return // never ran
	}
	b.mu.Lock()
	in, ended := b.in, b.ended
	b.mu.Unlock()
	in.Close() // the browser also ends when its pipe does
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
	}
}

// Shut reports, once, whether the viewer closed the sign-in window.
func (b *Browser) Shut() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	was := b.shut
	b.shut = false
	return was
}

// Reveal shows the window, for the viewer to sign in.
func (b *Browser) Reveal(ctx context.Context) (err error) {
	defer func() {
		if err == nil { // only once it is there: page takes no window for a closed one
			b.mu.Lock()
			b.signing, b.shut = true, false
			b.mu.Unlock()
		}
	}()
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
	return b.create(ctx, obj{"url": teamsURL}, nil)
}

func (b *Browser) call(ctx context.Context, session, method string, params, out any) error {
	select {
	case <-b.started:
	case <-ctx.Done():
		return ctx.Err()
	}
	return b.send(ctx, session, method, params, out)
}

// send is call, for a browser that is only starting too.
func (b *Browser) send(ctx context.Context, session, method string, params, out any) error {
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
			return errClosed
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
	found, pages, parkedAt := "", 0, false
	b.mu.Lock()
	target, session, callWin, signing, replacing := b.target, b.session, b.callWin, b.signing, b.replacing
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
			found, parkedAt = t.TargetID, t.URL == parkURL
		}
	}
	if pages == 0 && !replacing { // the window was closed but the browser still runs
		if signing { // the viewer won't sign in now: it comes up again when asked for
			b.mu.Lock()
			b.signing, b.shut = false, true
			b.mu.Unlock()
		}
		if err := b.create(ctx, parked(), nil); err != nil {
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
	if parkedAt {
		go b.explain(at.SessionID)
	}
	return at.SessionID, nil
}

// explain has the parked window say what it is, to who finds it in the Dock.
// The page answers before its text is there, and loading would undo this.
func (b *Browser) explain(session string) {
	title, _ := json.Marshal(tr("Tack: pode deixar minimizada"))
	text, _ := json.Marshal(tr("O Tack usa esta janela para falar com o Teams: é por ela que chegam as mensagens e as ligações. Pode deixar minimizada. Se ela for fechada, o Tack abre outra."))
	expr := `(() => {
		if (location.href !== '` + parkURL + `' || document.readyState !== 'complete') return false;
		document.title = ` + string(title) + `;
		const p = document.createElement('p');
		p.textContent = ` + string(text) + `;
		p.style.cssText = 'font: 18px/1.5 system-ui; max-width: 34em; margin: 20vh auto; white-space: normal';
		document.body.replaceChildren(p);
		return true;
	})()`
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		var r struct {
			Result struct {
				Value json.RawMessage `json:"value"`
			} `json:"result"`
		}
		if b.call(ctx, session, "Runtime.evaluate", obj{"expression": expr, "returnByValue": true}, &r) != nil || string(r.Result.Value) != "false" {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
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
		target := b.target
		if ctx.Err() == nil && b.session == s {
			b.session = "" // the page may have gone: attach again next time
		} // a slow answer keeps it: each session left behind repeats what the page tells
		b.mu.Unlock()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || strings.Contains(err.Error(), "crashed") {
			go b.checkPage(s, target)
		}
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
	b.mu.Lock()
	b.signing = false
	b.mu.Unlock()
	s, err := b.page(ctx)
	if err != nil {
		return err
	}
	if err := b.call(ctx, s, "Page.navigate", obj{"url": parkURL}, nil); err != nil {
		return err
	}
	go b.explain(s)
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
	if err := b.Load(ctx); err != nil && !errors.Is(err, errNoPage) { // no page of Teams: it is at the sign-in already
		return err
	}
	return b.Reveal(ctx)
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

package teams

import (
	"context"
	"encoding/json"
	"log"
	"net/url"
	"os/exec"
	"time"

	"github.com/some-du6e/clack/internal/desktop"
)

// This browser is a second one of the viewer's own, and the system can't tell
// them apart: a link they click anywhere, or the browser's icon, may land
// here. What lands here goes on to theirs.

// create asks for a page. One that opens without it isn't ours.
func (b *Browser) create(ctx context.Context, arg, out any) error {
	b.mu.Lock()
	b.making++
	b.mu.Unlock()
	var raw json.RawMessage
	err := b.call(ctx, "", "Target.createTarget", arg, &raw)
	var made struct {
		TargetID string `json:"targetId"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &made)
	}
	b.mu.Lock()
	b.making = max(b.making-1, 0)
	if made.TargetID != "" && b.made != nil {
		b.made[made.TargetID] = true
	}
	b.mu.Unlock()
	if err == nil && out != nil {
		err = json.Unmarshal(raw, out)
	}
	return err
}

type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	URL      string `json:"url"`
	Opener   string `json:"openerId"`
}

// opened is a page that came up. It must not block: it runs where the
// browser's answers are read.
func (b *Browser) opened(params json.RawMessage) {
	var e struct {
		Info targetInfo `json:"targetInfo"`
	}
	if json.Unmarshal(params, &e) == nil && e.Info.Type == "page" && e.Info.Opener == "" { // else a page of ours opened it
		go b.stray(e.Info)
	}
}

func (b *Browser) stray(t targetInfo) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for { // the answer that says a page is ours comes after the page
		b.mu.Lock()
		making, ours, seen := b.making > 0, b.made[t.TargetID], b.signing || b.callWin != ""
		b.mu.Unlock()
		if ours {
			return
		}
		if !making {
			to, wait := onward(t.URL)
			if to == newWindow && seen { // they opened it in the window that is up
				return
			}
			if !wait {
				if to != "" {
					b.passOn(ctx, t.TargetID, to)
				}
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
		var is struct {
			Info targetInfo `json:"targetInfo"`
		}
		if b.call(ctx, "", "Target.getTargetInfo", obj{"targetId": t.TargetID}, &is) != nil {
			return // closed already
		}
		t.URL = is.Info.URL
	}
}

const newWindow = "new window"

// onward is where a page that isn't ours belongs: a link, a new window, or ""
// to leave it. wait: it doesn't say yet.
func onward(at string) (to string, wait bool) {
	u, err := url.Parse(at)
	switch {
	case err != nil || at == parkURL || at == teamsURL: // ours, whose answer never came
		return "", false
	case at == "" || at == "about:blank":
		return "", true
	case (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" || u.Scheme == "file":
		return u.String(), false
	case u.Host == "newtab" || u.Host == "new-tab-page":
		return newWindow, false
	}
	return "", false
}

func (b *Browser) passOn(ctx context.Context, target, to string) {
	log.Print("teams: um link caiu no navegador do Tack; passo para o seu")
	_ = b.call(ctx, "", "Target.closeTarget", obj{"targetId": target}, nil)
	b.mu.Lock()
	hide := !b.signing && b.target != ""
	b.mu.Unlock()
	if hide { // it may have come up with the link
		_ = b.window(ctx, "minimized")
	}
	if to == newWindow {
		to = ""
	}
	if err := viewersBrowser(to); err != nil {
		log.Printf("teams: abrir no seu navegador: %v", err)
	}
}

// viewersBrowser opens a link, or with "" a window, in the viewer's own
// browser; a var for tests. Started without a profile of ours the program
// hands it to the one that runs, or becomes it.
var viewersBrowser = func(link string) error {
	path, err := browserPath()
	if err != nil {
		return err
	}
	var args []string
	if link != "" {
		args = append(args, link)
	}
	cmd := exec.Command(path, args...)
	cmd.WaitDelay = 5 * time.Second
	desktop.Apart(cmd)
	desktop.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

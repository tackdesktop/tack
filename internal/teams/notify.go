package teams

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

const noticeBinding = "__tackNotice"

// notices are the notifications still on screen, by id.
type notices struct {
	mu      sync.Mutex
	granted bool
	on      map[string]func()
}

// Notify shows a notification through the sign-in browser, which macOS
// already lets show them. What it says goes no further than the screen.
func (b *Browser) Notify(ctx context.Context, id, title, body string, silent bool, clicked func()) error {
	n := &b.notices
	if err := b.listen(ctx, noticeBinding, func(id string) {
		n.mu.Lock()
		f := n.on[id]
		delete(n.on, id)
		n.mu.Unlock()
		if f != nil {
			go f()
		}
	}); err != nil {
		return err
	}
	n.mu.Lock()
	granted := n.granted
	if n.on == nil {
		n.on = map[string]func(){}
	}
	if len(n.on) > 200 { // never clicked
		n.on = map[string]func(){}
	}
	n.on[id] = clicked
	n.mu.Unlock()
	if !granted {
		if err := b.call(ctx, "", "Browser.grantPermissions", obj{"origin": "https://teams.cloud.microsoft", "permissions": []string{"notifications", "audioCapture", "videoCapture", "displayCapture"}}, nil); err != nil {
			return err
		}
		n.mu.Lock()
		n.granted = true
		n.mu.Unlock()
	}
	arg, _ := json.Marshal(obj{"id": id, "title": title, "body": body, "silent": silent})
	var shown bool
	err := b.eval(ctx, `new Promise((done) => {
		const a = `+string(arg)+`;
		if (Notification.permission !== 'granted') return done(false);
		const n = new Notification(a.title, {body: a.body, tag: a.id, silent: a.silent});
		(window.__tackNotices = window.__tackNotices || new Set()).add(n);
		n.onclick = () => { window.`+noticeBinding+`(a.id); n.close(); };
		n.onclose = () => window.__tackNotices.delete(n);
		n.onshow = () => done(true);
		n.onerror = () => done(false);
		setTimeout(() => done(true), 3000);
	})`, &shown)
	if err == nil && !shown {
		err = errors.New(tr("o navegador não mostrou a notificação"))
	}
	return err
}

// Notifier adapts Notify to the interface's.
func (b *Browser) Notifier(ctx context.Context) func(id, title, body string, silent bool, clicked func()) error {
	return func(id, title, body string, silent bool, clicked func()) error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return b.Notify(ctx, id, title, body, silent, clicked)
	}
}

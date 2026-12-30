package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// livePage is a page whose script holds the sockets.
type livePage struct {
	*fakePage
	mu     sync.Mutex
	tokens int    // handed to the script
	proofs int    // asked of its sockets
	how    string // what the script says of its socket
	asked  func() // run as it is asked
}

func (p *livePage) listen(context.Context, string, func(string)) error { return nil }

func (p *livePage) eval(ctx context.Context, expr string, out any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case strings.Contains(expr, "confirmAlive()") && !strings.Contains(expr, ".ensure({token"):
		p.proofs++
	case strings.Contains(expr, ".ensure({token"):
		p.tokens++
		if p.asked != nil {
			p.asked()
		}
		body, _ := json.Marshal(p.how)
		return json.Unmarshal([]byte(`{"results":[{"status":200,"body":`+string(body)+`}]}`), out)
	default:
		return p.fakePage.eval(ctx, expr, out)
	}
	return json.Unmarshal([]byte(`{"results":[{"status":200,"body":null}]}`), out)
}

func (p *livePage) seen() (tokens, proofs int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tokens, p.proofs
}

// After a sleep the script has an old token and maybe a dead socket: it gets a
// fresh one and has to prove itself at once, not at the next round two minutes
// later.
func TestWokeRenewsTheSocket(t *testing.T) {
	b, fake, _ := serveRemote(t)
	p := &livePage{fakePage: fake}
	b.remote.page = p
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Realtime(ctx)
	eventually(t, "the script never started", func() bool { n, _ := p.seen(); return n == 2 })
	if _, n := p.seen(); n != 0 {
		t.Error("asked for a proof without a sleep")
	}
	time.Sleep(50 * time.Millisecond)
	b.Woke()
	eventually(t, "no fresh token after the sleep", func() bool { n, m := p.seen(); return n == 4 && m == 1 })
	time.Sleep(100 * time.Millisecond)
	if n, m := p.seen(); n != 4 || m != 1 {
		t.Errorf("%d tokens and %d proofs for one sleep", n, m)
	}
}

// Before a call the socket has to show that it is there. The page had loaded
// again, nothing said so, and the call rang somebody whose answer went nowhere.
func TestCallAsksForItsSocket(t *testing.T) {
	const at = `{"channel":"endpoint","endpointId":"e","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/%s//unifiedPresenceService"}`
	was := socketBack
	socketBack = 300 * time.Millisecond
	defer func() { socketBack = was }()
	b, fake, _ := serveRemoteAs(t, true)
	p := &livePage{fakePage: fake}
	b.remote.page = p
	b.rung(fmt.Sprintf(at, "old"))
	set := func(how string, asked func()) {
		p.mu.Lock()
		p.how, p.asked = how, asked
		p.mu.Unlock()
	}
	where := func() string {
		b.lines.mu.Lock()
		defer b.lines.mu.Unlock()
		return b.lines.base
	}

	set("ready", func() { b.rung(fmt.Sprintf(at, "old")) })
	if err := b.reach(context.Background()); err != nil {
		t.Errorf("a socket that is there: %v", err)
	}
	set("waiting", nil) // the page is a new one
	var told *huddle.CallError
	if err := b.reach(context.Background()); !errors.As(err, &told) || b.lines.up() {
		t.Errorf("it would ring from a dead address: %v, up %v", err, b.lines.up())
	}
	set("connecting", func() { time.AfterFunc(50*time.Millisecond, func() { b.rung(fmt.Sprintf(at, "new")) }) })
	if err := b.reach(context.Background()); err != nil || !strings.Contains(where(), "/new/") {
		t.Errorf("on its way: %v, at %s", err, where())
	}
	set("connecting", func() { b.rung(fmt.Sprintf(at, "newer")) }) // it got there while it answered
	if err := b.reach(context.Background()); err != nil || !strings.Contains(where(), "/newer/") {
		t.Errorf("there already: %v, at %s", err, where())
	}
}

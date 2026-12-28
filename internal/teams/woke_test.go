package teams

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// livePage is a page whose script holds the sockets.
type livePage struct {
	*fakePage
	mu     sync.Mutex
	tokens int // handed to the script
	proofs int // asked of its sockets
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

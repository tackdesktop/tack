package teams

import (
	"context"
	"sync"
	"time"
)

// Opening the app reads many conversations and threads at once, and Teams
// answers 429 to who asks too fast. Reads share a few places, and when one is
// told to slow down they all wait.

const (
	readsAtOnce = 6
	filesAtOnce = 3
)

var calmDown = []time.Duration{time.Second, 3 * time.Second, 6 * time.Second}

type pace struct {
	once  sync.Once
	slots chan struct{}
	mu    sync.Mutex
	until time.Time // nobody asks before this
}

func (p *pace) read(ctx context.Context, places int, ask func() error) error {
	p.once.Do(func() { p.slots = make(chan struct{}, places) })
	for n := 0; ; n++ {
		if err := p.quiet(ctx); err != nil {
			return err
		}
		select {
		case p.slots <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		err := ask()
		<-p.slots
		if !isStatus(err, 429) || n == len(calmDown) {
			return err
		}
		p.mu.Lock()
		if t := time.Now().Add(calmDown[n]); t.After(p.until) {
			p.until = t
		}
		p.mu.Unlock()
	}
}

// quiet waits until reads may go on.
func (p *pace) quiet(ctx context.Context) error {
	for {
		p.mu.Lock()
		d := time.Until(p.until)
		p.mu.Unlock()
		if d <= 0 {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
	}
}

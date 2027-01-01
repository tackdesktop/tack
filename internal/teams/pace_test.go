package teams

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPace(t *testing.T) {
	was := calmDown
	calmDown = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
	defer func() { calmDown = was }()
	busy := statusError{"mensagens", 429}

	// many at once: few in flight, and all of them answered though Teams
	// refuses the first ones
	var p pace
	var now, most, asked atomic.Int32
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := p.read(context.Background(), readsAtOnce, func() error {
				most.Store(max(most.Load(), now.Add(1)))
				defer now.Add(-1)
				time.Sleep(time.Millisecond)
				if asked.Add(1) <= 5 {
					return busy
				}
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if most.Load() > readsAtOnce || asked.Load() != 45 {
		t.Errorf("%d at once, %d requests", most.Load(), asked.Load())
	}

	// it gives up, and doesn't repeat what failed for another reason
	n := 0
	if err := p.read(context.Background(), readsAtOnce, func() error { n++; return busy }); !isStatus(err, 429) || n != 3 {
		t.Errorf("%v after %d", err, n)
	}
	n = 0
	if err := p.read(context.Background(), readsAtOnce, func() error { n++; return errors.New("x") }); err == nil || n != 1 {
		t.Errorf("%v after %d", err, n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	p.until = time.Now().Add(time.Hour)
	if err := p.read(ctx, readsAtOnce, func() error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waited past its time: %v", err)
	}
}

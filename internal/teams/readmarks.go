package teams

import (
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
)

// How far the viewer read is kept twice in Teams: how far they got, and, when they left a
// conversation unread, the point they left it at. The second one rules while it is there,
// and each has the time it was made.

// marked reads an unread mark: the time everything after which is unread.
func marked(mark string) (until string, ok bool) {
	until, _, _ = strings.Cut(mark, ";")
	return until, until != "" && until != "0"
}

// madeAt is when a mark was made, by the clock of the device it was made on.
func madeAt(mark string) int64 {
	p := strings.Split(mark, ";")
	if len(p) < 2 {
		return 0
	}
	at, _ := strconv.ParseInt(p[1], 10, 64)
	return at
}

// reading is what is being told to Teams of the reading of a conversation, or of a thread.
type reading struct {
	at   int64     // when it was last read here, until Teams' list after that is seen
	busy int       // what is on its way
	done time.Time // when the last of it got there

	// of a thread (thread_marks.go)
	turn sync.Mutex
	last map[string]string // what was told last
}

// telling notes that Teams is being told; what it returns notes the end of it.
func (b *Bridge) telling(ch string) (told func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.reads[ch]
	if r == nil {
		r = &reading{}
		b.reads[ch] = r
	}
	r.busy++
	return func() {
		b.mu.Lock()
		r.busy--
		r.done = time.Now()
		again := b.unsure && r.busy == 0
		b.mu.Unlock()
		if again { // a list came meanwhile, and was left for the next one
			b.hurry()
		}
	}
}

// readAsThere has ch read up to where Teams says, in a list asked for at begun.
func (b *Bridge) readAsThere(ch string, c rawConversation, begun time.Time) {
	mark := c.Properties.Bookmark
	until, back := marked(mark)
	b.mu.Lock()
	r := b.reads[ch]
	if r != nil && (r.busy > 0 || !begun.After(r.done)) { // the list may be from before that
		b.unsure = true
		b.mu.Unlock()
		return
	}
	moved := mark != "" && mark != b.own.marks[ch]
	undone := moved && back && r != nil && madeAt(mark) < r.at // it was read here after that
	if moved {
		b.own.marks[ch] = mark
		if back && !undone {
			b.readTo[ch] = until // reading it again is news to Teams
		}
	}
	if r != nil {
		r.at = 0 // an unread mark that comes from now on was made after it
	}
	b.mu.Unlock()
	switch {
	case undone:
		go b.unmark(ch, c.ID)
	case back && moved:
		if ts, err := slackTS(until); err == nil {
			b.sess.World.MarkTo(ch, ts)
		}
	case !back: // read on the phone or in Teams: read here too
		h, _, _ := strings.Cut(c.Properties.Horizon, ";")
		if ms, err := strconv.ParseInt(h, 10, 64); err == nil && ms > 0 {
			if ts, err := slackTS(h); err == nil {
				b.sess.World.MarkRead(ch, ts)
			}
		}
	}
}

// unmark takes an unread mark off in Teams.
func (b *Bridge) unmark(ch, conv string) {
	defer b.telling(ch)()
	clear := cleared()
	ctx, cancel := b.writing()
	defer cancel()
	if err := b.remote.property(ctx, "leitura", conv, bookmark, clear); err != nil {
		log.Printf("teams: %v", err)
		return
	}
	b.mu.Lock()
	b.own.marks[ch] = clear
	b.mu.Unlock()
}

// cleared is the mark of a conversation that isn't left unread.
func cleared() string { return "0;" + strconv.FormatInt(time.Now().UnixMilli(), 10) + ";0" }

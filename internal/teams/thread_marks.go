package teams

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// Teams keeps, of each thread of a channel, how far the viewer read it (ch), the point they
// left it unread at (chb, which rules while it isn't 0), and whether they follow it (f).

var (
	_ demo.ThreadMarks = (*Bridge)(nil)

	threadStates = regexp.MustCompile(`^/api/chatsvc/[a-z0-9-]+/v1/users/ME/conversations/[^/]+/getrcmetadata$`)
)

const (
	threadFollowed   = 1
	threadUnfollowed = 3

	threadsAsked = 50 // of a channel: those answered last
)

func (b *Bridge) ThreadRead(ch, root, ts string, unread bool) {
	id, err := strconv.ParseInt(teamsID(ts), 10, 64)
	if err != nil {
		return
	}
	if unread {
		b.threadMark(ch, root, "", obj{"chb": id})
	} else {
		b.threadMark(ch, root, "", obj{"ch": id, "chb": 0})
	}
}

func (b *Bridge) ThreadFollow(ch, root string, on bool) {
	f := threadUnfollowed
	if on {
		f = threadFollowed
	}
	b.threadMark(ch, root, "/f", obj{"f": f})
}

// threadMark tells Teams of a thread, until it takes it or there is something newer to say;
// what tells its reading from its being followed.
func (b *Bridge) threadMark(ch, root, what string, body obj) {
	conv, ok := b.convOf(ch)
	if _, _, channel := b.channel(ch); !ok || !channel {
		return
	}
	over := b.telling(ch + "/" + root)
	raw, _ := json.Marshal(body)
	b.mu.Lock()
	r := b.reads[ch+"/"+root]
	if r.last == nil {
		r.last = map[string]string{}
	}
	same := r.last[what] == string(raw)
	r.last[what] = string(raw)
	b.mu.Unlock()
	if same {
		over()
		return
	}
	go func() {
		defer over()
		r.turn.Lock() // in the order they were done
		defer r.turn.Unlock()
		for try := range readTries {
			if try > 0 && !sleep(b.ctx, time.Duration(try*try)*readRest) {
				return
			}
			b.mu.Lock()
			passed := r.last[what] != string(raw)
			b.mu.Unlock()
			if passed {
				return
			}
			ctx, cancel := b.writing()
			err := logged(b.remote.do(ctx, "thread", "PUT", audIC3, b.remote.conversation(conv, "")+"/rcmetadata/"+teamsID(root), body, nil))
			cancel()
			if err == nil || isStatus(err, 403) || isStatus(err, 404) {
				return
			}
		}
		b.mu.Lock()
		if r.last[what] == string(raw) { // the next time it is done, it is news
			delete(r.last, what)
		}
		b.mu.Unlock()
	}()
}

// threadLook is when the threads were last asked about.
type threadLook struct {
	mu        sync.Mutex
	busy      bool
	some, all time.Time // those with something unread, and every one

	refused map[string]time.Time // until when a channel that refused isn't asked about
}

// lookAtThreads has the threads read, left unread and followed on other devices come here:
// those with something unread every minute, while somebody is there, and the others now and
// then. It doesn't wait for them.
func (b *Bridge) lookAtThreads(ctx context.Context, now time.Time) {
	t := &b.threads
	t.mu.Lock()
	defer t.mu.Unlock()
	every := now.Sub(t.all) > 15*time.Minute
	if t.busy || !every && now.Sub(t.some) < time.Minute {
		return
	}
	t.busy, t.some = true, now
	if every {
		t.all = now
	}
	go func() {
		err := b.threadsAsThere(ctx, now, !every)
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.busy = false; err != nil && ctx.Err() == nil {
			log.Printf("teams: threads: %v", err)
		}
	}()
}

// threadsAsThere asks about the threads of each channel. One that refuses, as one the viewer
// left does, is left alone for an hour, and doesn't hold the others.
func (b *Bridge) threadsAsThere(ctx context.Context, now time.Time, unread bool) error {
	var failed error
	days := 7 // anyone may be followed there
	if unread {
		days = 60
	}
	t := &b.threads
	for ch, roots := range b.sess.World.ThreadsSince(time.Now().AddDate(0, 0, -days), unread) {
		conv, ok := b.convOf(ch)
		if _, _, channel := b.channel(ch); !ok || !channel || b.hiddenChannel(ch) {
			continue
		}
		t.mu.Lock()
		wait := now.Before(t.refused[ch])
		t.mu.Unlock()
		if wait {
			continue
		}
		err := b.threadsOf(ctx, ch, conv, roots[:min(len(roots), threadsAsked)])
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return err
		case isStatus(err, 400), isStatus(err, 403), isStatus(err, 404):
			log.Printf("teams: threads: %v", err)
			t.mu.Lock()
			if t.refused == nil {
				t.refused = map[string]time.Time{}
			}
			t.refused[ch] = now.Add(time.Hour)
			t.mu.Unlock()
		default:
			failed = err
		}
	}
	return failed
}

// threadsOf brings what Teams has of these threads of a channel.
func (b *Bridge) threadsOf(ctx context.Context, ch, conv string, roots []string) error {
	ids := make([]int64, 0, len(roots))
	for _, r := range roots {
		if id, err := strconv.ParseInt(teamsID(r), 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	var got struct {
		List []struct {
			Root flexStr `json:"rootMessageId"`
			Meta struct {
				Read flexStr `json:"ch"`
				Left flexStr `json:"chb"`
				At   flexStr `json:"chbv"`
				F    int     `json:"f"`
			} `json:"rcMetadata"`
		} `json:"rcMetadataList"`
	}
	begun := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := b.remote.do(ctx, "threads", "POST", audIC3, b.remote.conversation(conv, "")+"/getrcmetadata", obj{"rootMessageIds": ids}, &got); err != nil {
		return err
	}
	var all []demo.ThreadState
	for _, x := range got.List {
		root, err := slackTS(string(x.Root))
		if err != nil {
			continue
		}
		t := demo.ThreadState{Root: root}
		if ts, err := slackTS(string(x.Meta.Read)); err == nil && strings.Trim(string(x.Meta.Read), "0") != "" {
			t.Read = ts
		}
		if ts, err := slackTS(string(x.Meta.Left)); err == nil && strings.Trim(string(x.Meta.Left), "0") != "" {
			t.Left, t.LeftAt = ts, string(x.Meta.Left)+";"+string(x.Meta.At)
		}
		if on := x.Meta.F == threadFollowed; on || x.Meta.F == threadUnfollowed {
			t.Follow = &on
		}
		b.mu.Lock()
		r := b.reads[ch+"/"+root]
		late := r != nil && (r.busy > 0 || !begun.After(r.done)) // it may be from before what was done here
		if r != nil && !late {
			clear(r.last) // what is told next is told against this
		}
		b.mu.Unlock()
		if !late {
			all = append(all, t)
		}
	}
	b.sess.World.SyncThreads(ch, all)
	return nil
}

package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// Optimistic sends.
//
// Send inserts a pending copy of the message into the cached timeline (or
// thread) under a local ts and emits Event{Type:"message"} with
// Msg.Pending=true at once. When Slack confirms (the realtime echo with
// the same client_msg_id, or the chat.postMessage reply, whichever comes
// first) the pending copy is replaced and Event{Type:"sent", ReplacesTS:
// <local ts>, TS: <real ts>, Msg} is emitted; the echo does not produce a
// second "message" event. On failure the copy stays with Failed=true
// (Event{Type:"update"}) until Resend or DiscardPending.

type pendingSend struct {
	opts      SendOpts
	ts        string // local ts of the pending copy
	local     *slack.Message
	realTS    string // set once confirmed
	failed    bool
	confirmed bool
	done      chan struct{} // closed on confirmation or discard to stop queued posts and retries
	place     *sendPlace    // in the line (nil with files)
	// files: a file message's placeholder (Upload): never Failed (Slack
	// removes it and gives the files back), and release frees its
	// previews once it is gone.
	files   bool
	release func()
	at      time.Time       // when it was first sent
	back    bool            // it failed, and was put in the field again
	over    bool            // and what it says arrived from there, in another message
	gone    []func()        // called once it arrived, for the fields not to have it anymore
	written json.RawMessage // what the field has: names and marks as they were typed
}

// pendingTS returns a local ts that sorts after everything cached in ch.
func (a *App) pendingTS(ch, threadTS string) string {
	now := time.Now()
	ts := fmt.Sprintf("%d.%06d", now.Unix(), now.Nanosecond()/1000)
	var last string
	if threadTS != "" {
		if th, ok := a.S.Thread(ch, threadTS); ok && len(th) > 0 {
			last = th[len(th)-1].TS
		}
	} else if tl := a.S.Timeline(ch); tl != nil && len(tl.Msgs) > 0 {
		last = tl.Msgs[len(tl.Msgs)-1].TS
	}
	a.mu.Lock()
	for _, p := range a.pending {
		if !p.confirmed && store.TSLess(last, p.ts) {
			last = p.ts
		}
	}
	a.mu.Unlock()
	if last != "" && !store.TSLess(last, ts) {
		ts = tsAfter(last)
	}
	return ts
}

// tsAfter returns ts plus one microsecond.
func tsAfter(ts string) string {
	sec, frac, ok := strings.Cut(ts, ".")
	s, err1 := strconv.ParseInt(sec, 10, 64)
	f, err2 := strconv.ParseInt(frac, 10, 64)
	if !ok || err1 != nil || err2 != nil || len(frac) != 6 {
		return ts + "1"
	}
	f++
	if f > 999999 {
		s, f = s+1, 0
	}
	return fmt.Sprintf("%d.%06d", s, f)
}

func isTopLevel(m *slack.Message) bool {
	return m.ThreadTS == "" || m.ThreadTS == m.TS || m.Subtype == "thread_broadcast" || m.ReplyBroadcast
}

// putLocal inserts or replaces a message in the cached timeline / thread.
func (a *App) putLocal(ch string, m slack.Message) {
	if isTopLevel(&m) {
		a.S.UpsertLocal(ch, m) // the local clock's ts: the notifications' maxTs takes the server's alone
	}
	if m.ThreadTS != "" && m.ThreadTS != m.TS {
		a.S.AddReplyLocal(ch, m)
	}
}

// putUnsent puts the viewer's sends that the server doesn't have in the page
// of ch, or of its thread, that has just been read: one that was answered from
// a notification, or from a list, was sent with nothing there to keep it.
func (a *App) putUnsent(ch, threadTS string) {
	var out []slack.Message
	a.mu.Lock()
	for _, p := range a.pending {
		if m := p.local; m != nil && !p.confirmed && p.opts.Channel == ch && (threadTS == "" && isTopLevel(m) || threadTS != "" && m.ThreadTS == threadTS) {
			out = append(out, *m)
		}
	}
	a.mu.Unlock()
	for _, m := range out {
		if !a.S.Holds(ch, m.TS, m.ClientMsgID) {
			a.putLocal(ch, m)
		}
	}
}

// putSent is putLocal for the server's copy of a send (the API's answer,
// or its echo once confirmed): its ts is the server's.
func (a *App) putSent(ch string, m slack.Message) {
	a.S.NoteAdded(m.TS)
	a.putLocal(ch, m)
}

// putChanged is putLocal for the socket's message_changed of a message no
// window or cached thread held: a top-level message goes into the window
// only inside the range the window holds (store.UpsertInRange: one older
// than a window with more history beyond it stays out, as Slack's invH
// keeps it a slice of its own), a reply to its cached thread.
func (a *App) putChanged(ch string, m slack.Message) {
	if isTopLevel(&m) {
		a.S.UpsertInRange(ch, m)
	}
	if m.ThreadTS != "" && m.ThreadTS != m.TS {
		a.S.AddReply(ch, m)
	}
}

// Send posts a message optimistically (see above). It blocks until Slack
// answers and returns the confirmed message.
func (a *App) Send(ctx context.Context, o SendOpts) (Message, error) {
	if o.Channel == "" {
		return Message{}, errors.New("core: Send needs a channel")
	}
	cid := o.ClientMsgID
	if cid == "" {
		cid = clientMsgID()
	}
	return a.send(ctx, o, cid)
}

// registerPending reserves a unique timestamp for both text and file sends, and a text's
// place in the line, which is the order of the timestamps.
func (a *App) registerPending(cid string, p *pendingSend) bool {
	if p.at.IsZero() {
		p.at = time.Now()
	}
	p.ts = a.pendingTS(p.opts.Channel, p.opts.ThreadTS)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending[cid] != nil {
		return false
	}
	// Concurrent sends can compute the same timestamp before either registers.
	for _, other := range a.pending {
		if !other.confirmed && !store.TSLess(other.ts, p.ts) {
			p.ts = tsAfter(other.ts)
		}
	}
	a.pending[cid] = p
	if !p.files {
		p.place = a.sendPlaceLocked(p.opts.Channel, p.opts.ThreadTS)
	}
	return true
}

func (a *App) send(ctx context.Context, o SendOpts, cid string) (Message, error) {
	return a.sendAs(ctx, &pendingSend{opts: o}, cid)
}

// sendAs is send of a message that may have been sent before.
func (a *App) sendAs(ctx context.Context, p *pendingSend, cid string) (Message, error) {
	o := p.opts
	p.done = make(chan struct{})
	if !a.registerPending(cid, p) {
		return Message{}, errors.New("core: client_msg_id already in use")
	}
	local := slack.Message{Type: "message", TS: p.ts, User: a.S.SelfID(), Text: o.Text, ThreadTS: o.ThreadTS,
		ClientMsgID: cid, Blocks: o.Blocks, ReplyBroadcast: o.Broadcast && o.ThreadTS != "", IsPending: true}
	a.mu.Lock()
	p.local = &local
	a.mu.Unlock()
	a.putLocal(o.Channel, local)
	v := a.message(o.Channel, &local)
	a.emit(Event{Type: "message", Channel: o.Channel, TS: p.ts, ThreadTS: o.ThreadTS, UserID: local.User, Msg: &v,
		ClientMsgID: cid, Reply: !isTopLevel(&local), ConvKind: a.kindOf(o.Channel)})

	m, err := a.postWithRateLimitRetry(ctx, p, slack.PostOpts{Channel: o.Channel, Text: o.Text, ThreadTS: o.ThreadTS,
		Broadcast: o.Broadcast, Blocks: o.Blocks, Attachments: o.Attachments, ClientMsgID: cid, BlocksOnly: o.BlocksOnly,
		AgentMessageSourceType: o.AgentMessageSourceType})
	if err != nil {
		// an earlier try's echo may have come while nothing waited for it: Resend forgets
		// that one before this one is known
		if got, ok := a.S.FindSent(o.Channel, cid); ok {
			a.confirmPending(o.Channel, &got)
		}
		a.mu.Lock()
		confirmed := p.confirmed
		if !confirmed && a.pending[cid] != p {
			a.mu.Unlock()
			return Message{}, err // discarded while the request was in flight
		}
		if !confirmed {
			p.failed = true
		}
		a.mu.Unlock()
		if confirmed { // the echo beat the (failed) reply: it was sent after all
			if got, ok := a.S.Find(o.Channel, p.realTS); ok {
				return a.message(o.Channel, &got), nil
			}
			// Even if the confirmed message was evicted from the window, never
			// fall through and re-insert the local copy as failed.
			return Message{TS: p.realTS, ClientMsgID: cid, Text: o.Text, ThreadTS: o.ThreadTS}, nil
		}
		fm, ok := a.S.Find(o.Channel, p.ts)
		if !ok {
			// its copy went meanwhile (a newest page that started the
			// window over, an eviction): Slack's sendMessage puts the
			// failed message back at the end (addMsgToEnd) so it can be
			// retried
			a.putLocal(o.Channel, local)
			if !a.isPlaceholder(cid, p.ts) {
				a.S.Remove(o.Channel, p.ts)
				return Message{}, err
			}
			if fm, ok = a.S.Find(o.Channel, p.ts); !ok {
				fm = local // nobody has read the conversation yet: it is there once they do (putUnsent)
			}
		}
		fv := a.message(o.Channel, &fm)
		a.emit(Event{Type: "update", Channel: o.Channel, TS: p.ts, ThreadTS: o.ThreadTS, Msg: &fv, ClientMsgID: cid})
		if canResend(err) {
			a.emit(Event{Type: "send_failed", Channel: o.Channel, TS: p.ts, ThreadTS: o.ThreadTS, Msg: &fv, ClientMsgID: cid, ConvKind: a.kindOf(o.Channel)})
		}
		return Message{}, err
	}
	if m.ClientMsgID == "" {
		m.ClientMsgID = cid
	}
	if m.ThreadTS == "" {
		m.ThreadTS = o.ThreadTS
	}
	if o.Broadcast && o.ThreadTS != "" {
		m.ReplyBroadcast = true
	}
	if m.User == "" {
		m.User = local.User
	}
	a.S.KeepPin(o.Channel, m) // pinned before the reply came (store/pins.go)
	if !a.confirmPending(o.Channel, m) {
		if got, ok := a.S.Find(o.Channel, m.TS); ok { // the echo already replaced it
			m = &got
		}
	}
	return a.message(o.Channel, m), nil
}

// neverResent are the answers after which Slack offers no Retry (sendMessage's
// showResend), and doesn't notify of the failure either: whoever wrote it is
// told where they wrote it.
var neverResent = map[string]bool{"6": true, "7": true, "8": true, "restricted_action_read_only_channel": true, "restricted_action_thread_only_channel": true,
	"restricted_action_non_threadable_channel": true, "ekm_access_denied": true, "message_limit_exceeded": true}

// canResend reports whether a send that failed with err may work another time.
func canResend(err error) bool { return !neverResent[ErrCode(err)] }

// CanResend is whether the viewer is told of a send that failed with err, which can be tried
// again ("send_failed"). One that can't is for who sent it to tell of.
func CanResend(err error) bool { return canResend(err) }

// confirmPending swaps a pending copy for the confirmed message. It reports
// false when there was nothing pending for its client_msg_id (already
// confirmed, or not ours).
func (a *App) confirmPending(ch string, m *slack.Message) bool {
	if m.ClientMsgID == "" {
		return false
	}
	a.mu.Lock()
	p, ok := a.pending[m.ClientMsgID]
	if !ok || p.confirmed || p.opts.Channel != ch || m.TS == "" {
		a.mu.Unlock()
		return false
	}
	p.confirmed, p.failed, p.realTS = true, false, m.TS
	if p.done != nil {
		close(p.done)
	}
	cid := m.ClientMsgID
	a.retireLocal(p.ts, m.TS)
	release, gone := p.release, append(p.gone, a.saidLocked(p.opts, p.at)...)
	a.mu.Unlock()
	if p.files {
		log.Printf("upload: share %s confirmed", cid[:min(8, len(cid))])
		// the echo may carry stubs of files the placeholder already has
		// processed (Slack draws them from its file store)
		if old, ok := a.S.Find(ch, p.ts); ok {
			keepFiles(m, &old)
		}
	}
	if release != nil {
		defer release()
	}
	time.AfterFunc(2*time.Minute, func() {
		a.mu.Lock()
		delete(a.pending, cid)
		a.mu.Unlock()
	})
	a.S.Remove(ch, p.ts)
	a.putSent(ch, *m)
	v := a.message(ch, m)
	a.emit(Event{Type: "sent", Channel: ch, TS: m.TS, ThreadTS: m.ThreadTS, ReplacesTS: p.ts, ClientMsgID: cid,
		UserID: m.User, Msg: &v, Reply: !isTopLevel(m), ConvKind: a.kindOf(ch)})
	for _, f := range gone {
		f()
	}
	return true
}

// sendPlace is a message's place in the line of its conversation or thread: one goes at a
// time, in the order they are in the list, also when one waits to be tried again.
type sendPlace struct {
	a      *App
	key    string
	before <-chan struct{} // closed when the one before is done with; nil for the first
	mine   chan struct{}
}

// sendPlaceLocked is the next place of the line. a.mu is held.
func (a *App) sendPlaceLocked(ch, threadTS string) *sendPlace {
	key := ch + "\x00" + threadTS
	p := &sendPlace{a: a, key: key, before: a.sendLast[key], mine: make(chan struct{})}
	if a.sendLast == nil {
		a.sendLast = map[string]chan struct{}{}
	}
	a.sendLast[key] = p.mine
	return p
}

// wait is for the place's turn to come; leave follows. With an error the place is left.
func (p *sendPlace) wait(ctx context.Context, done <-chan struct{}) error {
	if p.before == nil {
		return nil
	}
	var err error
	select {
	case <-p.before:
		return nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-done:
		err = context.Canceled
	}
	go func() { // the one after waits for the one before
		<-p.before
		p.leave()
	}()
	return err
}

func (p *sendPlace) leave() {
	p.a.mu.Lock()
	if p.a.sendLast[p.key] == p.mine {
		delete(p.a.sendLast, p.key)
	}
	p.a.mu.Unlock()
	close(p.mine)
}

// postWithRateLimitRetry sends chat.postMessage, automatically queuing and
// retrying on Slack 429 / ratelimited responses and transient 5xx/network
// errors (respecting Retry-After and ctx cancellation) with the same
// ClientMsgID so Slack deduplicates.
func (a *App) postWithRateLimitRetry(ctx context.Context, p *pendingSend, opts slack.PostOpts) (*slack.Message, error) {
	done := p.done
	if err := p.place.wait(ctx, done); err != nil {
		return nil, err
	}
	defer p.place.leave()
	const maxRetries = 5
	for attempt := 0; ; attempt++ {
		select {
		case <-done:
			return nil, context.Canceled
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		m, err := a.C.Post(ctx, opts)
		if err == nil {
			if m.TS == "" {
				return nil, errors.New("core: chat.postMessage returned no timestamp")
			}
			return m, nil
		}
		if ctx.Err() != nil || errors.Is(err, slack.ErrSignedOut) {
			return nil, err
		}
		var wait time.Duration
		var he *slack.HTTPError
		var se *slack.Error
		retryable := false
		if errors.As(err, &he) {
			if he.RetryAfter > 0 {
				wait = time.Duration(he.RetryAfter) * time.Second
			}
			retryable = he.Status == 429 || he.Status >= 500
		} else if errors.As(err, &se) {
			retryable = se.Code == "ratelimited" || se.Code == "internal_error" || se.Code == "service_unavailable"
		} else {
			// Transport / network error (EOF, connection reset, DNS, timeout)
			retryable = true
		}
		if errors.Is(err, slack.RateLimited) {
			retryable = true
		}
		if !retryable || attempt >= maxRetries {
			return nil, err
		}
		if wait <= 0 {
			wait = time.Duration(attempt+1) * 1500 * time.Millisecond
		}
		if wait > slack.MaxRetryAfter {
			return nil, err // leave longer waits to an explicit retry
		}
		log.Printf("core: Send %s transient error (%v, attempt %d/%d), retrying in %s", opts.Channel, err, attempt+1, maxRetries, wait)
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-done:
			t.Stop()
			return nil, context.Canceled
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		}
	}
}

// Resend retries a failed send (same client_msg_id, so Slack de-duplicates).
func (a *App) Resend(ctx context.Context, ch, clientMsgID string) (Message, error) {
	a.mu.Lock()
	p, ok := a.pending[clientMsgID]
	if !ok || p.opts.Channel != ch || !p.failed || p.confirmed || p.files {
		a.mu.Unlock()
		return Message{}, errors.New("core: no failed message to resend")
	}
	p.failed = false // claim this resend atomically so concurrent Resend calls can't race
	again := &pendingSend{opts: p.opts, at: p.at, back: p.back, gone: p.gone, written: p.written}
	a.mu.Unlock()
	a.DiscardPending(ch, clientMsgID)
	return a.sendAs(slack.NoBackoff(ctx), again, clientMsgID) // a user retry: skip the backoff window
}

// DiscardPending drops a pending or failed local message (emits "delete").
func (a *App) DiscardPending(ch, clientMsgID string) {
	a.mu.Lock()
	p, ok := a.pending[clientMsgID]
	if !ok || p.confirmed || p.opts.Channel != ch {
		a.mu.Unlock()
		return
	}
	delete(a.pending, clientMsgID)
	if p.done != nil {
		close(p.done)
	}
	a.mu.Unlock()
	if p.release != nil {
		defer p.release()
	}
	a.S.Remove(ch, p.ts)
	a.emit(Event{Type: "delete", Channel: ch, TS: p.ts, ThreadTS: p.opts.ThreadTS, ClientMsgID: clientMsgID})
}

// QueuedSend is a message that was sent here and that nobody said arrived.
type QueuedSend struct {
	SendOpts
	At     time.Time // when it was first sent
	Failed bool      // it is in the list with its Retry
	Back   bool      // it was put in the field again, where it may be still, or a part of what is there
	// Written is what the field got then: the message with its names and marks as they were typed.
	Written json.RawMessage
}

// Queued are the messages that were sent here and didn't arrive, as far as is known,
// oldest first: one goes at a time in a conversation, and the others wait for it.
func (a *App) Queued() []QueuedSend {
	a.settleFailed()
	a.mu.Lock()
	defer a.mu.Unlock()
	type sent struct {
		ts string
		q  QueuedSend
	}
	var all []sent
	for cid, p := range a.pending {
		if !p.confirmed && !p.over {
			q := QueuedSend{SendOpts: p.opts, At: p.at, Failed: p.failed, Back: p.back, Written: p.written}
			q.ClientMsgID = cid
			all = append(all, sent{p.ts, q})
		}
	}
	slices.SortFunc(all, func(x, y sent) int {
		if store.TSLess(x.ts, y.ts) {
			return -1
		}
		return 1
	})
	out := make([]QueuedSend, len(all))
	for i, s := range all {
		out[i] = s.q
	}
	return out
}

// settleFailed confirms the messages that failed and are here all the same: their answer was
// lost, and they came in a page that was read, not as news.
func (a *App) settleFailed() {
	var failed [][2]string
	a.mu.Lock()
	for cid, p := range a.pending {
		if p.failed && !p.confirmed {
			failed = append(failed, [2]string{p.opts.Channel, cid})
		}
	}
	a.mu.Unlock()
	for _, f := range failed {
		if got, ok := a.S.FindSent(f[0], f[1]); ok {
			a.confirmPending(f[0], &got)
		}
	}
}

// PutBack says that a message that failed is in the field again, as it was written there.
// gone is called if it arrives after all, sent again from the list. What becomes of the field
// from then on isn't told: it may be emptied, written over, or sent and refused once more.
// The message goes on being one that didn't arrive until what it says arrives in another, so
// whoever keeps the messages compares it with the field's draft (slack.Within).
func (a *App) PutBack(clientMsgID string, written json.RawMessage, gone func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p, ok := a.pending[clientMsgID]; ok && !p.confirmed {
		p.back, p.written = true, written
		if gone != nil {
			p.gone = append(p.gone, gone)
		}
	}
}

// WasPutBack is the message of a conversation or thread that failed, was put in the field
// and says what the field has, and its attachments: "" for none.
func (a *App) WasPutBack(ch, threadTS, said string) (clientMsgID string, attachments json.RawMessage) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var last string
	for cid, p := range a.pending {
		if p.back && !p.confirmed && !p.over && p.opts.Channel == ch && p.opts.ThreadTS == threadTS && !store.TSLess(p.ts, last) &&
			said != "" && (slack.Said(p.opts.Text, p.opts.Blocks) == said || slack.Said("", p.written) == said) {
			clientMsgID, attachments, last = cid, p.opts.Attachments, p.ts
		}
	}
	return clientMsgID, attachments
}

// saidLocked notes that o, first sent at, was taken: what it says needn't be kept of the
// messages that failed before it and were put in the field it came from. gone are to be
// called for those that say the same: a field may have them still. a.mu is held.
func (a *App) saidLocked(o SendOpts, at time.Time) (gone []func()) {
	said := slack.Said(o.Text, o.Blocks)
	for _, p := range a.pending {
		if !p.failed || !p.back || p.over || p.opts.Channel != o.Channel || p.opts.ThreadTS != o.ThreadTS {
			continue
		}
		words := slack.Said(p.opts.Text, p.opts.Blocks)
		same := words == said && answers(p.opts) == answers(o) && slack.Unnamed(p.opts.Attachments) == slack.Unnamed(o.Attachments) && (words != "" || len(o.Attachments) > 0)
		if same || slack.Within(words, said) && !p.at.After(at) {
			if same {
				gone = append(gone, p.gone...)
			}
			p.over, p.gone = true, nil
		}
	}
	return gone
}

// answers is the message that o answers with a quote.
func answers(o SendOpts) string {
	ts, _ := slack.CutQuote(o.Blocks)
	return ts
}

// pendingState reports whether a cached message is a local pending/failed copy.
func (a *App) pendingState(m *slack.Message) (pending, failed bool) {
	if m.ClientMsgID == "" {
		return false, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if p, ok := a.pending[m.ClientMsgID]; ok && p.ts == m.TS && !p.confirmed {
		return !p.failed, p.failed
	}
	return false, false
}

// maxRetired bounds the remembered local ts of confirmed sends.
const maxRetired = 512

// retireLocal remembers that local ts was replaced by real (caller holds a.mu).
func (a *App) retireLocal(local, real string) {
	if a.retired == nil {
		a.retired = map[string]string{}
	}
	if _, ok := a.retired[local]; !ok {
		a.retiredQ = append(a.retiredQ, local)
	}
	a.retired[local] = real
	for len(a.retiredQ) > maxRetired {
		delete(a.retired, a.retiredQ[0])
		a.retiredQ = a.retiredQ[1:]
	}
}

// LocalTS reports whether ts is (or was) the local ts of an optimistic
// send, and the real ts it became once Slack confirmed it (""
// while pending or failed). Copies of the pending message that outlive
// the swap (a plugin's cached messages bucket, a view's snapshot) must be
// dropped, not shown next to the confirmed message.
func (a *App) LocalTS(ts string) (real string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r, done := a.retired[ts]; done {
		return r, true
	}
	for _, p := range a.pending {
		if p.ts == ts {
			return p.realTS, true
		}
	}
	return "", false
}

// isLocalTS reports whether ts belongs to an unconfirmed local message.
func (a *App) isLocalTS(ts string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.pending {
		if p.ts == ts && !p.confirmed {
			return true
		}
	}
	return false
}

// wasConfirmed reports whether m is the (late) echo of an already confirmed send.
func (a *App) wasConfirmed(m *slack.Message) bool {
	if m.ClientMsgID == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.pending[m.ClientMsgID]
	return ok && p.confirmed && p.realTS == m.TS
}

// ClientMsgIDs lists the client_msg_ids of the messages core holds for ch
// (timeline and cached threads), for de-duplicating copies of them.
func (a *App) ClientMsgIDs(ch string) map[string]bool {
	return a.S.ClientMsgIDs(ch)
}

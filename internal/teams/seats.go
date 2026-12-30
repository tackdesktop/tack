package teams

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// Camera and screen between several people. Teams' mixer has one line for
// each camera it sends us: a seat. We ask it whose camera comes on which, by
// the numbers the roster gives the streams, and only for the ones shown. What
// the viewer sends is told in a request of its own, with no new description.

// mixerSeats is how many cameras a call shows at once, as on Teams web.
const mixerSeats = 9

// seat is a line of the mixer's and what was asked to come on it.
type seat struct {
	mid    string
	stream int // the line's number at the mixer
	screen bool

	who    string // MRI, "" nobody
	source uint32
	small  bool
	owed   int       // times left to ask for it at the call's new address
	owedAt time.Time // when it was last
}

// refusal is a stream the mixer wouldn't send, how many times and when last.
type refusal struct {
	times int
	at    time.Time
}

func (r refusal) waits(now time.Time) bool {
	return r.times > seatRetries || r.times > 0 && now.Sub(r.at) < seatRetry
}

const (
	seatRetry   = 5 * time.Second
	seatRetries = 3
)

// picture is what someone in the call shows: the numbers of their streams.
type picture struct{ camera, screen uint32 }

// seatsOf are the seats of our shape in the mixer's answer.
func seatsOf(answer string, shape callShape) (seats []*seat) {
	media := readSDP(answer).media
	for i, l := range shape {
		if !l.mixer || i >= len(media) || media[i].port() == "0" || !l.seat && l.label != labelScreen {
			continue
		}
		v := media[i].all("x-source-streamid")
		if len(v) == 0 {
			continue
		}
		if n, err := strconv.Atoi(v[0]); err == nil {
			seats = append(seats, &seat{mid: l.mid, stream: n, screen: !l.seat})
		}
	}
	return seats
}

// want is one stream to show.
type want struct {
	who    string
	source uint32
	screen bool
}

// wanted are the streams to show, the ones who spoke last first when there
// are more cameras than seats.
func wanted(pics map[string]picture, seats int, spoke func(mri string) time.Time) (w []want) {
	screen := want{}
	for who, p := range pics {
		if p.camera != 0 {
			w = append(w, want{who: who, source: p.camera})
		}
		if p.screen != 0 && (screen.who == "" || who < screen.who) {
			screen = want{who, p.screen, true}
		}
	}
	slices.SortFunc(w, func(a, b want) int { return cmp.Compare(a.who, b.who) })
	if len(w) > seats {
		slices.SortStableFunc(w, func(a, b want) int { return spoke(b.who).Compare(spoke(a.who)) })
		w = w[:seats]
	}
	if screen.who != "" {
		w = append(w, screen)
	}
	return w
}

// change is one request to the mixer: who comes on a seat, "" for nobody.
type change struct {
	*seat
	who    string
	source uint32
	small  bool
}

// plan is what to ask for so that seats show w. Whoever is on a seat stays on
// it, so nobody's picture jumps.
func plan(seats []*seat, w []want, refused map[want]refusal, now time.Time) (out []change) {
	small := len(w) > 3
	taken := map[want]bool{}
	free := map[bool][]*seat{}
	for _, s := range seats {
		held := want{s.who, s.source, s.screen}
		if s.who != "" && slices.Contains(w, held) && !taken[held] {
			taken[held] = true
			if s.small != small && !s.screen {
				out = append(out, change{s, s.who, s.source, small})
			}
			continue
		}
		free[s.screen] = append(free[s.screen], s)
	}
	for _, x := range w {
		f := free[x.screen]
		if taken[x] || len(f) == 0 || refused[x].waits(now) {
			continue
		}
		free[x.screen] = f[1:]
		out = append(out, change{f[0], x.who, x.source, small && !x.screen})
	}
	for _, f := range free {
		for _, s := range f {
			if s.who != "" {
				out = append(out, change{seat: s})
			}
		}
	}
	return out
}

func (c change) body(seq int) obj {
	source, fs, fps, mbps := int64(-1), 3600, 3000, 108000
	if c.who != "" {
		source = int64(c.source)
	}
	switch {
	case c.screen:
		fs, fps, mbps = 8160, 1500, 135000
	case c.small:
		fs, mbps = 920, 27600
	}
	raw, _ := json.Marshal(obj{"controlVideoStreaming": obj{"sequenceNumber": seq, "controlInfo": obj{"sourceId": source, "streamMsid": c.stream,
		"fmtParams": []obj{{"max-fs": fs, "max-mbps": mbps, "max-fps": fps, "profile-level-id": "64001f"}}}}})
	return obj{"applyChannelParameters": obj{"multiChannelParameter": obj{"mids": []string{c.mid}, "mediaParameter": string(raw)}}}
}

// seated takes the mixer's answer to our lines.
func (l *line) seated(answer string) {
	l.mu.Lock()
	l.seats, l.refused = seatsOf(answer, l.shape), map[want]refusal{}
	n := len(l.seats)
	l.mu.Unlock()
	if n > 0 {
		l.logf("%d lugares para vídeo", n)
	}
	l.look()
}

// look has the seats gone over again.
func (l *line) look() {
	select {
	case l.looks <- struct{}{}:
	default:
	}
}

// watchSeats keeps the seats showing who has a camera or a screen on, until
// ctx ends.
func (l *line) watchSeats(ctx context.Context, leg *huddle.Leg) {
	seq := 0
	for {
		later := l.reseat(ctx, leg, &seq)
		var again <-chan time.Time
		if later > 0 {
			again = time.After(later)
		}
		select {
		case <-ctx.Done():
			return
		case <-l.looks:
		case <-again:
		}
	}
}

// reseat asks for what is missing, and says how long until it is worth
// looking again without news: 0 for no need.
func (l *line) reseat(ctx context.Context, leg *huddle.Leg, seq *int) (later time.Duration) {
	target := l.link("applyChannelParameters")
	l.mu.Lock()
	cameras, showing := 0, 0
	for _, s := range l.seats {
		if !s.screen {
			cameras++
		}
	}
	for _, p := range l.pics {
		if p.camera != 0 {
			showing++
		}
	}
	names := map[string]string{}
	for mri := range l.pics {
		names[mri] = l.b.userID(mri)
	}
	seats, changes := l.seats, []change(nil)
	if target != "" && cameras > 0 {
		spoke := leg.Spoke()
		changes = plan(l.seats, wanted(l.pics, cameras, func(mri string) time.Time { return spoke[names[mri]] }), l.refused, time.Now())
		if l.askedAt != "" && l.askedAt != target { // another server: what was asked of the one before goes on there only if it is asked for again
			for _, s := range l.seats {
				if s.owed, s.owedAt = 0, (time.Time{}); s.who != "" {
					s.owed = 4
				}
			}
		}
		l.askedAt = target
		for _, s := range l.seats {
			switch wait := seatRetry - time.Since(s.owedAt); {
			case s.owed == 0 || slices.ContainsFunc(changes, func(c change) bool { return c.seat == s }):
			case wait > 0: // whatever else changes meanwhile
				later = wait
			default:
				changes = append(changes, change{s, s.who, s.source, s.small})
			}
		}
	}
	l.mu.Unlock()
	if target == "" && showing > 0 && len(seats) > 0 {
		l.logf("vídeo: o Teams não disse onde pedir as câmeras")
		return 0
	}
	if showing > cameras && cameras > 0 {
		later = 3 * time.Second // who speaks takes a seat
	}
	for _, c := range changes {
		same := c.seat.who == c.who && c.seat.source == c.source
		if !same {
			leg.Show(c.mid, "")
		}
		*seq++
		err := l.post(ctx, "pedido de vídeo", "POST", target, c.body(*seq), nil)
		if ctx.Err() != nil {
			return 0
		}
		l.mu.Lock()
		current := slices.Contains(l.seats, c.seat)
		switch {
		case err == nil:
			c.seat.who, c.seat.source, c.seat.small, c.seat.owed = c.who, c.source, c.small, 0
		case same: // it goes on as it was
			if c.seat.small = c.small; c.seat.owed > 0 {
				c.seat.owed, c.seat.owedAt = c.seat.owed-1, time.Now()
				later = seatRetry
			}
		default:
			c.seat.who, c.seat.source, c.seat.owed = "", 0, 0
			if c.who != "" {
				w := want{c.who, c.source, c.screen}
				l.refused[w] = refusal{l.refused[w].times + 1, time.Now()}
				later = seatRetry
			}
		}
		l.mu.Unlock()
		if err == nil && !same && current && c.who != "" {
			leg.Show(c.mid, names[c.who])
		}
	}
	return later
}

// tellMixer says what the viewer sends now. All of it on the first time: the
// lines are open from the start, and the others would wait for a picture.
func (l *line) tellMixer(ctx context.Context, leg *huddle.Leg) error {
	camera, screen := leg.Sends()
	m := l.shape.mids()
	if m.Camera == "" || m.Screen == "" || camera && l.shape.refused(l.theirs, m.Camera) || screen && l.shape.refused(l.theirs, m.Screen) {
		return errVideoRefused()
	}
	if l.shape.refused(l.theirs, m.Camera) {
		return nil // nothing to tell
	}
	l.mu.Lock()
	first, camWas, screenWas := !l.told.once, l.told.camera, l.told.screen
	l.mu.Unlock()
	target := l.link("updateMediaDescriptions")
	tell := func(d obj) error {
		l.mu.Lock()
		l.told.request++
		n := l.told.request + 1 // the call's own first request is 1
		l.mu.Unlock()
		return l.post(ctx, "aviso de vídeo", "POST", target, obj{"UpdateMediaDescriptions": obj{"mediaDescriptions": obj{"descriptions": []obj{d}, "requestId": n}}}, nil)
	}
	if first || camera != camWas {
		d := obj{"mid": m.Camera, "direction": "recvonly"}
		if camera {
			d = obj{"mid": m.Camera, "direction": "sendrecv", "label": labelCamera}
		}
		if err := tell(d); err != nil {
			return err
		}
		l.mu.Lock()
		l.told.once, l.told.camera = true, camera
		l.mu.Unlock()
	}
	if screen != screenWas {
		d := obj{"mid": m.Screen, "direction": "recvonly"}
		if screen { // in the place of whoever shows theirs
			d = obj{"mid": m.Screen, "direction": "sendonly", "label": labelScreen, "replacementContext": obj{"scope": "all"}}
		}
		if err := tell(d); err != nil {
			return err
		}
		l.mu.Lock()
		l.told.screen, l.told.over = screen, nil
		if screen {
			l.told.over = l.screens()
		}
		l.mu.Unlock()
	}
	return nil
}

// screens are the people whose screen is on. mu is held.
func (l *line) screens() map[string]uint32 {
	on := map[string]uint32{}
	for who, p := range l.pics {
		if p.screen != 0 {
			on[who] = p.screen
		}
	}
	return on
}

// overtaken reports whether someone started to show their screen after the
// viewer did: theirs takes the turn. The one the viewer took it from may
// still be in the roster for a moment.
func (l *line) overtaken() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.told.screen {
		return false
	}
	on := l.screens()
	for who, source := range l.told.over {
		if on[who] != source {
			delete(l.told.over, who)
		}
	}
	for who := range on {
		if _, before := l.told.over[who]; !before {
			return true
		}
	}
	return false
}

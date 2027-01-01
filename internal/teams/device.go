package teams

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"
)

// Teams shows somebody as available when a device of theirs says that they are there. This one
// is known by its socket's id: it is registered once the socket is up, and tells every two
// minutes whether somebody uses the computer. The socket tells that too, which means nothing for
// a device that isn't registered: the viewer was away to everybody with only Tack open.

const (
	deviceTells = 110 * time.Second // what calls tellDevice comes every two minutes
	deviceGone  = time.Minute       // without its socket, Teams forgets it
	deviceRests = time.Hour         // after a refusal
)

// device is what Teams was told of this one.
type device struct {
	turn    sync.Mutex // one telling at a time; and for the rest
	id      string     // as registered; "" when it isn't
	calling bool
	on      bool // somebody is there
	told    time.Time
	rest    time.Time // until when it isn't tried
}

// tellDevice has Teams know whether the viewer is here, and in a huddle.
func (b *Bridge) tellDevice() {
	l := b.live
	d := &l.device
	d.turn.Lock()
	defer d.turn.Unlock()
	l.mu.Lock()
	id, up := l.endpoint, l.up
	if l.forgot {
		l.forgot, d.id = false, ""
	}
	l.mu.Unlock()
	now := time.Now()
	if id == "" || !up || !b.remote.write || now.Before(d.rest) {
		return
	}
	ctx, cancel := b.writing()
	defer cancel()
	calling := b.lines.talking()
	on := b.present() || calling // somebody who only listens is there
	for range 2 {
		if d.id != id || d.calling != calling {
			if d.id != id && !on && !calling {
				return // it can only be registered as available, and nobody is here
			}
			if err := b.remote.registerDevice(ctx, id, calling); err != nil {
				d.failed(err, now)
				return
			}
			d.id, d.calling, d.on, d.told = id, calling, true, now
		}
		if d.on == on && now.Sub(d.told) < deviceTells {
			return
		}
		err := b.remote.tellActive(ctx, id, on)
		if err == nil {
			d.on, d.told = on, now
			return
		}
		if d.id = ""; !isStatus(err, http.StatusNotFound) { // else it was forgotten there
			d.failed(err, now)
			return
		}
	}
}

// failed is Teams not taking it: after a refusal it isn't asked again for a while.
func (d *device) failed(err error, now time.Time) {
	log.Printf("teams: este aparelho: %v", err)
	if isStatus(err, 400) || isStatus(err, 403) || isStatus(err, 404) {
		d.rest = now.Add(deviceRests)
	}
}

// leaveDevice takes this device out of Teams, as the app closes.
func (b *Bridge) leaveDevice(ctx context.Context) {
	d := &b.live.device
	if !d.turn.TryLock() {
		return
	}
	defer d.turn.Unlock()
	if d.id == "" || b.remote == nil {
		return
	}
	id := d.id
	d.id = ""
	_ = b.remote.ask(ctx, request{what: "este aparelho", method: "DELETE", aud: audUPS, url: b.remote.ups + "/v1/me/endpoints/" + id, headers: deviceHeaders(id)}, nil)
}

func deviceHeaders(id string) obj {
	h := upsHeaders()
	h["x-ms-endpoint-id"] = id
	return h
}

func (r *Remote) registerDevice(ctx context.Context, id string, calling bool) error {
	body := obj{"id": id, "availability": "Available", "activity": "Available", "activityReporting": "Transport", "deviceType": "Web"}
	if calling {
		body["availability"], body["activity"] = "Busy", "InACall"
	}
	return r.ask(ctx, request{what: "este aparelho", method: "PUT", aud: audUPS, url: r.ups + "/v1/me/endpoints/", body: body, headers: deviceHeaders(id)}, nil)
}

func (r *Remote) tellActive(ctx context.Context, id string, on bool) error {
	return r.ask(ctx, request{what: "este aparelho", method: "POST", aud: audUPS, url: r.ups + "/v1/me/reportmyactivity/", body: obj{"endpointId": id, "isActive": on}, headers: deviceHeaders(id)}, nil)
}

// talking is whether a call went through and goes on, a test one aside.
func (s *lines) talking() bool {
	s.mu.Lock()
	all := make([]*line, 0, len(s.on))
	for _, l := range s.on {
		all = append(all, l)
	}
	s.mu.Unlock()
	for _, l := range all {
		l.mu.Lock()
		yes := l.up && !l.over && !l.echo
		l.mu.Unlock()
		if yes {
			return true
		}
	}
	return false
}

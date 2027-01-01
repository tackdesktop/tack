package teams

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// With only Tack open the viewer is available in Teams while somebody uses the computer, away
// when nobody does, and in a call in a huddle.
func TestThisDevice(t *testing.T) {
	const first, second = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	b, p, _ := serveRemoteAs(t, true)
	p.set("PUT /v1/me/endpoints/", "null")
	p.set("POST /v1/me/reportmyactivity/", "null")
	p.set("DELETE /v1/me/endpoints/", "null")
	l := b.live
	here := func(yes bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.touched = time.Now(); !yes {
			l.touched = l.touched.Add(-idleAfter)
		}
	}
	later := func(d time.Duration) { // since Teams was last told
		l.device.turn.Lock()
		defer l.device.turn.Unlock()
		l.device.told, l.device.rest = l.device.told.Add(-d), l.device.rest.Add(-d)
	}
	up := func(id string) {
		b.pushed(`{"channel":"endpoint","endpointId":"` + id + `","trouterUri":"https://x.trouter.teams.microsoft.com/v4/f/y/unifiedPresenceService"}`)
		b.pushed(`{"channel":"status","kind":"connected"}`)
	}
	down := func(ago time.Duration) {
		b.pushed(`{"channel":"status","kind":"disconnected"}`)
		l.mu.Lock()
		l.fell = l.fell.Add(-ago)
		l.mu.Unlock()
	}
	// puts and posts since the last look
	var puts, posts int
	since := func(wantPuts, wantPosts int, last string, when string) {
		t.Helper()
		b.tellDevice() // there is nothing more to tell
		n, m := p.count("/v1/me/endpoints/"), p.count("/v1/me/reportmyactivity/")
		if n-puts != wantPuts || m-posts != wantPosts {
			t.Errorf("%s: registered %d times and told %d, want %d and %d", when, n-puts, m-posts, wantPuts, wantPosts)
		}
		puts, posts = n, m
		method, part := "PUT", "/endpoints/"
		if wantPosts > 0 {
			method, part = "POST", "/reportmyactivity/"
		}
		if got := p.lastOf(method, part); last != "" && !strings.Contains(got, last) {
			t.Errorf("%s: said %s", when, got)
		}
	}
	registered := func(id string) {
		t.Helper()
		eventually(t, "it isn't registered", func() bool {
			l.device.turn.Lock()
			defer l.device.turn.Unlock()
			return l.device.id == id
		})
	}

	b.tellDevice()
	since(0, 0, "", "without a socket")
	up(first)
	registered(first)
	since(1, 0, `"availability":"Available"`, "the socket is up")
	if got := p.lastOf("PUT", "/endpoints/"); !strings.Contains(got, first) || !strings.Contains(got, `"activityReporting":"Transport"`) {
		t.Errorf("registered as %s", got)
	}
	later(2 * time.Minute)
	since(0, 1, `"isActive":true`, "two minutes later")
	here(false)
	since(0, 1, `"isActive":false`, "nobody is there")
	here(true)
	since(0, 1, `"isActive":true`, "back")

	told := func(on string) func() bool {
		return func() bool { return strings.Contains(p.lastOf("POST", "/reportmyactivity/"), `"isActive":`+on) }
	}
	b.Here(time.Second, true)
	eventually(t, "the screen is locked, and the viewer is there", told("false"))
	since(0, 1, "", "a locked screen")
	b.Here(time.Second, true)
	b.Here(time.Minute, false)
	since(0, 0, "", "still locked, and then nobody")
	b.Here(time.Second, false) // with another workspace in front nothing else says it
	eventually(t, "somebody uses the computer, and isn't there", told("true"))
	since(0, 1, "", "back at the computer")

	call := b.newLine("D1")
	call.id = "one"
	call.up = true
	b.lines.mu.Lock()
	b.lines.on["one"] = call
	b.lines.mu.Unlock()
	since(1, 0, `"activity":"InACall"`, "in a huddle")
	b.Here(time.Hour, true)
	since(0, 0, "", "only listening to it, with the screen locked")
	later(2 * time.Minute)
	since(0, 1, `"isActive":true`, "and two minutes later")
	here(true)
	shows := func(yes bool) { call.mu.Lock(); call.shows = yes; call.mu.Unlock() }
	shows(true)
	since(1, 0, `"activity":"Presenting"`, "showing the screen")
	if got := p.lastOf("PUT", "/endpoints/"); !strings.Contains(got, `"availability":"DoNotDisturb"`) {
		t.Errorf("registered as %s", got)
	}
	shows(false)
	since(1, 0, `"activity":"InACall"`, "and not any more")
	call.close()
	eventually(t, "the huddle is over, and Teams isn't told", func() bool { return strings.Contains(p.lastOf("PUT", "/endpoints/"), `"activity":"Available"`) })
	since(1, 0, "", "after the huddle")
	test := b.newLine("D1")
	test.id, test.up, test.echo = "two", true, true
	b.lines.mu.Lock()
	b.lines.on["two"] = test
	b.lines.mu.Unlock()
	since(0, 0, "", "in a test call")
	test.close()

	down(time.Second)
	up(first)
	since(0, 0, "", "the socket was down for a second")
	down(2 * time.Minute)
	up(first)
	registered(first)
	since(1, 0, "", "and for two minutes")
	here(false)
	since(0, 1, `"isActive":false`, "nobody again")
	down(time.Second)
	up(second)
	since(0, 0, "", "another socket, with nobody there")
	here(true)
	since(1, 0, second, "and then somebody")

	// Teams forgot it
	answers := map[string]int{"/reportmyactivity/": http.StatusNotFound}
	p.mu.Lock()
	p.hook = func(_, u, _ string, _ bool) (int, string) {
		for part, status := range answers {
			if strings.Contains(u, part) {
				return status, "null"
			}
		}
		return 0, ""
	}
	p.mu.Unlock()
	later(2 * time.Minute)
	since(1, 1, "", "it was forgotten")
	p.mu.Lock()
	answers = map[string]int{"/endpoints/": http.StatusForbidden, "/reportmyactivity/": http.StatusNotFound}
	p.mu.Unlock()
	later(2 * time.Minute)
	since(1, 1, "", "refused")
	later(50 * time.Minute)
	since(0, 0, "", "not long after it")
	p.mu.Lock()
	answers = nil
	p.mu.Unlock()
	later(20 * time.Minute)
	since(1, 0, "", "an hour later")

	b.leaveDevice(context.Background())
	if p.count("/v1/me/endpoints/"+second) != 1 {
		t.Error("closed, this device stays in Teams")
	}
}

// A read-only app doesn't make the viewer look available.
func TestThisDeviceReadOnly(t *testing.T) {
	b, p, _ := serveRemote(t)
	b.pushed(`{"channel":"endpoint","endpointId":"00000000-0000-4000-8000-000000000001","trouterUri":"https://x.trouter.teams.microsoft.com/v4/f/y/unifiedPresenceService"}`)
	b.pushed(`{"channel":"status","kind":"connected"}`)
	b.tellDevice()
	if p.count("/v1/me/endpoints/")+p.count("/reportmyactivity/") != 0 {
		t.Error("it registers itself")
	}
}

package teams

import (
	"fmt"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

func TestTheirTime(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	says := func(name, start, end string) {
		p.set("POST graph.microsoft.com/v1.0/me/calendar/getSchedule", fmt.Sprintf(`{"value":[{"scheduleId":"ana@contoso.example","scheduleItems":[],
			"workingHours":{"daysOfWeek":["monday","tuesday","wednesday","thursday","friday"],"startTime":%q,"endTime":%q,"timeZone":{"name":%q}}}]}`, start, end, name))
	}
	ana := b.userID("8:orgid:ana")
	shown := func() (string, int) {
		u := call("users.info", "user", ana)["user"].(map[string]any)
		tz, _ := u["tz"].(string)
		off, _ := u["tz_offset"].(float64)
		return tz, int(off)
	}
	asked := func() int { return p.count("getSchedule") }
	forget := func() { // as after the wait
		z, _ := b.zoneOf("8:orgid:ana")
		b.zones.Store("8:orgid:ana", zone{name: z.name})
	}
	if tz, off := shown(); tz != "" || off != 0 {
		t.Errorf("before anybody said: %q %d", tz, off)
	}
	says("India Standard Time", "08:00:00.0000000", "17:00:00.0000000")
	b.LookAt(ana)
	eventually(t, "her zone isn't told", func() bool { tz, off := shown(); return tz == "Asia/Calcutta" && off == 19800 })
	n := asked()
	if b.LookAt(ana); n != 1 || asked() != n {
		t.Errorf("asked %d times", asked())
	}
	forget()
	says("Customized Time Zone", "08:00:00.0000000", "17:00:00.0000000") // which one it is isn't known
	b.LookAt(ana)
	eventually(t, "the old zone stays", func() bool { tz, off := shown(); return tz == "" && off == 0 })
	forget()
	p.set("POST graph.microsoft.com/v1.0/me/calendar/getSchedule", `{"value":[{"scheduleId":"ana@contoso.example","error":{"message":"no mailbox"}}]}`)
	b.LookAt(ana)
	eventually(t, "nothing was asked", func() bool { return asked() == 3 })
	if z, _ := b.zoneOf("8:orgid:ana"); time.Since(z.asked) > time.Minute {
		t.Error("a refusal is asked for again at once")
	}
	for _, other := range []string{b.userID(b.tenant.Self), "U0NOBODY"} {
		b.LookAt(other)
	}
	time.Sleep(50 * time.Millisecond)
	if asked() != 3 {
		t.Error("the viewer's own calendar was asked for, or nobody's")
	}
	z, _ := b.zoneOf("8:orgid:ana")
	for _, c := range []struct {
		name string
		ago  time.Duration
		more int
	}{{"", 50 * time.Minute, 0}, {"", 70 * time.Minute, 1}, {"Asia/Tokyo", 11 * time.Hour, 0}, {"Asia/Tokyo", 13 * time.Hour, 1}} {
		n := asked()
		b.zones.Store("8:orgid:ana", zone{c.name, z.asked.Add(-c.ago)})
		b.LookAt(ana)
		time.Sleep(50 * time.Millisecond)
		if got := asked() - n; got != c.more {
			t.Errorf("%q, asked for %v ago: asked %d times more", c.name, c.ago, got)
		}
	}
	if name, off := b.theirClock(b.tenant.Self); name != localZone() {
		t.Errorf("the viewer's: %q %d", name, off)
	}
}

// Their clock comes, and how they are stays: busy, out of office, with what they say then.
func TestTheirTimeKeepsStatus(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	p.set("POST graph.microsoft.com/v1.0/me/calendar/getSchedule", `{"value":[{"scheduleId":"ana@contoso.example","scheduleItems":[],
		"workingHours":{"daysOfWeek":["monday"],"startTime":"09:00:00.0000000","endTime":"17:00:00.0000000","timeZone":{"name":"Tokyo Standard Time"}}}]}`)
	who := b.userID(ana)
	b.Session().World.SetPresence(who, "active", demo.StatusLine{Text: "Fora", Emoji: ":no_entry:", Until: time.Now().Add(time.Hour), Away: true, Reply: "volto logo"})
	shown := func() (u map[string]any) { return call("users.info", "user", who)["user"].(map[string]any) }
	was := shown()
	b.LookAt(who)
	eventually(t, "the clock isn't told", func() bool { return shown()["tz"] == "Asia/Tokyo" })
	is := shown()
	for _, k := range []string{"status_text", "status_emoji", "status_expiration", "status_text_canonical", "ooo_message"} {
		a, b := was["profile"].(map[string]any)[k], is["profile"].(map[string]any)[k]
		if a != b || a == nil || a == "" {
			t.Errorf("%s was %v, and is %v", k, a, b)
		}
	}
	if was["presence"] != is["presence"] {
		t.Errorf("they were %v, and are %v", was["presence"], is["presence"])
	}
}

// The conversation with somebody is opened.
func TestTheirTimeWhenOpened(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch, ok := b.directWith(b.userID(ana))
	if !ok {
		t.Fatal("no conversation with her")
	}
	call("conversations.history", "channel", ch)
	eventually(t, "her clock isn't asked for", func() bool { return p.count("getSchedule") == 1 })
}

// The question before telling a whole channel counts the zones known.
func TestZonesOfChannel(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	b.introduce([]string{ana, bia})
	ch, _ := b.directWith(b.userID(ana))
	count := func() any {
		return call("conversations.info", "channel", ch, "timezone_count", "true")["channel"].(map[string]any)["timezone_count"]
	}
	if n := count(); n != 1.0 {
		t.Errorf("%v zones, and only the viewer's is known", n)
	}
	b.zones.Store(ana, zone{"Asia/Tokyo", time.Now()})
	u, _ := b.person(b.userID(ana))
	b.Session().World.PutUser(b.user(u))
	if n := count(); n != 2.0 {
		t.Errorf("%v zones with hers", n)
	}
}

func TestZoneNamed(t *testing.T) {
	for _, c := range []struct {
		name string
		off  int
		want string
	}{{"Europe/Lisbon", 0, "Europe/Lisbon"}, {"", -3 * 3600, "America/Sao_Paulo"}, {"", 2 * 3600, "Etc/GMT-2"}, {"", -5 * 3600, "Etc/GMT+5"}, {"what", 0, "Etc/UTC"}, {"", 5*3600 + 1800, "Asia/Calcutta"}} {
		got := zoneNamed(c.name, c.off)
		if got != c.want {
			t.Errorf("%q %d: %q, want %q", c.name, c.off, got, c.want)
		}
		if l, err := time.LoadLocation(got); err != nil {
			t.Error(err)
		} else if _, off := time.Now().In(l).Zone(); c.name == "" && off != c.off {
			t.Errorf("%q is off %d, want %d", got, off, c.off)
		}
	}
}

func TestZoneOfCalendar(t *testing.T) {
	week := []string{"monday", "tuesday", "wednesday", "thursday", "friday"}
	for _, c := range []struct {
		name, start, mine, want string
		days                    []string
	}{
		{"E. South America Standard Time", "08:00:00.0000000", "America/Sao_Paulo", "America/Sao_Paulo", week},
		{"Pacific Standard Time", "08:00:00.0000000", "America/Sao_Paulo", "", week}, // nobody chose it
		{"Pacific Standard Time", "09:00:00.0000000", "America/Sao_Paulo", "America/Los_Angeles", week},
		{"Pacific Standard Time", "08:00:00.0000000", "America/Sao_Paulo", "America/Los_Angeles", week[:4]},
		{"Pacific Standard Time", "08:00:00.0000000", "America/Los_Angeles", "America/Los_Angeles", week},
		{"Pacific Standard Time", "08:00:00.0000000", "US/Pacific", "US/Pacific", week},
		{"Argentina Standard Time", "08:00:00.0000000", "America/Argentina/Buenos_Aires", "America/Argentina/Buenos_Aires", week},
		{"India Standard Time", "08:00:00.0000000", "Asia/Kolkata", "Asia/Kolkata", week},
		{"Europe/Lisbon", "08:00:00.0000000", "America/Sao_Paulo", "Europe/Lisbon", week},
		{"Customized Time Zone", "08:00:00.0000000", "America/Sao_Paulo", "", week},
		{"../etc", "08:00:00.0000000", "America/Sao_Paulo", "", week},
		{"", "", "America/Sao_Paulo", "", nil},
	} {
		var s whenBusy
		s.Hours.Days, s.Hours.Start, s.Hours.End, s.Hours.Zone.Name = c.days, c.start, "17:00:00.0000000", c.name
		if got := s.zone(c.mine); got != c.want {
			t.Errorf("%s from %s, seen from %s: %q, want %q", c.name, c.start, c.mine, got, c.want)
		}
	}
	for name, z := range windowsZones {
		if _, err := time.LoadLocation(z); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

package teams

import (
	"fmt"
	"testing"
	"time"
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
	if name, off := b.theirClock(b.tenant.Self); name != localZone() {
		t.Errorf("the viewer's: %q %d", name, off)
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

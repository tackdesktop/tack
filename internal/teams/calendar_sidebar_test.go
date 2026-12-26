package teams

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/store"
)

// The calendar is in the sidebar, and typing its name finds it.
func TestCalendarIsInTheSidebar(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	b.WithAgent = false
	p.set("graph.microsoft.com/v1.0/me/calendarView?", `{"value":[]}`)
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(t.TempDir())
	svc := core.New(c, st)
	t.Cleanup(svc.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := svc.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	svc.SetRealtime(true)
	eventually(t, "no socket", func() bool { return b.Session().FS.Sockets() > 0 })
	if _, err := svc.History(ctx, calConv, ""); err != nil {
		t.Fatal(err)
	}
	where := func(when string) {
		t.Helper()
		at := -1
		for i, s := range svc.Snapshot().Sections {
			t.Logf("%s: %d %s %q %d collapsed %v", when, i, s.Type, s.Name, len(s.Channels), s.Collapsed)
			if slices.Contains(s.Channels, calConv) {
				at = i
			}
			if s.Type == "direct_messages" && at < 0 {
				t.Errorf("%s: the calendar is under the messages", when)
			}
		}
		if at < 0 {
			t.Errorf("%s: the calendar is in no section", when)
		}
	}
	where("before the agenda")
	if err := b.readCalendar(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	where("after it")

	// the next day brings another agenda, which shows and isn't unread
	if err := b.readCalendar(ctx, time.Now().AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	where("the next day")
	eventually(t, "the new day's agenda never came", func() bool { _, ok := st.Find(calConv, agendaTS(time.Now().AddDate(0, 0, 1))); return ok })
	if m, _ := st.Find(calConv, agendaTS(time.Now().AddDate(0, 0, 1))); !m.NoNotifications {
		t.Error("a new day's agenda would notify")
	}
	if n := svc.Count(calConv); n.Unread || n.Mentions > 0 {
		t.Errorf("the agenda is unread: %+v", n)
	}
	if cv, ok := svc.Conv(calConv); !ok || cv.Name == "" {
		t.Errorf("the calendar's conversation: %v %+v", ok, cv.Name)
	}
}

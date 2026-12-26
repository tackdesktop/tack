package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui"
	"github.com/some-du6e/clack/internal/workspaces"
)

// With a Slack workspace in the window, Teams goes on in the background: a
// message there notifies and counts.
func TestTeamsBehindSlack(t *testing.T) {
	r, err := startTack(tackStart{made: true, dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	tack = r
	t.Cleanup(func() { r.close(); tack = nil })
	r.start.made = false // the made-up company, but Slack is allowed next to it

	l, p := poolSetup(t)
	l.hub.ws = &tackStore{inner: l.ws, t: r}
	build := func(c slack.Creds) session {
		if r.is(c) {
			return r.session(t.TempDir())
		}
		return poolBuild(l.hub)(c)
	}
	if _, _, err := l.hub.signIn(build, poolDeskCreds(1), true); err != nil {
		t.Fatal(err)
	}

	app := ui.New(ui.Options{ConfigDir: t.TempDir()}, imgcache.New(nil, "", nil))
	sink := &fakeBGSink{}
	counts := make(chan core.UnreadSummary, 100)
	mons := newBGMonitors(sink, ui.NewBGRoutes(func(ui.BGActivation) {}), app.BackgroundNotifyGate(), app.NotificationLedger(),
		func(account string, s core.UnreadSummary) {
			if account == r.key() {
				select {
				case counts <- s:
				default:
				}
			}
		}, func(string) {}, func(string) {})
	bg, err := newBackgroundSessions(bgDeps{Pool: p, Saved: l.hub.accounts, Blocked: l.hub.blocks, Build: build,
		Prepare: func(session) {}, Activate: func(s session) { s.c.FlushSession() }, SetRealtime: setSessionRealtime,
		Boot: func(ctx context.Context, s session) error {
			if err := bootSessionCore(ctx, s); err != nil {
				return err
			}
			return mons.start(workspaces.Key(s.c.SessionCreds()), s)
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mons.stopAll(); _ = bg.Close() })
	bg.StartSaved()
	waitFor(t, "Teams in the background", func() bool {
		st := statusOf(t, bg, r.key())
		if st.State == BGFailed || st.State == BGSkipped {
			t.Fatalf("Teams: %+v", st)
		}
		return st.State == BGReady
	})
	svc := p.Core(r.key())
	waitFor(t, "its socket", func() bool { return svc.Snapshot().Connected })

	w := r.bridge.Session().World
	dm, who := "", ""
	for _, sec := range svc.Snapshot().Sections {
		for _, id := range sec.Channels {
			if c, ok := svc.S.Conv(id); ok && dm == "" && c.IsIM && c.User != "" && !strings.HasPrefix(id, "D0TACK") {
				dm, who = id, c.User
			}
		}
	}
	if dm == "" {
		t.Fatal("no DM")
	}
	w.Receive(dm, slack.Message{Type: "message", TS: fmt.Sprintf("%d.000100", time.Now().Unix()), User: who, Text: "tudo certo?"})
	waitFor(t, "the notification", func() bool { return len(sink.snapshot()) > 0 })
	if got := sink.snapshot()[0]; got.Account != r.key() || got.Activation.Channel != dm {
		t.Errorf("notified %+v", got)
	}
	select {
	case <-counts:
	case <-time.After(5 * time.Second):
		t.Error("nothing was counted")
	}
}

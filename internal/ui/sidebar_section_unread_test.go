package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// A message in a 1:1 chat that sits in a collapsed custom section brings
// its row into the section, at once.
func TestCollapsedSectionShowsNewDM(t *testing.T) {
	e, s := demoEnv(t, demo.Options{})
	a := e.a
	c := a.Core()

	var dm, from string
	for id, ci := range a.model().Convs {
		if ci.Kind == "im" && !ci.Self && !ci.Muted && !ci.BotDM && ci.User != "" && (dm == "" || id < dm) {
			dm, from = id, ci.User
		}
	}
	if dm == "" {
		t.Fatal("no 1:1 chat in the demo")
	}
	// one message before, so that nobody has to be looked up later (a
	// "names" event rebuilds the sidebar, and would hide the fault)
	s.World.Post(from, dm, "", "good morning")
	e.until("the first message", 20*time.Second, func() bool { return a.model().conv(dm).Unread })
	e.settle(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sec, err := c.CreateSection(ctx, "Projects", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.MoveToSection(ctx, sec, []string{dm}, nil); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.World.Latest(dm, 1) {
		s.World.MarkRead(dm, m.TS)
	}
	c.SetSectionCollapsed([]string{sec}, true)
	listed := func() bool {
		return slices.ContainsFunc(a.sidebar.rows, func(r sbRow) bool {
			return r.kind == sbConv && r.section == sec && r.key == dm
		})
	}
	e.until("the section collapsed with its chat read", 20*time.Second, func() bool {
		sv := a.sectionByID(sec)
		ci := a.model().conv(dm)
		return sv != nil && sv.Collapsed && slices.Contains(sv.All, dm) && ci != nil && !ci.Unread && !listed()
	})
	e.settle(7 * time.Second) // past the boot's delayed loads (user groups, 5 s): their "names" rebuilds the sidebar too

	s.World.Post(from, dm, "", "are you there?")
	e.until("the new message", 20*time.Second, func() bool { return a.model().conv(dm).Unread })
	e.until("the chat's row in the collapsed section", 5*time.Second, listed)
}

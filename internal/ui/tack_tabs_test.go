package ui

import (
	"context"
	"image"
	"testing"
	"time"
)

// Every conversation between people has a tab with its files, one with its
// pins while it has any, and one with what is kept at the channel's top, which
// is changed in Teams.
func TestTackChannelTabs(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	a, c := e.a, e.a.data.core
	has := func(ch string, is func(chTab) bool) bool {
		for _, tb := range a.channelTabs(ch) {
			if is(tb) {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	for _, id := range c.S.ConvIDs() {
		cv, _ := c.Conv(id)
		if u, _ := c.User(cv.User); seen[cv.Kind] || cv.Kind == "im" && (u.IsBot || cv.User == c.Self().ID) {
			continue
		}
		seen[cv.Kind] = true
		a.Navigate("c/" + id)
		e.until("the files tab of a "+cv.Kind, 5*time.Second, func() bool { return has(id, isFilesTab) })
	}
	if !seen["channel"] || !seen["im"] || !seen["mpim"] {
		t.Fatalf("kinds seen: %v", seen)
	}

	marked := 0
	for _, id := range c.S.ConvIDs() {
		cv, _ := c.Conv(id)
		if c.CanEditTabs(id) || c.CanEditBookmarks(id) {
			t.Errorf("%s: its tabs are changed here", cv.Name)
		}
		if cv.Name != "engenharia-geral" {
			continue
		}
		a.Navigate("c/" + id)
		e.until("its bookmarks", 5*time.Second, func() bool { return has(id, isFolderTab) })
		if tabs, err := c.Tabs(context.Background(), id); err != nil || len(tabs) == 0 || len(tabs[0].Bookmarks) != 2 {
			t.Errorf("tabs: %+v (%v)", tabs, err)
		}
		marked++
	}
	if marked != 1 {
		t.Fatalf("channels with bookmarks: %d", marked)
	}

	for _, id := range c.S.ConvIDs() {
		cv, _ := c.Conv(id)
		if cv.Kind != "channel" {
			continue
		}
		a.Navigate("c/" + id)
		e.until("its messages", 5*time.Second, func() bool { return has(id, isFilesTab) && len(c.S.Timeline(id).Msgs) > 0 })
		if has(id, isPinsTab) {
			continue
		}
		ts := c.S.Timeline(id).Msgs[0].TS
		if err := c.Pin(context.Background(), id, ts); err != nil {
			t.Fatal(err)
		}
		e.until("the pins tab, with the first pin", 5*time.Second, func() bool { return has(id, isPinsTab) })
		if err := c.Unpin(context.Background(), id, ts); err != nil {
			t.Fatal(err)
		}
		e.until("no pins tab, with the last one gone", 5*time.Second, func() bool { return !has(id, isPinsTab) })
		return
	}
	t.Fatal("every channel has pins")
}

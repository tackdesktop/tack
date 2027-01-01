package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Signing out of Teams takes everything of the account and nothing else.
func TestSignOutOfTeams(t *testing.T) {
	was, dropped := dropArchiveKey, 0
	dropArchiveKey = func() error { dropped++; return nil }
	defer func() { dropArchiveKey = was }()
	dir := t.TempDir()
	put := func(names ...string) {
		for _, n := range names {
			p := filepath.Join(dir, n)
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	gone := []string{"browser/Default/Cookies", "messages/a", "drafts/a", "agent/agent.json", "backgrounds/a.jpg", "list.json", "state.json", "state-0a1b.json"}
	stay := []string{"slack/a", "workspaces.json", "ui.json", "report.json"}
	put(append(gone, stay...)...)
	there := func(n string) bool { _, err := os.Stat(filepath.Join(dir, n)); return err == nil }
	if err := finishSignOut(dir); err != nil || !there("list.json") || dropped != 0 {
		t.Fatalf("nobody signed out: %v, list %v, key %d", err, there("list.json"), dropped)
	}
	put(signedOut)
	if err := finishSignOut(dir); err != nil {
		t.Fatal(err)
	}
	for _, n := range append(gone, signedOut, "browser", "messages", "calls", "drafts") {
		if there(n) {
			t.Errorf("%s stayed", n)
		}
	}
	for _, n := range stay {
		if !there(n) {
			t.Errorf("%s is gone", n)
		}
	}
	if dropped != 1 {
		t.Errorf("the key was dropped %d times", dropped)
	}
}

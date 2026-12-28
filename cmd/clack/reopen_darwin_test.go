package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReopenAfterCrash(t *testing.T) {
	const crash = "clack crash output: tack v1\npanic: runtime error: index out of range [0] with length 0\n\ngoroutine 1 [running]:\n"
	for name, c := range map[string]struct {
		left string // in crash.log
		ran  time.Duration
		want bool
	}{
		"a crash":              {crash, time.Hour, true},
		"a fault":              {"clack crash output: tack v1\nfatal error: concurrent map writes\n", time.Hour, true},
		"macOS's own code":     {"clack crash output: tack v1\nSIGABRT: abort\nPC=0x18 m=0 sigcode=0\n", time.Hour, true},
		"quit, or killed":      {"clack crash output: tack v1\n", time.Hour, false},
		"a crash at the start": {crash, 5 * time.Second, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			opened, log, opener := filepath.Join(dir, "opened"), filepath.Join(dir, "crash.log"), filepath.Join(dir, "open")
			if err := os.WriteFile(opener, []byte("#!/bin/sh\necho \"$@\" > '"+opened+"'\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(log, []byte(c.left), 0o600); err != nil {
				t.Fatal(err)
			}
			app, err := waitForCrash("/Applications/With Space.app", log, time.Now().Add(-c.ran), opener)
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(300 * time.Millisecond)
			if _, err := os.Stat(opened); err == nil {
				t.Fatal("reopened while it ran")
			}
			app.Close() // the app ends
			time.Sleep(2500 * time.Millisecond)
			got, _ := os.ReadFile(opened)
			if want := map[bool]string{true: "-g /Applications/With Space.app\n"}[c.want]; string(got) != want {
				t.Errorf("opened %q, want %q", got, want)
			}
		})
	}
}

//go:build !windows

package main

import (
	"testing"
	"time"
)

// Opened again while it closes, the app waits for its turn; with another one open, it says so.
func TestLockDirWaits(t *testing.T) {
	dir := t.TempDir()
	free, err := lockDir(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockDir(dir, 120*time.Millisecond); err == nil {
		t.Fatal("two at once")
	}
	time.AfterFunc(200*time.Millisecond, free)
	again, err := lockDir(dir, 5*time.Second)
	if err != nil {
		t.Fatalf("the first one was closing: %v", err)
	}
	again()
}

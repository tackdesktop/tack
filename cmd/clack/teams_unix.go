//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// lockDir makes sure one app at a time uses dir: two would share the
// browser's profile, and the second would clear the first one's cache. One that
// is closing has wait to be done: it may be giving a message the time to arrive.
func lockDir(dir string, wait time.Duration) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(wait); syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; time.Sleep(50 * time.Millisecond) {
		if !time.Now().Before(end) {
			f.Close()
			return nil, errors.New("o app já está aberto")
		}
	}
	return func() { f.Close() }, nil
}

// alert shows a message to someone who opened the app without a terminal.
func alert(text string) {
	if runtime.GOOS == "darwin" {
		cmd := exec.Command("osascript", "-e", "on run argv", "-e", `display alert "Tack" message (item 1 of argv)`, "-e", "end run", text)
		cmd.WaitDelay = 5 * time.Second
		_ = cmd.Run()
	}
}

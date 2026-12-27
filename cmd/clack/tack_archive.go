package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/teams"
)

// keepMessages lets the last messages of opened conversations stay for the
// next start, encrypted. The key is in the system's keychain and never on
// the disk beside them; without a keychain nothing is kept.
func (t *tackRun) keepMessages() {
	dir := filepath.Join(t.start.dir, "messages")
	key, err := archiveKey(t.ctx)
	if err == nil {
		t.archive, err = teams.NewArchive(dir, key)
	}
	if err != nil {
		log.Printf("teams: sem cache de mensagens: %v", err)
		_ = os.RemoveAll(dir)
		return
	}
	if !(keeping{t}).On() {
		_ = t.archive.Wipe()
	}
	t.bridge.KeepMessages(t.ctx, t.archive)
}

// keeping is the answer in Preferences to keeping messages on this computer.
// A file says no; there is none until somebody does.
type keeping struct{ t *tackRun }

func (k keeping) file() string { return filepath.Join(k.t.start.dir, "messages.off") }

func (k keeping) On() bool {
	_, err := os.Stat(k.file())
	return errors.Is(err, os.ErrNotExist)
}

func (k keeping) Set(on bool) error {
	if on {
		if err := os.Remove(k.file()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return k.t.archive.Reopen()
	}
	if err := os.WriteFile(k.file(), nil, 0o600); err != nil {
		return err
	}
	return k.t.archive.Wipe()
}

const (
	keyService = "Tack"
	keyAccount = "message-cache"
)

// dropArchiveKey forgets the key: what it opened can't be read again.
var dropArchiveKey = func() {
	if runtime.GOOS != "darwin" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/usr/bin/security", "delete-generic-password", "-s", keyService, "-a", keyAccount).Run()
}

func archiveKey(ctx context.Context) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("only on macOS for now")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	read := func() ([]byte, error) {
		out, err := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", keyService, "-a", keyAccount, "-w").Output()
		if err != nil {
			return nil, err
		}
		k, err := hex.DecodeString(strings.TrimSpace(string(out)))
		if err == nil && len(k) != 32 {
			err = errors.New("the key in the keychain isn't ours")
		}
		return k, err
	}
	k, err := read()
	var gone *exec.ExitError
	if !errors.As(err, &gone) || gone.ExitCode() != 44 { // errSecItemNotFound
		return k, err
	}
	k = make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	// by its input: arguments can be read by other programs
	add := exec.CommandContext(ctx, "/usr/bin/security", "-i")
	add.Stdin = strings.NewReader("add-generic-password -s " + keyService + " -a " + keyAccount + " -w " + hex.EncodeToString(k) + "\n")
	if err := add.Run(); err != nil {
		return nil, err
	}
	return read()
}

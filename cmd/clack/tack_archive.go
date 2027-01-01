package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/teams"
	"github.com/some-du6e/clack/internal/ui"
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
		switch { // Teams has the messages; what is in a draft is nowhere else
		case !(keeping{t}).On():
			_ = t.keepDrafts(nil)
		case !errors.Is(err, errNoKeychain):
			go t.keepDraftsLater()
		}
		return
	}
	t.sealed = key
	drafts := key
	if !(keeping{t}).On() {
		_ = t.archive.Wipe()
		drafts = nil
	}
	if err := t.keepDrafts(drafts); err != nil {
		log.Printf("teams: arquivos de rascunhos: %v", err)
		if drafts != nil {
			go t.keepDraftsLater()
		}
	}
	t.bridge.KeepMessages(t.ctx, t.archive)
	if err := t.bridge.KeepCalls(filepath.Join(t.start.dir, "calls"), key); err != nil {
		log.Printf("teams: transcrições: %v", err)
	}
}

// keyAgain is how long after each other the key is asked for again. Few times: a locked
// keychain asks the person for its password.
var keyAgain = []time.Duration{30 * time.Second, 5 * time.Minute, time.Hour}

// keepDraftsLater has the files of drafts once the keychain answers. Until then the drafts
// say which files they have, and nothing of them is deleted.
func (t *tackRun) keepDraftsLater() {
	for _, wait := range keyAgain {
		select {
		case <-t.ctx.Done():
			return
		case <-time.After(wait):
		}
		key, err := archiveKey(t.ctx)
		if err == nil {
			err = t.keepDraftsIfOn(key)
		}
		if err == nil {
			if (keeping{t}).On() {
				log.Print("teams: arquivos de rascunhos: agora dá")
			}
			return
		}
		log.Printf("teams: arquivos de rascunhos: %v", err)
	}
}

// keepDraftsIfOn is keepDrafts, unless somebody said no meanwhile.
func (t *tackRun) keepDraftsIfOn(key []byte) error {
	t.setKeep.Lock()
	defer t.setKeep.Unlock()
	if !(keeping{t}).On() {
		return nil
	}
	return t.keepDrafts(key)
}

// keepDrafts keeps the files of drafts with that key, or none of them without it.
func (t *tackRun) keepDrafts(key []byte) error {
	return t.bridge.KeepDraftFiles(filepath.Join(t.start.dir, "drafts"), key)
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
	} else if err := os.WriteFile(k.file(), nil, 0o600); err != nil {
		return err
	}
	k.t.setKeep.Lock()
	defer k.t.setKeep.Unlock()
	if k.On() { // as it is by now: the last answer counts
		return errors.Join(k.t.archive.Reopen(), k.t.keepDrafts(k.t.sealed))
	}
	return errors.Join(k.t.archive.Wipe(), k.t.keepDrafts(nil))
}

const (
	keyService = "Tack"
	keyAccount = "message-cache"
)

// service is the ui's Service: Teams.
type service struct{ t *tackRun }

func (s service) Connected() (bool, string) { return s.t.bridge.Connected() }

func (s service) Clear() error {
	if err := s.t.archive.Wipe(); err != nil {
		return err
	}
	return s.t.archive.Reopen()
}

func (s service) Reminder() int     { return s.t.bridge.Reminder() }
func (s service) SetReminder(m int) { s.t.bridge.SetReminder(m) }

func (s service) CallLanguage() string     { return s.t.bridge.CallLanguage() }
func (s service) SetCallLanguage(l string) { s.t.bridge.SetCallLanguage(l) }

func (s service) MeetingsHere() bool      { return s.t.bridge.MeetingsHere() }
func (s service) SetMeetingsHere(on bool) { s.t.bridge.SetMeetingsHere(on) }

func (s service) Document(ctx context.Context, link string) ([]byte, error) {
	return s.t.bridge.Document(ctx, link)
}

func (s service) Claude() (on, server bool)           { return s.t.bridge.Claude() }
func (s service) Brief() string                       { return s.t.bridge.Brief() }
func (s service) SetBrief(at string)                  { s.t.bridge.SetBrief(at) }
func (s service) SetClaude(on bool) error             { return s.t.bridge.SetClaude(on) }
func (s service) ServeAgents(on bool) (string, error) { return s.t.bridge.ServeAgents(on) }
func (s service) SetAgentServer(name string, on bool) error {
	return s.t.bridge.SetAgentServer(name, on)
}

func (s service) AgentServers() []ui.AgentServer {
	var out []ui.AgentServer
	for _, v := range s.t.bridge.AgentServers() {
		out = append(out, ui.AgentServer(v))
	}
	return out
}

func (s service) ClaudeConv() string { return s.t.bridge.ClaudeConv() }

// fetchLanguage gets one of the interface's translations, and nothing else.
func fetchLanguage(ctx context.Context, u string) ([]byte, error) {
	if !strings.HasPrefix(u, i18n.CDN+"gantry-v2-translations_") {
		return nil, errors.New("not a language file")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("language file: " + res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 32<<20))
}

// dropArchiveKey forgets the key: what it opened can't be read again.
var dropArchiveKey = func() error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	del := exec.CommandContext(ctx, "/usr/bin/security", "delete-generic-password", "-s", keyService, "-a", keyAccount)
	del.WaitDelay = time.Second
	err := del.Run()
	var ended *exec.ExitError
	if errors.As(err, &ended) && ended.ExitCode() == 44 { // there was none
		return nil
	}
	return err
}

var errNoKeychain = errors.New("only on macOS for now")

var archiveKey = func(ctx context.Context) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errNoKeychain
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	read := func() ([]byte, error) {
		find := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", keyService, "-a", keyAccount, "-w")
		find.WaitDelay = time.Second
		out, err := find.Output()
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
	add.WaitDelay = time.Second
	add.Stdin = strings.NewReader("add-generic-password -s " + keyService + " -a " + keyAccount + " -w " + hex.EncodeToString(k) + "\n")
	if err := add.Run(); err != nil {
		return nil, err
	}
	return read()
}

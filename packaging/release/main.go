// Command release signs Tack's releases.
//
//	go run ./packaging/release key            print the public half of the key that signs
//	go run ./packaging/release newkey         make the next key (once) and print its public half
//	go run ./packaging/release sign DIR       write DIR/SHA256SUMS and its signature
//
// The private key lives in this Mac's login keychain (service
// "tack-release-2"), and reading it asks the person on the screen;
// TACK_RELEASE_KEY (base64 seed) replaces it elsewhere.
//
// Changing the key takes two versions: the app has to accept the next one
// (teamsKeys in cmd/clack) before anything is signed with it.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	service = "tack-release-2" // signs since the version after 0.7.19, the last of "tack-release"
	next    = "tack-release-3"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "key":
		k, err := key()
		if err != nil {
			return err
		}
		fmt.Println(public(k))
		return nil
	case len(args) == 1 && args[0] == "newkey":
		k, err := create(next)
		if err != nil {
			return err
		}
		fmt.Println(public(k))
		return nil
	case len(args) == 2 && args[0] == "sign":
		k, err := key()
		if err != nil {
			return err
		}
		fmt.Println(public(k)) // release.sh looks for it among the app's
		return sign(k, args[1])
	}
	return errors.New("usage: release key | release newkey | release sign DIR")
}

func key() (ed25519.PrivateKey, error) {
	s := os.Getenv("TACK_RELEASE_KEY")
	if s == "" {
		c := exec.Command("security", "find-generic-password", "-s", service, "-w")
		c.WaitDelay = time.Second
		out, err := c.Output()
		if err != nil {
			return nil, errors.New("no signing key in the keychain")
		}
		s = string(out)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the signing key is damaged")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func public(k ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

func create(service string) (ed25519.PrivateKey, error) {
	// asking for the item, not for what it holds, needs nobody's leave
	find := exec.Command("security", "find-generic-password", "-s", service)
	find.WaitDelay = time.Second
	if find.Run() == nil {
		return nil, errors.New("the keychain has " + service + " already")
	}
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	// through stdin (security -i), so the key is in no process list. -T "":
	// no program reads it without the person saying so on the screen
	c := exec.Command("security", "-i")
	c.WaitDelay = time.Second
	c.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -a tack -s %s -D \"release signing key\" -T \"\" -w %s\n", service, base64.StdEncoding.EncodeToString(k.Seed())))
	if out, err := c.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("keychain: %w: %s", err, bytes.TrimSpace(out))
	}
	made := exec.Command("security", "find-generic-password", "-s", service) // security -i says yes to anything
	made.WaitDelay = time.Second
	if err := made.Run(); err != nil {
		return nil, errors.New("the keychain didn't take the key")
	}
	return k, nil
}

func sign(k ed25519.PrivateKey, dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var lines []string
	for _, e := range ents {
		if e.IsDir() || strings.HasPrefix(e.Name(), "SHA256SUMS") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		lines = append(lines, fmt.Sprintf("%x  %s\n", h.Sum(nil), e.Name()))
	}
	if len(lines) == 0 {
		return errors.New("nothing to sign in " + dir)
	}
	sort.Strings(lines)
	sums := []byte(strings.Join(lines, ""))
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sums, 0o644); err != nil {
		return err
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(k, sums)) + "\n"
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS.sig"), []byte(sig), 0o644)
}

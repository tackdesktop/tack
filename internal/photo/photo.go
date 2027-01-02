// Package photo opens the pictures that only the system can: an iPhone's, and TIFFs.
package photo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// most is how large a picture is opened.
const most = 64 << 20

// turn is one at a time: each is a program of its own, with the whole picture in memory.
var turn = make(chan struct{}, 1)

// Foreign reports whether raw is one of them.
func Foreign(raw []byte) bool {
	if len(raw) <= 12 {
		return false
	}
	if s := string(raw[:4]); s == "II*\x00" || s == "MM\x00*" {
		return true
	}
	return string(raw[4:8]) == "ftyp" && slices.Contains([]string{"heic", "heix", "heim", "heis", "hevc", "hevx", "mif1", "msf1", "avif"}, string(raw[8:12]))
}

// JPEG is raw as a picture that anything opens. Only a Mac has what it takes.
func JPEG(ctx context.Context, raw []byte) ([]byte, error) {
	switch {
	case runtime.GOOS != "darwin":
		return nil, errors.New("photo: only a Mac opens these")
	case len(raw) > most:
		return nil, fmt.Errorf("photo: over %d MB", most>>20)
	}
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	dir, err := os.MkdirTemp("", "photo-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	from, to := filepath.Join(dir, "in"), filepath.Join(dir, "out.jpg")
	if err := os.WriteFile(from, raw, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "jpeg", "-s", "formatOptions", "95", from, "--out", to)
	cmd.WaitDelay = time.Second
	if msg, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("sips: %w: %s", err, strings.TrimSpace(strings.ReplaceAll(string(msg), dir, "")))
	}
	return os.ReadFile(to)
}

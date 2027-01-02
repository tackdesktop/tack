package ui

import (
	"os"
	"runtime"

	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/media"
)

// No test hears, sees or plays anything of this computer: the ones with a real window
// (CLACK_MACOS_WINDOW_TESTS), on a machine of their own, have its players.
func init() {
	huddle.Pretend()
	if runtime.GOOS == "darwin" && os.Getenv("CLACK_MACOS_WINDOW_TESTS") == "" {
		videoBackend = media.NewFake(media.FakeOptions{Log: func(string, ...any) {}})
	}
}

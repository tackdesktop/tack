package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/some-du6e/clack/internal/applog"
)

// Closed by an error, the app would be missed only when somebody wonders why
// nobody writes. So a shell waits for its end, reading from a pipe that closes
// with the app, however it goes: it takes no processor time. Only a crash
// brings the app back, behind the other windows: quitting, being killed and
// the end of the session leave no trace in crash.log. A run that crashed
// within a minute isn't repeated, or it might never stop.
const reopenScript = `cat >/dev/null
[ $(( $(date +%s) - $3 )) -ge 60 ] || exit 0
grep -qE '^(panic: |fatal error: |\[signal |SIG(SEGV|ABRT|BUS|ILL|TRAP|FPE): )' "$2" || exit 0
sleep 1
exec "$4" -g "$1"`

func reopenAfterCrash(logDir string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	bundle, _, ok := strings.Cut(exe, ".app/Contents/MacOS/")
	if !ok || logDir == "" {
		return // a build run from a terminal
	}
	w, err := waitForCrash(bundle+".app", filepath.Join(logDir, applog.CrashFileName), time.Now(), "/usr/bin/open")
	if err != nil {
		log.Printf("reopen: %v", err)
	}
	keepOpen = w
}

// waitForCrash starts the shell. What it returns closes with the app; a test
// closes it to stand for the app's end.
func waitForCrash(bundle, crash string, started time.Time, opener string) (*os.File, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	cmd := exec.Command("/bin/sh", "-c", reopenScript, "tack-reopen", bundle, crash, strconv.FormatInt(started.Unix(), 10), opener)
	cmd.Stdin = r // a file: nothing is copied, and Wait has nothing to wait for
	cmd.WaitDelay = time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // it outlives the app
	if err := cmd.Start(); err != nil {
		w.Close()
		return nil, err
	}
	go cmd.Wait()
	return w, nil
}

// keepOpen is the pipe's end that only the app's end closes: out of reach, the
// collector would close it.
var keepOpen *os.File

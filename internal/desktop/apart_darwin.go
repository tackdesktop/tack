//go:build darwin && cgo

package desktop

/*
#include <errno.h>
#include <spawn.h>
#include <stdlib.h>
#include <string.h>

extern char **environ;

// libsystem's, without a header; Chromium and lldb start programs with it
// too. Weak: a macOS without it goes on without.
int responsibility_spawnattrs_setdisclaim(posix_spawnattr_t *attrs, int disclaim) __attribute__((weak_import));

// clack_apart becomes path: the same process, its files kept, but its own
// program to macOS. It returns only when that failed.
static int clack_apart(const char *path, char **argv) {
	posix_spawnattr_t at;
	int err = posix_spawnattr_init(&at);
	if (err != 0) {
		return err;
	}
	if ((err = posix_spawnattr_setflags(&at, POSIX_SPAWN_SETEXEC)) != 0) {
		return err;
	}
	if (&responsibility_spawnattrs_setdisclaim != NULL && (err = responsibility_spawnattrs_setdisclaim(&at, 1)) != 0) {
		return err;
	}
	return posix_spawn(NULL, path, NULL, &at, argv, environ);
}
*/
import "C"

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// macOS asks and blames the app that started a program for what the program
// does: the browser Tack runs would act in Tack's name. Apart starts one that
// answers for itself, by way of this program's own binary (RunApart).

const apartArg = "--run-apart"

// apartReady: this program calls RunApart. Without that, Apart would start
// it again and again.
var apartReady bool

// Apart makes cmd's program answer for itself. Files and arguments stay.
func Apart(cmd *exec.Cmd) {
	exe, err := os.Executable()
	if err != nil || !apartReady {
		return
	}
	cmd.Args = append([]string{exe, apartArg, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = exe
}

// RunApart is the other half: main calls it before anything else. It returns
// when this isn't such a start.
func RunApart() {
	apartReady = true
	if len(os.Args) < 3 || os.Args[1] != apartArg {
		return
	}
	path := os.Args[2]
	args := append([]string{path}, os.Args[3:]...)
	argv := make([]*C.char, len(args)+1)
	for i, a := range args {
		argv[i] = C.CString(a)
	}
	err := C.clack_apart(argv[0], (**C.char)(unsafe.Pointer(&argv[0])))
	fmt.Fprintf(os.Stderr, "starting %s: %v\n", path, syscall.Errno(err))
	os.Exit(127)
}

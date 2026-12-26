//go:build darwin && cgo

package desktop

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func init() { RunApart() } // the test's own binary is the way through

// A program started apart keeps its arguments, its files past the first
// three and its exit code.
func TestApart(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", `echo "$1" >&3; exit 7`, "sh", "a b")
	cmd.ExtraFiles = []*os.File{w}
	Apart(cmd)
	err = cmd.Run()
	w.Close()
	got, _ := io.ReadAll(r)
	if string(got) != "a b\n" || cmd.ProcessState.ExitCode() != 7 {
		t.Errorf("wrote %q, ended %v", got, err)
	}
	bad := exec.Command("/nowhere/at/all")
	bad.Err = nil
	Apart(bad)
	out, err := bad.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "/nowhere/at/all") {
		t.Errorf("%v: %s", err, out)
	}
}

package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaunchPlist(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.plist")
	if err := os.WriteFile(f, launchPlist("app.example", "/Applications/A & B.app"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/plutil", "-lint", f).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	out, err := exec.Command("/usr/bin/plutil", "-extract", "ProgramArguments.2", "raw", f).Output()
	if err != nil || strings.TrimSpace(string(out)) != "/Applications/A & B.app" {
		t.Errorf("opens %q, %v", out, err)
	}
}

func TestLaunchOnLoginRemoves(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f, err := launchFile()
	if err != nil {
		t.Fatal(err)
	}
	if LaunchOnLogin() || LaunchOnLoginSupported() || SetLaunchOnLogin(true) == nil {
		t.Error("a bare binary took a login item")
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !LaunchOnLogin() || SetLaunchOnLogin(false) != nil || LaunchOnLogin() || SetLaunchOnLogin(false) != nil {
		t.Error("the login item stayed")
	}
}

package desktop

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// launchID names the login item: the app's bundle id.
var launchID = "io.github.some-du6e.clack"

// StartupFlag isn't passed on macOS: the login item opens the app
// behind the others.
const StartupFlag = "--startup"

func setLaunchID(id string) { launchID = id }

// LaunchOnLoginSupported reports whether this OS has Launch app on login:
// for an app bundle, not for a bare binary.
func LaunchOnLoginSupported() bool { return bundlePath() != "" }

// bundlePath is the running .app, "" outside one.
func bundlePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return ""
	}
	app, _, ok := strings.Cut(exe, ".app/Contents/MacOS/")
	if !ok {
		return ""
	}
	return app + ".app"
}

func launchFile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchID+".plist"), nil
}

// LaunchOnLogin reports whether the login item is there.
func LaunchOnLogin() bool {
	f, err := launchFile()
	if err != nil {
		return false
	}
	_, err = os.Stat(f)
	return err == nil
}

// launchPlist opens the app behind the others, without taking the keyboard.
// macOS lists it under the app's own name.
func launchPlist(id, app string) []byte {
	esc := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%[1]s</string>
	<key>AssociatedBundleIdentifiers</key>
	<string>%[1]s</string>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/bin/open</string>
		<string>-g</string>
		<string>%[2]s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
</dict>
</plist>
`, esc(id), esc(app))
}

// SetLaunchOnLogin writes or removes the login item, for the next login.
func SetLaunchOnLogin(on bool) error {
	f, err := launchFile()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	app := bundlePath()
	if app == "" {
		return errors.New("desktop: launch on login needs the app, not the bare binary")
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f, launchPlist(launchID, app), 0o644)
}

// RefreshLaunchOnLogin points the login item at the app's place now, when it
// was moved since.
func RefreshLaunchOnLogin() error {
	f, err := launchFile()
	if err != nil {
		return err
	}
	have, err := os.ReadFile(f)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if app := bundlePath(); app == "" || bytes.Equal(have, launchPlist(launchID, app)) {
		return nil
	}
	return SetLaunchOnLogin(true)
}

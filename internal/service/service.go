// Package service starts portlore at login, using launchd on macOS and a
// systemd user unit on Linux.
package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const label = "io.github.robbespo00.portlore"

// ErrUnsupported is returned on systems without a known service manager.
var ErrUnsupported = errors.New("starting at login is supported on macOS and on Linux with systemd")

// Start registers executable to run with args at every login, and runs it now.
// Starting again replaces the previous registration.
func Start(executable string, args []string) error {
	path, content, err := current(append([]string{stablePath(executable)}, args...))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		_ = run("launchctl", "bootout", domain()+"/"+label) // not loaded yet, usually
		// Removing a job takes launchd a moment, and until then adding it fails.
		for range 20 {
			if err = run("launchctl", "bootstrap", domain(), path); err == nil {
				return nil
			}
			time.Sleep(250 * time.Millisecond)
		}
		return err
	}
	return errors.Join(
		run("systemctl", "--user", "daemon-reload"),
		run("systemctl", "--user", "enable", unit),
		run("systemctl", "--user", "restart", unit),
	)
}

// Stop ends portlore and removes its registration. What portlore remembers is
// left alone.
func Stop() error {
	path, _, err := current(nil)
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		_ = run("launchctl", "bootout", domain()+"/"+label)
	} else {
		_ = run("systemctl", "--user", "disable", "--now", unit)
	}
	return os.Remove(path)
}

// Registered reports whether portlore starts at login.
func Registered() bool {
	path, _, err := current(nil)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// LogHint says where to look when portlore does not start.
func LogHint() string {
	if runtime.GOOS == "darwin" {
		return "~/Library/Logs/portlore.log"
	}
	return "journalctl --user -u portlore"
}

func current(command []string) (path, content string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	return definition(runtime.GOOS, home, command)
}

var cellar = regexp.MustCompile(`^(.*)/Cellar/([^/]+)/[^/]+/bin/([^/]+)$`)

// stablePath replaces a versioned Homebrew path, which disappears with the
// next upgrade, with the link that always points at the current version.
func stablePath(executable string) string {
	return cellar.ReplaceAllString(executable, "$1/opt/$2/bin/$3")
}

const unit = "portlore.service"

func definition(goos, home string, command []string) (path, content string, err error) {
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library/LaunchAgents", label+".plist"),
			plist(command, filepath.Join(home, "Library/Logs/portlore.log")), nil
	case "linux":
		return filepath.Join(home, ".config/systemd/user", unit), systemdUnit(command), nil
	default:
		return "", "", ErrUnsupported
	}
}

func plist(command []string, log string) string {
	var args strings.Builder
	for _, a := range command {
		fmt.Fprintf(&args, "\n    <string>%s</string>", escapeXML(a))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>%s
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ProcessType</key>
  <string>Background</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, label, args.String(), escapeXML(log))
}

func systemdUnit(command []string) string {
	quoted := make([]string, len(command))
	for i, a := range command {
		a = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`).Replace(a)
		quoted[i] = `"` + a + `"`
	}
	return fmt.Sprintf(`[Unit]
Description=portlore, a home page for your localhost

[Service]
ExecStart=%s
Restart=always

[Install]
WantedBy=default.target
`, strings.Join(quoted, " "))
}

func escapeXML(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s)) // a bytes.Buffer never fails
	return b.String()
}

func domain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

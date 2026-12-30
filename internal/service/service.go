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
	"runtime"
	"strings"
)

const label = "io.github.robbespo00.portlore"

// ErrUnsupported is returned on systems without a known service manager.
var ErrUnsupported = errors.New("starting at login is supported on macOS and on Linux with systemd")

// Install registers executable to run with args at login, and starts it now.
// Installing again replaces the previous registration.
func Install(executable string, args []string) (path string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	command := append([]string{executable}, args...)
	path, content, err := definition(runtime.GOOS, home, command)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		_ = run("launchctl", "bootout", domain()+"/"+label) // not loaded yet, usually
		return path, run("launchctl", "bootstrap", domain(), path)
	}
	return path, errors.Join(
		run("systemctl", "--user", "daemon-reload"),
		run("systemctl", "--user", "enable", unit),
		run("systemctl", "--user", "restart", unit),
	)
}

// Uninstall stops portlore and removes its registration. What portlore
// remembers is left alone.
func Uninstall() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path, _, err := definition(runtime.GOOS, home, []string{""})
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		return errors.New("portlore is not installed as a login service")
	}
	if runtime.GOOS == "darwin" {
		_ = run("launchctl", "bootout", domain()+"/"+label)
	} else {
		_ = run("systemctl", "--user", "disable", "--now", unit)
	}
	return os.Remove(path)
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
Restart=on-failure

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

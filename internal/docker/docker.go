// Package docker maps published container ports to the containers behind them.
//
// On the host those ports are held by a proxy process, so without this every
// container would show up as "com.docker.backend".
package docker

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robbespo00/portlore/internal/scan"
)

// Container is a running container with at least one published TCP port.
type Container struct {
	Name           string
	Image          string
	Ports          []int // host ports, ascending
	Exposed        bool  // published on every interface
	ComposeProject string
	ComposeService string
	ComposeDir     string
}

const retryAfter = 30 * time.Second

// Client lists containers with the docker CLI. The zero value is not usable;
// call New.
type Client struct {
	run  scan.Runner
	path string

	mu        sync.Mutex
	downUntil time.Time
}

// New finds the docker CLI. Background services start with a minimal PATH, so
// the usual install locations are checked as well.
func New() *Client {
	c := &Client{run: scan.Exec}
	if path, err := exec.LookPath("docker"); err == nil {
		c.path = path
		return c
	}
	home, _ := os.UserHomeDir()
	for _, path := range []string{
		"/usr/local/bin/docker",
		"/opt/homebrew/bin/docker",
		filepath.Join(home, ".orbstack/bin/docker"),
		filepath.Join(home, ".docker/bin/docker"),
	} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			c.path = path
			break
		}
	}
	return c
}

// List returns the running containers. A missing CLI or a stopped daemon is
// not an error: there are simply no containers to show.
func (c *Client) List(ctx context.Context) []Container {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.path == "" || time.Now().Before(c.downUntil) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := c.run(ctx, c.path, "ps", "--no-trunc", "--format", "{{json .}}")
	if err != nil {
		c.downUntil = time.Now().Add(retryAfter)
		return nil
	}
	return parse(out)
}

// IsProxy reports whether an executable forwards ports for a container engine.
func IsProxy(exe string) bool {
	exe = strings.ToLower(exe)
	return slices.ContainsFunc(
		[]string{"docker", "orbstack", "colima", "limactl", "rancher", "podman", "gvproxy"},
		func(s string) bool { return strings.Contains(exe, s) },
	)
}

func parse(out []byte) []Container {
	var containers []Container
	for line := range strings.Lines(string(out)) {
		var row struct{ Names, Image, Ports, Labels string }
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		c := Container{Name: row.Names, Image: row.Image}
		c.Ports, c.Exposed = parsePorts(row.Ports)
		if len(c.Ports) == 0 {
			continue
		}
		for label := range strings.SplitSeq(row.Labels, ",") {
			key, value, _ := strings.Cut(label, "=")
			switch key {
			case "com.docker.compose.project":
				c.ComposeProject = value
			case "com.docker.compose.service":
				c.ComposeService = value
			case "com.docker.compose.project.working_dir":
				c.ComposeDir = value
			}
		}
		containers = append(containers, c)
	}
	return containers
}

// parsePorts reads "0.0.0.0:8080->80/tcp, [::]:9000-9001->9000-9001/tcp, 53/udp".
func parsePorts(s string) (ports []int, exposed bool) {
	for part := range strings.SplitSeq(s, ",") {
		host, target, published := strings.Cut(strings.TrimSpace(part), "->")
		i := strings.LastIndexByte(host, ':')
		if !published || !strings.HasSuffix(target, "/tcp") || i < 0 {
			continue
		}
		if addr := host[:i]; addr == "0.0.0.0" || addr == "[::]" || addr == "::" {
			exposed = true
		}
		first, last, isRange := strings.Cut(host[i+1:], "-")
		lo, err := strconv.Atoi(first)
		if err != nil {
			continue
		}
		hi := lo
		if isRange {
			hi, _ = strconv.Atoi(last)
		}
		for p := lo; p <= hi && p <= 65535; p++ {
			ports = append(ports, p)
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports), exposed
}

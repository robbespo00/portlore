// Package scan finds the processes that are listening on local TCP ports.
//
// It shells out to lsof and ps, which behave the same way on macOS and Linux
// and need no elevated privileges for the user's own processes.
package scan

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Listener is one process tree listening on one TCP port.
type Listener struct {
	Port      int
	Addrs     []string // hosts as reported by lsof: "*", "127.0.0.1", "[::1]"
	PID       int
	User      string
	Exe       string // executable path (macOS) or short name (Linux)
	Command   string // full command line, secrets masked
	Cwd       string
	StartedAt time.Time
	Ancestors []int // pids of the parent processes, nearest first

	// StartCommand and StartDir describe how the process was launched. They
	// point at the task runner (npm, uv, make...) when there is one, because
	// that is what a person would type again.
	StartCommand string
	StartDir     string
}

// Runner executes a command and returns its standard output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Exec is the Runner used outside of tests.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

// Scanner lists listeners by running system tools through Run.
type Scanner struct {
	Run Runner
	Now func() time.Time
}

// New returns a Scanner backed by the real system.
func New() *Scanner { return &Scanner{Run: Exec, Now: time.Now} }

// Scan returns every visible listener, ordered by port.
func (s *Scanner) Scan(ctx context.Context) ([]Listener, error) {
	out, err := s.Run(ctx, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-FpLn")
	if err != nil && len(out) == 0 {
		// lsof exits with 1 when nothing matches, which is a valid answer.
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && len(exit.Stderr) == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("listing ports with lsof: %w", err)
	}
	socks := parseSockets(out)
	if len(socks) == 0 {
		return nil, nil
	}

	psOut, err := s.Run(ctx, "ps", "-axww", "-o", "pid=,ppid=,etime=,command=")
	if err != nil {
		return nil, fmt.Errorf("listing processes with ps: %w", err)
	}
	procs := parseProcs(psOut)
	if commOut, err := s.Run(ctx, "ps", "-axww", "-o", "pid=,comm="); err == nil {
		addExecutables(procs, commOut)
	}

	socks = collapse(socks, procs)

	launchers := make(map[int]proc, len(socks))
	var pids []string
	for _, k := range socks {
		pids = append(pids, strconv.Itoa(k.pid))
		if l, ok := findLauncher(k.pid, procs); ok {
			launchers[k.pid] = l
			pids = append(pids, strconv.Itoa(l.pid))
		}
	}
	slices.Sort(pids)
	pids = slices.Compact(pids)
	// Partial output is normal here: other users' processes are not readable.
	cwdOut, _ := s.Run(ctx, "lsof", "-a", "-p", strings.Join(pids, ","), "-d", "cwd", "-Fpn")
	cwds := parseCwds(cwdOut)

	now := s.Now()
	listeners := make([]Listener, 0, len(socks))
	for _, k := range socks {
		p := procs[k.pid]
		l := Listener{
			Port: k.port, Addrs: k.addrs, PID: k.pid, User: k.user,
			Exe: p.exe, Command: Redact(p.command), Cwd: cwds[k.pid],
			Ancestors: ancestors(k.pid, procs),
		}
		if p.pid != 0 {
			l.StartedAt = now.Add(-p.elapsed).Truncate(time.Second)
		}
		l.StartDir = l.Cwd
		l.StartCommand = TidyCommand(l.Command, l.Cwd)
		if parent, ok := launchers[k.pid]; ok {
			if dir := cwds[parent.pid]; dir != "" {
				l.StartDir = dir
			}
			l.StartCommand = TidyCommand(Redact(parent.command), l.StartDir)
		}
		listeners = append(listeners, l)
	}
	return listeners, nil
}

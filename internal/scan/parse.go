package scan

import (
	"bufio"
	"bytes"
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// socket is a (process, port) pair with every address it is bound to.
type socket struct {
	pid   int
	port  int
	user  string
	addrs []string
}

type proc struct {
	pid, ppid int
	elapsed   time.Duration
	command   string
	exe       string
}

// parseSockets reads `lsof -FpLn` output, one field per line.
func parseSockets(out []byte) []socket {
	var (
		pid   int
		user  string
		index = map[[2]int]int{}
		socks []socket
	)
	for line := range lines(out) {
		value := line[1:]
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(value)
			user = ""
		case 'L':
			user = value
		case 'n':
			host, port, ok := splitAddr(value)
			if !ok || pid == 0 {
				continue
			}
			key := [2]int{pid, port}
			i, seen := index[key]
			if !seen {
				i = len(socks)
				index[key] = i
				socks = append(socks, socket{pid: pid, port: port, user: user})
			}
			if !slices.Contains(socks[i].addrs, host) {
				socks[i].addrs = append(socks[i].addrs, host)
			}
		}
	}
	return socks
}

func splitAddr(s string) (host string, port int, ok bool) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return "", 0, false
	}
	port, err := strconv.Atoi(s[i+1:])
	if err != nil || port < 1 || port > 65535 {
		return "", 0, false
	}
	return s[:i], port, true
}

// parseProcs reads `ps -o pid=,ppid=,etime=,command=` output.
func parseProcs(out []byte) map[int]proc {
	procs := map[int]proc{}
	for line := range lines(out) {
		pidText, rest := nextField(line)
		ppidText, rest := nextField(rest)
		etime, command := nextField(rest)
		pid, err := strconv.Atoi(pidText)
		if err != nil {
			continue
		}
		ppid, _ := strconv.Atoi(ppidText)
		procs[pid] = proc{pid: pid, ppid: ppid, elapsed: parseElapsed(etime), command: command}
	}
	return procs
}

func addExecutables(procs map[int]proc, out []byte) {
	for line := range lines(out) {
		pidText, exe := nextField(line)
		pid, _ := strconv.Atoi(pidText)
		if p, ok := procs[pid]; ok {
			p.exe = exe
			procs[pid] = p
		}
	}
}

func parseCwds(out []byte) map[int]string {
	cwds := map[int]string{}
	pid := 0
	for line := range lines(out) {
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			// lsof reports unreadable directories as "/proc/1/cwd (readlink: ...)".
			if dir := line[1:]; strings.HasPrefix(dir, "/") && !strings.Contains(dir, " (readlink:") {
				cwds[pid] = dir
			}
		}
	}
	return cwds
}

// parseElapsed reads the ps etime format: [[dd-]hh:]mm:ss.
func parseElapsed(s string) time.Duration {
	var days int
	if d, rest, ok := strings.Cut(s, "-"); ok {
		days, _ = strconv.Atoi(d)
		s = rest
	}
	seconds := 0
	for part := range strings.SplitSeq(s, ":") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return 0
		}
		seconds = seconds*60 + n
	}
	return time.Duration(days)*24*time.Hour + time.Duration(seconds)*time.Second
}

// collapse keeps one socket per server. Reloaders and pre-forking servers
// share a listening socket between a parent and its children, or between
// identical siblings, and a person thinks of all of them as one thing.
func collapse(socks []socket, procs map[int]proc) []socket {
	holders := map[[2]int]bool{}
	for _, s := range socks {
		holders[[2]int{s.port, s.pid}] = true
	}
	type sibling struct {
		port, ppid int
		command    string
	}
	siblings := map[sibling]bool{}

	slices.SortFunc(socks, func(a, b socket) int {
		return cmp.Or(cmp.Compare(a.port, b.port), cmp.Compare(a.pid, b.pid))
	})
	var kept []socket
	for _, s := range socks {
		if hasAncestorOn(s, holders, procs) {
			continue
		}
		p := procs[s.pid]
		if p.ppid > 1 {
			key := sibling{s.port, p.ppid, p.command}
			if siblings[key] {
				continue
			}
			siblings[key] = true
		}
		kept = append(kept, s)
	}
	return kept
}

func hasAncestorOn(s socket, holders map[[2]int]bool, procs map[int]proc) bool {
	return slices.ContainsFunc(ancestors(s.pid, procs), func(pid int) bool {
		return holders[[2]int{s.port, pid}]
	})
}

// ancestors returns the parents of pid, nearest first, without init.
func ancestors(pid int, procs map[int]proc) []int {
	var pids []int
	for range 32 { // bounded, in case ps returns an inconsistent tree
		pid = procs[pid].ppid
		if pid <= 1 {
			break
		}
		pids = append(pids, pid)
	}
	return pids
}

func nextField(s string) (field, rest string) {
	s = strings.TrimLeft(s, " \t")
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

// lines yields the non-empty lines of out.
func lines(out []byte) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		sc := bufio.NewScanner(bytes.NewReader(out))
		sc.Buffer(nil, 4<<20) // Java command lines can be enormous
		for sc.Scan() {
			if line := sc.Text(); line != "" && !yield(line) {
				return
			}
		}
	}
}

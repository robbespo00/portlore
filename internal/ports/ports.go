// Package ports decides whether a TCP port can be handed out.
package ports

import (
	"errors"
	"fmt"
	"slices"
)

// ErrNoneFree is returned when no port is left above the starting point.
var ErrNoneFree = errors.New("no free port found")

// browserBlocked lists unprivileged ports that browsers refuse to open.
// See https://fetch.spec.whatwg.org/#port-blocking.
var browserBlocked = []int{
	1719, 1720, 1723, 2049, 3659, 4045, 4190, 5060, 5061, 6000, 6566,
	6665, 6666, 6667, 6668, 6669, 6679, 6697, 10080,
}

// Next returns the first usable port from start upwards, skipping the ones
// that taken reports.
func Next(start int, taken func(int) bool) (int, error) {
	if start < 1 || start > 65535 {
		return 0, fmt.Errorf("port %d is out of range", start)
	}
	for port := start; port <= 65535; port++ {
		if !taken(port) && !slices.Contains(browserBlocked, port) && Bindable(port) {
			return port, nil
		}
	}
	return 0, ErrNoneFree
}

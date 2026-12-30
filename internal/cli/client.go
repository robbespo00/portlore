package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/robbespo00/portlore/internal/engine"
	"github.com/robbespo00/portlore/internal/ports"
)

// client reads from a running dashboard.
type client struct {
	base string
	http *http.Client
}

func (c *client) Snapshot(ctx context.Context, _ time.Duration) (engine.Snapshot, error) {
	var s engine.Snapshot
	err := c.get(ctx, "/api/snapshot", &s)
	return s, err
}

func (c *client) Port(ctx context.Context, port int) (engine.PortStatus, error) {
	var s engine.PortStatus
	err := c.get(ctx, fmt.Sprintf("/api/ports/%d", port), &s)
	return s, err
}

func (c *client) NextFree(ctx context.Context, start int) (int, error) {
	var body struct{ Ports []int }
	if err := c.get(ctx, fmt.Sprintf("/api/free?from=%d", start), &body); err != nil {
		return 0, err
	}
	if len(body.Ports) == 0 {
		return 0, ports.ErrNoneFree
	}
	return body.Ports[0], nil
}

func (c *client) get(ctx context.Context, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var body struct{ Error string }
		if json.NewDecoder(resp.Body).Decode(&body) == nil && body.Error != "" {
			return errors.New(body.Error)
		}
		return errors.New(resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

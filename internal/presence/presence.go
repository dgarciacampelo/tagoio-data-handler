// Package presence keeps the stations' connection true. The CSMS reports each station that drops, but a station that was
// connected when its CSMS restarted and never came back is reported by no one: the pages and dashboards would show it
// online, and its connectors available, until it connects again. So this package asks the CSMS which stations they have
// connected, and the others are put offline.
package presence

import (
	"context"
	"log/slog"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/chargepoints"
	"github.com/dgarciacampelo/tagoio-handler/internal/csms"
)

const (
	checkInterval = time.Minute
	// reconnectTime is how long the stations get to come back to a CSMS that restarted: in production, all of them do
	// within 3 minutes.
	reconnectTime = 5 * time.Minute
)

// CSMS answers with the stations connected to the CSMS instances.
type CSMS interface {
	Connections(ctx context.Context) (csms.Connections, error)
}

// Stations holds the connection of the stations.
type Stations interface {
	DisconnectAbsent(ctx context.Context, connected map[chargepoints.StationKey]bool, asOf time.Time) ([]chargepoints.StationKey, error)
}

// Checker compares the stations' connection with the CSMS.
type Checker struct {
	csms      CSMS
	instances int        // CSMS instances asked
	streams   func() int // CSMS instances connected to this service's event stream
	stations  Stations
	log       *slog.Logger
	now       func() time.Time

	failing bool // The last check failed (logged once, not every minute)
}

// New creates a checker. instances is how many CSMS the client asks, and streams returns how many are connected to the
// event stream: with more of them (a CSMS on a developer's PC), a station no one has connected could be on the other.
func New(client CSMS, instances int, streams func() int, stations Stations, log *slog.Logger) *Checker {
	return &Checker{csms: client, instances: instances, streams: streams, stations: stations, log: log, now: time.Now}
}

// Run checks the connections every minute until ctx is cancelled.
func (c *Checker) Run(ctx context.Context) {
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	for {
		c.check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// check puts offline the stations that no CSMS has connected. It concludes nothing when a CSMS doesn't answer, started
// too recently or isn't among the ones asked.
func (c *Checker) check(ctx context.Context) {
	asOf := c.now()
	connections, err := c.csms.Connections(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		if !c.failing {
			c.log.Warn("Presence: the connected stations are unknown, their last state is kept", "error", err)
		}
		c.failing = true
		return
	}
	if c.failing {
		c.log.Info("Presence: the CSMS answer again")
		c.failing = false
	}
	if connections.Uptime < reconnectTime || c.streams() > c.instances {
		return
	}

	connected := make(map[chargepoints.StationKey]bool, len(connections.Stations))
	for _, s := range connections.Stations {
		connected[chargepoints.StationKey{PoolCode: s.PoolCode, StationName: s.StationName}] = true
	}
	disconnected, err := c.stations.DisconnectAbsent(ctx, connected, asOf)
	for _, s := range disconnected {
		c.log.Warn("Presence: station put offline, no CSMS has it connected", "pool_code", s.PoolCode, "station", s.StationName)
	}
	if err != nil {
		c.log.Error("Presence: putting a station offline failed", "error", err)
	}
}

// Package presence keeps the stations' connection true. The CSMS reports each station that drops, but a station that was
// connected when its CSMS restarted and never came back is reported by no one: the pages and dashboards would show it
// online, and its connectors available, until it connects again. So this package asks the CSMS which stations they have
// connected, and the others are put offline. The other way around, a connected station that shows as offline is put online.
package presence

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/chargepoints"
	"github.com/dgarciacampelo/tagoio-handler/internal/csms"
)

const (
	checkInterval = time.Minute
	// reconnectTime is how long the stations get to come back to a CSMS that restarted: in production, all of them do
	// within 3 minutes.
	reconnectTime = 5 * time.Minute
	// recentRestart is how long after a CSMS started an absent station is put down to that start, when this service
	// started later and never saw the station connected.
	recentRestart = time.Hour
)

// CSMS answers with the stations connected to the CSMS instances.
type CSMS interface {
	Connections(ctx context.Context) ([]csms.Instance, error)
}

// Stations holds the connection of the stations.
type Stations interface {
	DisconnectAbsent(ctx context.Context, connected map[chargepoints.StationKey]bool, asOf time.Time, restartOf func(chargepoints.StationKey) time.Time) ([]chargepoints.StationKey, error)
	ConnectPresent(ctx context.Context, connected map[chargepoints.StationKey]bool, asOf time.Time) ([]chargepoints.StationKey, error)
}

// sighting is the last time a station was seen connected, and to which CSMS.
type sighting struct {
	source string
	at     time.Time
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
	settled bool // A check was answered: the reports the CSMS held while this service was down have had time to arrive
	seen    map[chargepoints.StationKey]sighting

	lastCompared atomic.Int64 // Unix seconds, 0: never
}

// LastCompared returns when the stations were last compared with the ones the CSMS have connected (zero: not since this
// service started). While it doesn't advance, a station shown as connected may not be.
func (c *Checker) LastCompared() time.Time {
	if seconds := c.lastCompared.Load(); seconds != 0 {
		return time.Unix(seconds, 0)
	}
	return time.Time{}
}

// New creates a checker. instances is how many CSMS the client asks, and streams returns how many are connected to the
// event stream: with more of them (a CSMS on a developer's PC), a station no one has connected could be on the other.
func New(client CSMS, instances int, streams func() int, stations Stations, log *slog.Logger) *Checker {
	return &Checker{csms: client, instances: instances, streams: streams, stations: stations, log: log, now: time.Now,
		seen: map[chargepoints.StationKey]sighting{}}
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

// check puts offline the stations that no CSMS has connected, and online the ones that one has. It puts none offline when
// a CSMS doesn't answer, started too recently or isn't among the ones asked, nor on the first check: a CSMS sends again
// within 30 seconds what it couldn't report while this service was down.
func (c *Checker) check(ctx context.Context) {
	asOf := c.now()
	instances, err := c.csms.Connections(ctx)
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

	connected := map[chargepoints.StationKey]bool{}
	started := map[string]time.Time{} // Of each CSMS
	var newest time.Time              // Of the CSMS that started last
	for _, instance := range instances {
		start := asOf.Add(-instance.Uptime)
		started[instance.Source] = start
		if start.After(newest) {
			newest = start
		}
		for _, s := range instance.Stations {
			key := chargepoints.StationKey{PoolCode: s.PoolCode, StationName: s.StationName}
			connected[key] = true
			c.seen[key] = sighting{source: instance.Source, at: asOf}
		}
	}

	back, err := c.stations.ConnectPresent(ctx, connected, asOf)
	for _, s := range back {
		c.log.Info("Presence: station put online, a CSMS has it connected", "pool_code", s.PoolCode, "station", s.StationName)
	}
	if err != nil {
		c.log.Error("Presence: putting a station online failed", "error", err)
	}
	first := !c.settled
	c.settled = true
	if first || asOf.Sub(newest) < reconnectTime || c.streams() > c.instances {
		return
	}

	disconnected, err := c.stations.DisconnectAbsent(ctx, connected, asOf, func(key chargepoints.StationKey) time.Time {
		last, ok := c.seen[key]
		switch {
		case ok && started[last.source].After(last.at):
			return started[last.source]
		case !ok && asOf.Sub(newest) < recentRestart:
			return newest
		}
		return time.Time{}
	})
	for _, s := range disconnected {
		c.log.Warn("Presence: station put offline, no CSMS has it connected", "pool_code", s.PoolCode, "station", s.StationName)
	}
	if err != nil {
		c.log.Error("Presence: putting a station offline failed", "error", err)
		return
	}
	c.lastCompared.Store(asOf.Unix())
}

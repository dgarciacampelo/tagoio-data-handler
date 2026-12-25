// This file holds the outages of the stations: the times a station was disconnected from its CSMS, and the faults its
// connectors reported. The store writes them together with the state they come from (UpsertStationConnection and
// UpsertConnectorStatus), so the history can't disagree with the current state.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Kinds of outage.
const (
	OutageOffline = "OFFLINE" // The station isn't connected to its CSMS
	OutageFault   = "FAULTED" // A connector (0: the station itself) reports a fault
)

// Causes of an outage, as far as this service can tell.
const (
	CauseReported    = "REPORTED"     // The CSMS or the station reported it
	CauseUnreported  = "UNREPORTED"   // Found by asking the CSMS (internal/presence): no one reported the drop
	CauseCSMSRestart = "CSMS_RESTART" // The CSMS restarted, and the station hadn't come back when it was asked
	CauseUnknown     = "UNKNOWN"      // It was already going on when it was first recorded: it started before
)

// Connection and connector states an outage depends on, as chargepoints stores them.
const (
	stateOffline      = "Offline"
	statusFaulted     = "Faulted"
	statusUnavailable = "Unavailable"
)

// Outage is a time a station was disconnected, or a connector faulted.
type Outage struct {
	Kind        string
	PoolCode    int
	StationName string
	ConnectorID int // 0 for a disconnection
	Start       time.Time
	End         time.Time // Zero while it goes on
	ErrorCode   string    // OCPP error code of a fault
	Cause       string
}

// migrateOutages adds the history of outages; reconcileOutages adds the ones going on. outage_recording keeps when it
// started, as nothing is known of the time before.
func migrateOutages(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE station_outage(
			id INTEGER PRIMARY KEY,
			kind TEXT NOT NULL,
			pool_code INTEGER NOT NULL,
			station_name TEXT NOT NULL,
			connector_id INTEGER NOT NULL DEFAULT 0,
			started_at TEXT NOT NULL,
			ended_at TEXT,
			error_code TEXT NOT NULL DEFAULT '',
			cause TEXT NOT NULL,
			is_modified INTEGER NOT NULL DEFAULT 1)`,
		`CREATE UNIQUE INDEX idx_station_outage_open ON station_outage (kind, pool_code, station_name, connector_id)
			WHERE ended_at IS NULL`,
		`CREATE INDEX idx_station_outage_ended ON station_outage (ended_at)`,
		`CREATE TABLE outage_recording(started_at TEXT NOT NULL)`,
		`INSERT INTO outage_recording VALUES (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// reconcileOutages makes the open outages match the stored state, at every start: on the first one it adds the outages
// already going on, and later it only changes something when an older version, which doesn't record them, ran in between.
func (s *Store) reconcileOutages(ctx context.Context, now time.Time) error {
	at := sql.Named("now", formatTime(now))
	offline, faulted, unavailable := sql.Named("offline", stateOffline), sql.Named("faulted", statusFaulted), sql.Named("unavailable", statusUnavailable)
	statements := []struct {
		query string
		args  []any
	}{
		{`UPDATE station_outage AS o SET is_modified = 1, ended_at = max(o.started_at, coalesce((
				SELECT nullif(c.since, '') FROM station_connection c
				WHERE c.pool_code = o.pool_code AND c.station_name = o.station_name), @now))
			WHERE o.ended_at IS NULL AND o.kind = 'OFFLINE' AND NOT EXISTS (
				SELECT 1 FROM station_connection c
				WHERE c.pool_code = o.pool_code AND c.station_name = o.station_name AND c.state = @offline)`, []any{at, offline}},
		{`INSERT INTO station_outage (kind, pool_code, station_name, started_at, cause)
			SELECT 'OFFLINE', pool_code, station_name, coalesce(nullif(since, ''), @now), iif(since = '', 'UNKNOWN', 'UNREPORTED')
			FROM station_connection WHERE state = @offline ON CONFLICT DO NOTHING`, []any{at, offline}},
		// A connector of an offline station shows as unavailable while its fault goes on
		{`UPDATE station_outage AS o SET is_modified = 1, ended_at = max(o.started_at, @now)
			WHERE o.ended_at IS NULL AND o.kind = 'FAULTED' AND NOT EXISTS (
				SELECT 1 FROM connector_status c
				WHERE c.pool_code = o.pool_code AND c.station_name = o.station_name AND c.connector_id = o.connector_id
					AND c.charge_point_status IN (@faulted, @unavailable))`, []any{at, faulted, unavailable}},
		{`INSERT INTO station_outage (kind, pool_code, station_name, connector_id, started_at, cause)
			SELECT 'FAULTED', pool_code, station_name, connector_id, @now, 'UNKNOWN'
			FROM connector_status WHERE charge_point_status = @faulted ON CONFLICT DO NOTHING`, []any{at, faulted}},
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: reconciling the outages: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement.query, statement.args...); err != nil {
			return fmt.Errorf("store: reconciling the outages: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: reconciling the outages: %w", err)
	}
	return nil
}

// openOutage starts an outage. When the same one is already open, it only takes the error code it lacked.
func openOutage(ctx context.Context, tx *sql.Tx, o Outage) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO station_outage
			(kind, pool_code, station_name, connector_id, started_at, error_code, cause)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, pool_code, station_name, connector_id) WHERE ended_at IS NULL
		DO UPDATE SET error_code = excluded.error_code, is_modified = 1 WHERE error_code = '' AND excluded.error_code <> ''`,
		o.Kind, o.PoolCode, o.StationName, o.ConnectorID, formatTime(o.Start), o.ErrorCode, o.Cause)
	return err
}

// closeOutage ends an open outage, if there is one.
func closeOutage(ctx context.Context, tx *sql.Tx, kind string, poolCode int, stationName string, connectorID int, at time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE station_outage SET ended_at = max(started_at, ?), is_modified = 1
		WHERE kind = ? AND pool_code = ? AND station_name = ? AND connector_id = ? AND ended_at IS NULL`,
		formatTime(at), kind, poolCode, stationName, connectorID)
	return err
}

const outageColumns = "kind, pool_code, station_name, connector_id, started_at, ended_at, error_code, cause"

// OpenOutages returns the outages going on now, the oldest first.
func (s *Store) OpenOutages(ctx context.Context) ([]Outage, error) {
	return s.outages(ctx, "SELECT "+outageColumns+" FROM station_outage WHERE ended_at IS NULL ORDER BY started_at, id")
}

// Outages returns the outages that were going on at some time from since to until, the oldest first. poolCode 0 means
// every pool.
func (s *Store) Outages(ctx context.Context, since, until time.Time, poolCode int) ([]Outage, error) {
	return s.outages(ctx, "SELECT "+outageColumns+` FROM station_outage
		WHERE (ended_at IS NULL OR ended_at > ?) AND started_at < ? AND (? = 0 OR pool_code = ?)
		ORDER BY started_at, id`, formatTime(since), formatTime(until), poolCode, poolCode)
}

func (s *Store) outages(ctx context.Context, query string, args ...any) ([]Outage, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: listing outages: %w", err)
	}
	defer rows.Close()

	var outages []Outage
	for rows.Next() {
		var o Outage
		var start string
		var end sql.NullString
		if err := rows.Scan(&o.Kind, &o.PoolCode, &o.StationName, &o.ConnectorID, &start, &end, &o.ErrorCode, &o.Cause); err != nil {
			return nil, fmt.Errorf("store: reading outage: %w", err)
		}
		if o.Start, err = time.Parse(time.RFC3339, start); err != nil {
			return nil, fmt.Errorf("store: start of an outage of %d/%s: %w", o.PoolCode, o.StationName, err)
		}
		if end.Valid {
			if o.End, err = time.Parse(time.RFC3339, end.String); err != nil {
				return nil, fmt.Errorf("store: end of an outage of %d/%s: %w", o.PoolCode, o.StationName, err)
			}
		}
		outages = append(outages, o)
	}
	return outages, rows.Err()
}

// OutagesRecordedSince returns when the outages started to be recorded.
func (s *Store) OutagesRecordedSince(ctx context.Context) (time.Time, error) {
	var started string
	err := s.db.QueryRowContext(ctx, "SELECT started_at FROM outage_recording").Scan(&started)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, ErrNotFound
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("store: reading the start of the outages: %w", err)
	}
	return time.Parse(time.RFC3339, started)
}

// formatTime writes an instant so that the texts sort like the instants.
func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

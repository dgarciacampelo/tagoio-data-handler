// This file holds the station profiles (number of connectors), the last known status of every connector and the last
// known connection of every station.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ConnectorStatus is the last known OCPP status of a connector.
type ConnectorStatus struct {
	PoolCode    int
	StationName string
	ConnectorID int
	Status      string

	// For the history of outages, when the status is stored; not read back.
	At        time.Time // When it was reported
	ErrorCode string    // OCPP error code
	Offline   bool      // The status only says that the station is offline: a fault of the connector goes on
}

// StationConnectorCount returns the number of connectors of a station (ok is false when the station is unknown).
func (s *Store) StationConnectorCount(ctx context.Context, stationName string) (noc int, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT noc FROM station_config WHERE station_name = ?", stationName).Scan(&noc)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("store: reading connectors of station %s: %w", stationName, err)
	}
	return noc, true, nil
}

// RegisterConnector records a station the first time one of its connectors reports, and raises its number of
// connectors when a higher connector ID shows up (connector 0, the station itself, never counts).
func (s *Store) RegisterConnector(ctx context.Context, poolCode int, stationName string, connectorID int) error {
	noc := max(connectorID, 1)
	_, err := s.db.ExecContext(ctx, `INSERT INTO station_config (station_name, pool_code, noc, is_modified)
		VALUES (?, ?, ?, 1)
		ON CONFLICT(station_name) DO UPDATE SET noc = excluded.noc, is_modified = 1
		WHERE excluded.noc > station_config.noc`,
		stationName, poolCode, noc)
	if err != nil {
		return fmt.Errorf("store: registering station %d/%s: %w", poolCode, stationName, err)
	}
	return nil
}

// DeleteStation removes a station profile, its connector statuses and its connection; it reports whether the profile
// existed. Its outages stay in the history, and the open ones end at that time.
func (s *Store) DeleteStation(ctx context.Context, poolCode int, stationName string, at time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("store: deleting station %d/%s: %w", poolCode, stationName, err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, "DELETE FROM station_config WHERE pool_code = ? AND station_name = ?", poolCode, stationName)
	if err != nil {
		return false, fmt.Errorf("store: deleting station %d/%s: %w", poolCode, stationName, err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM connector_status WHERE pool_code = ? AND station_name = ?", poolCode, stationName); err != nil {
		return false, fmt.Errorf("store: deleting connector statuses of %d/%s: %w", poolCode, stationName, err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM station_connection WHERE pool_code = ? AND station_name = ?", poolCode, stationName); err != nil {
		return false, fmt.Errorf("store: deleting the connection of %d/%s: %w", poolCode, stationName, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE station_outage SET ended_at = max(started_at, ?), is_modified = 1
		WHERE pool_code = ? AND station_name = ? AND ended_at IS NULL`, formatTime(at), poolCode, stationName); err != nil {
		return false, fmt.Errorf("store: ending the outages of %d/%s: %w", poolCode, stationName, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("store: deleting station %d/%s: %w", poolCode, stationName, err)
	}
	deleted, _ := result.RowsAffected()
	return deleted > 0, nil
}

// UpsertConnectorStatus stores the last known status of a connector, and starts or ends its fault in the history.
func (s *Store) UpsertConnectorStatus(ctx context.Context, c ConnectorStatus) error {
	fail := func(err error) error {
		return fmt.Errorf("store: upserting status of %d/%s/%d: %w", c.PoolCode, c.StationName, c.ConnectorID, err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `INSERT INTO connector_status (pool_code, station_name, connector_id, charge_point_status, is_modified)
		VALUES (?, ?, ?, ?, 1)
		ON CONFLICT(pool_code, station_name, connector_id)
		DO UPDATE SET charge_point_status = excluded.charge_point_status, is_modified = 1`,
		c.PoolCode, c.StationName, c.ConnectorID, c.Status)
	if err != nil {
		return fail(err)
	}
	switch {
	case c.Status == statusFaulted:
		err = openOutage(ctx, tx, Outage{Kind: OutageFault, PoolCode: c.PoolCode, StationName: c.StationName,
			ConnectorID: c.ConnectorID, Start: c.At, ErrorCode: c.ErrorCode, Cause: CauseReported})
	case !c.Offline:
		err = closeOutage(ctx, tx, OutageFault, c.PoolCode, c.StationName, c.ConnectorID, c.At)
	}
	if err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return nil
}

// ConnectorStatuses returns every stored connector status, to rebuild the in-memory state at startup.
func (s *Store) ConnectorStatuses(ctx context.Context) ([]ConnectorStatus, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pool_code, station_name, connector_id, charge_point_status
		FROM connector_status ORDER BY pool_code, station_name, connector_id`)
	if err != nil {
		return nil, fmt.Errorf("store: listing connector statuses: %w", err)
	}
	defer rows.Close()

	var statuses []ConnectorStatus
	for rows.Next() {
		var c ConnectorStatus
		if err := rows.Scan(&c.PoolCode, &c.StationName, &c.ConnectorID, &c.Status); err != nil {
			return nil, fmt.Errorf("store: reading connector status: %w", err)
		}
		statuses = append(statuses, c)
	}
	return statuses, rows.Err()
}

// StationConnection is the last known connection of a station to its CSMS.
type StationConnection struct {
	PoolCode        int
	StationName     string
	State           string    // As the CSMS reports it: Online, Booting or Offline
	Since           time.Time // When it changed to State; zero when unknown (before the connections were stored)
	PublicDashboard bool      // Whether the station has a public TagoIO dashboard, as last reported
	Cause           string    // Why it is offline, for the history of outages; not read back
}

// migrateStationConnections adds the connection of each station, which was only kept in memory: after a restart every
// station showed as online. The known stations take the one their statuses imply: a station that goes offline has
// every connector set to Unavailable.
func migrateStationConnections(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE station_connection(
			pool_code INTEGER NOT NULL,
			station_name TEXT NOT NULL,
			state TEXT NOT NULL,
			since TEXT NOT NULL DEFAULT '',
			public_dashboard INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (pool_code, station_name))`,
		`INSERT INTO station_connection (pool_code, station_name, state)
		SELECT pool_code, station_name, CASE WHEN MIN(charge_point_status = 'Unavailable') = 1 THEN 'Offline' ELSE 'Online' END
		FROM connector_status GROUP BY pool_code, station_name`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// UpsertStationConnection stores the connection of a station, and starts or ends its outage in the history. Since is only
// taken when the state changes, so a station that reports the same connection again keeps the moment it started.
func (s *Store) UpsertStationConnection(ctx context.Context, c StationConnection) error {
	fail := func(err error) error {
		return fmt.Errorf("store: upserting the connection of %d/%s: %w", c.PoolCode, c.StationName, err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = tx.Rollback() }()

	var state string
	var publicDashboard bool
	err = tx.QueryRowContext(ctx, "SELECT state, public_dashboard FROM station_connection WHERE pool_code = ? AND station_name = ?",
		c.PoolCode, c.StationName).Scan(&state, &publicDashboard)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fail(err)
	}
	if state == c.State && publicDashboard == c.PublicDashboard {
		return nil
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO station_connection (pool_code, station_name, state, since, public_dashboard)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(pool_code, station_name) DO UPDATE SET
			since = CASE WHEN state = excluded.state THEN since ELSE excluded.since END,
			state = excluded.state, public_dashboard = excluded.public_dashboard`,
		c.PoolCode, c.StationName, c.State, formatTime(c.Since), c.PublicDashboard)
	if err != nil {
		return fail(err)
	}
	if state != c.State {
		if c.State == stateOffline {
			err = openOutage(ctx, tx, Outage{Kind: OutageOffline, PoolCode: c.PoolCode, StationName: c.StationName, Start: c.Since, Cause: c.Cause})
		} else {
			err = closeOutage(ctx, tx, OutageOffline, c.PoolCode, c.StationName, 0, c.Since)
		}
		if err != nil {
			return fail(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return nil
}

// StationConnections returns the stored connection of every station, to rebuild the in-memory state at startup.
func (s *Store) StationConnections(ctx context.Context) ([]StationConnection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pool_code, station_name, state, since, public_dashboard
		FROM station_connection ORDER BY pool_code, station_name`)
	if err != nil {
		return nil, fmt.Errorf("store: listing station connections: %w", err)
	}
	defer rows.Close()

	var connections []StationConnection
	for rows.Next() {
		var c StationConnection
		var since string
		if err := rows.Scan(&c.PoolCode, &c.StationName, &c.State, &since, &c.PublicDashboard); err != nil {
			return nil, fmt.Errorf("store: reading station connection: %w", err)
		}
		if since != "" {
			if c.Since, err = time.Parse(time.RFC3339, since); err != nil {
				return nil, fmt.Errorf("store: connection of %d/%s: %w", c.PoolCode, c.StationName, err)
			}
		}
		connections = append(connections, c)
	}
	return connections, rows.Err()
}

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestStationConnectionsMigrationTakesTheStateOfTheStatuses(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v5.sqlite3")

	// A version 5 database: the connections aren't stored. OFF went offline, which sets all its connectors to
	// Unavailable; HALF has a connector out of service.
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DROP TABLE station_connection; DROP TABLE station_outage; DROP TABLE outage_recording;
		INSERT INTO connector_status (pool_code, station_name, connector_id, charge_point_status)
		VALUES (1, 'OFF', 0, 'Unavailable'), (1, 'OFF', 1, 'Unavailable'), (1, 'HALF', 0, 'Available'),
			(1, 'HALF', 1, 'Unavailable'), (2, 'BUSY', 1, 'Charging');
		PRAGMA user_version = 5;`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	connections, err := s.StationConnections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, c := range connections {
		states[c.StationName] = c.State
		if !c.Since.IsZero() {
			t.Errorf("%s is in its state since %v; want unknown", c.StationName, c.Since)
		}
	}
	if len(states) != 3 || states["OFF"] != "Offline" || states["HALF"] != "Online" || states["BUSY"] != "Online" {
		t.Fatalf("connections = %v; want OFF offline, HALF and BUSY online", states)
	}
}

func TestStationConnectionKeepsWhenItsStateStarted(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "test.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	start := time.Date(2026, 12, 24, 4, 30, 57, 0, time.UTC)
	upsert := func(state string, since time.Time, public bool) {
		t.Helper()
		if err := s.UpsertStationConnection(ctx, StationConnection{PoolCode: 1, StationName: "ST1", State: state, Since: since, PublicDashboard: public}); err != nil {
			t.Fatal(err)
		}
	}
	want := func(state string, since time.Time, public bool) {
		t.Helper()
		connections, err := s.StationConnections(ctx)
		if err != nil || len(connections) != 1 {
			t.Fatalf("StationConnections = %+v, %v; want one", connections, err)
		}
		if c := connections[0]; c.State != state || !c.Since.Equal(since) || c.PublicDashboard != public {
			t.Fatalf("connection = %+v; want %s since %v, public dashboard %v", c, state, since, public)
		}
	}

	upsert("Online", start, false)
	upsert("Online", start.Add(time.Hour), true) // The same state: only the dashboard flag changes
	want("Online", start, true)
	upsert("Offline", start.Add(2*time.Hour), true)
	want("Offline", start.Add(2*time.Hour), true)

	if _, err := s.DeleteStation(ctx, 1, "ST1", start.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if connections, err := s.StationConnections(ctx); err != nil || len(connections) != 0 {
		t.Fatalf("connections of a deleted station = %+v, %v", connections, err)
	}
}

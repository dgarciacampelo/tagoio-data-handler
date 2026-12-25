package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// rewrite changes a closed database file as another version would, and opens it again.
func rewrite(t *testing.T, path, statements string) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(statements); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// openByStation returns the open outages, as "<kind> <station>/<connector>".
func openByStation(t *testing.T, s *Store) map[string]Outage {
	t.Helper()
	outages, err := s.OpenOutages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	open := map[string]Outage{}
	for _, o := range outages {
		open[fmt.Sprintf("%s %s/%d", o.Kind, o.StationName, o.ConnectorID)] = o
	}
	return open
}

func TestOutagesMigrationTakesTheOnesGoingOn(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v6.sqlite3")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	before := time.Now().Add(-time.Second)
	s = rewrite(t, path, `DROP TABLE station_outage; DROP TABLE outage_recording;
		INSERT INTO station_connection (pool_code, station_name, state, since)
		VALUES (1, 'KNOWN', 'Offline', '2026-11-24T08:00:00Z'), (1, 'UNKNOWN', 'Offline', ''), (1, 'UP', 'Online', '2026-11-24T08:00:00Z');
		INSERT INTO connector_status (pool_code, station_name, connector_id, charge_point_status)
		VALUES (1, 'UP', 1, 'Available'), (1, 'UP', 2, 'Faulted');
		PRAGMA user_version = 6;`)

	recordedSince, err := s.OutagesRecordedSince(ctx)
	if err != nil || recordedSince.Before(before) || recordedSince.After(time.Now()) {
		t.Fatalf("OutagesRecordedSince = %v, %v; want now", recordedSince, err)
	}
	open := openByStation(t, s)
	known, unknown, fault := open["OFFLINE KNOWN/0"], open["OFFLINE UNKNOWN/0"], open["FAULTED UP/2"]
	if len(open) != 3 || !known.Start.Equal(time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)) || known.Cause != CauseUnreported ||
		unknown.Start.Before(before) || unknown.Cause != CauseUnknown || fault.Start.Before(before) || fault.Cause != CauseUnknown {
		t.Fatalf("open outages = %+v; want KNOWN since November, and UNKNOWN and connector 2 of UP since before now", open)
	}

	// The fault reported again brings its error code
	for _, code := range []string{"GroundFailure", "OtherError"} {
		if err := s.UpsertConnectorStatus(ctx, ConnectorStatus{PoolCode: 1, StationName: "UP", ConnectorID: 2, Status: "Faulted", At: time.Now(), ErrorCode: code}); err != nil {
			t.Fatal(err)
		}
	}
	if got := openByStation(t, s)["FAULTED UP/2"]; got.ErrorCode != "GroundFailure" || !got.Start.Equal(fault.Start) {
		t.Errorf("fault reported again = %+v; want the same one with its first error code", got)
	}
}

func TestOutagesFollowTheStateAnOlderVersionLeft(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "rollback.sqlite3")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	for _, station := range []string{"BACK", "STILL"} {
		if err := s.UpsertStationConnection(ctx, StationConnection{PoolCode: 1, StationName: station, State: "Offline", Since: start}); err != nil {
			t.Fatal(err)
		}
		if err := s.UpsertConnectorStatus(ctx, ConnectorStatus{PoolCode: 1, StationName: station, ConnectorID: 1, Status: "Faulted", At: start}); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.Close()

	// The version before the outages runs for a while: BACK comes back, and NEW drops
	s = rewrite(t, path, `UPDATE station_connection SET state = 'Online', since = '2026-11-25T12:00:00Z' WHERE station_name = 'BACK';
		UPDATE connector_status SET charge_point_status = 'Available' WHERE station_name = 'BACK';
		UPDATE connector_status SET charge_point_status = 'Unavailable' WHERE station_name = 'STILL';
		INSERT INTO station_connection (pool_code, station_name, state, since) VALUES (1, 'NEW', 'Offline', '2026-11-25T13:00:00Z');`)

	open := openByStation(t, s)
	if len(open) != 3 || !open["OFFLINE STILL/0"].Start.Equal(start) || !open["FAULTED STILL/1"].Start.Equal(start) ||
		!open["OFFLINE NEW/0"].Start.Equal(start.Add(3*time.Hour)) {
		t.Errorf("open outages = %+v; want those of STILL, unchanged, and NEW", open)
	}
	outages, err := s.Outages(ctx, start, start.Add(24*time.Hour), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range outages {
		if o.StationName == "BACK" && o.Kind == OutageOffline && !o.End.Equal(start.Add(2*time.Hour)) {
			t.Errorf("BACK was offline until %v; want until it came back", o.End)
		}
	}
}

func TestOutagesOverlapThePeriodAsked(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	day := func(n int) time.Time { return time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC) }
	connection := func(poolCode int, station, state string, at time.Time) {
		t.Helper()
		if err := s.UpsertStationConnection(ctx, StationConnection{PoolCode: poolCode, StationName: station, State: state, Since: at, Cause: CauseReported}); err != nil {
			t.Fatal(err)
		}
	}
	connection(1, "BEFORE", "Offline", day(1))
	connection(1, "BEFORE", "Online", day(2))
	connection(1, "ACROSS", "Offline", day(1))
	connection(1, "ACROSS", "Booting", day(6)) // It is connected again
	connection(1, "ACROSS", "Online", day(7))
	connection(2, "OPEN", "Offline", day(5))
	connection(2, "OPEN", "Offline", day(6)) // Reported again
	connection(2, "AFTER", "Offline", day(20))

	names := func(poolCode int) string {
		t.Helper()
		outages, err := s.Outages(ctx, day(3), day(10), poolCode)
		if err != nil {
			t.Fatal(err)
		}
		text := ""
		for _, o := range outages {
			text += o.StationName + " " + o.Start.Format("02") + "-"
			if !o.End.IsZero() {
				text += o.End.Format("02")
			}
			text += ";"
		}
		return text
	}
	if got := names(0); got != "ACROSS 01-06;OPEN 05-;" {
		t.Errorf("outages of every pool = %q", got)
	}
	if got := names(2); got != "OPEN 05-;" {
		t.Errorf("outages of pool 2 = %q", got)
	}
}

func TestDeletingAStationEndsItsOutagesAndKeepsThem(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	if err := s.UpsertConnectorStatus(ctx, ConnectorStatus{PoolCode: 1, StationName: "ST1", ConnectorID: 2, Status: "Faulted", At: start, ErrorCode: "GroundFailure"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertStationConnection(ctx, StationConnection{PoolCode: 1, StationName: "ST1", State: "Offline", Since: start}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.DeleteStation(ctx, 1, "ST1", start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	outages, err := s.Outages(ctx, start, start.Add(2*time.Hour), 0)
	if err != nil || len(outages) != 2 || !outages[0].End.Equal(start.Add(time.Hour)) || !outages[1].End.Equal(start.Add(time.Hour)) {
		t.Errorf("Outages = %+v, %v; want both ended an hour later", outages, err)
	}
}

func TestAnOutageCallsForABackup(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	if err := s.UpsertStationConnection(ctx, StationConnection{PoolCode: 1, StationName: "ST1", State: "Offline", Since: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PendingBackupRows(ctx); err != nil || n != 1 {
		t.Errorf("PendingBackupRows = %d, %v; want the outage", n, err)
	}
}

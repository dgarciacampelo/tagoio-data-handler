package store

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.sqlite3"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestDevices(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	if _, ok, err := s.MaxPoolCode(ctx); err != nil || ok {
		t.Fatalf("MaxPoolCode on empty store = ok %v, err %v; want no code", ok, err)
	}
	for _, d := range []Device{{261001, "dev-a", "tok-a"}, {261002, "dev-b", "tok-b"}, {261001, "dev-a", "tok-new"}} {
		if err := s.UpsertDevice(ctx, d); err != nil {
			t.Fatalf("UpsertDevice: %v", err)
		}
	}

	devices, err := s.Devices(ctx)
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	if len(devices) != 2 || devices[0].Token != "tok-new" {
		t.Fatalf("Devices = %+v; want 2 devices, the first one with the replaced token", devices)
	}
	if code, ok, _ := s.MaxPoolCode(ctx); !ok || code != 261002 {
		t.Fatalf("MaxPoolCode = %d, %v; want 261002", code, ok)
	}
	if code, err := s.PoolCodeByDeviceID(ctx, "dev-b"); err != nil || code != 261002 {
		t.Fatalf("PoolCodeByDeviceID = %d, %v; want 261002", code, err)
	}
	if _, err := s.PoolCodeByDeviceID(ctx, "missing"); err != ErrNotFound {
		t.Fatalf("PoolCodeByDeviceID(missing) error = %v; want ErrNotFound", err)
	}
}

func TestRegisterConnectorRaisesConnectorCount(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	steps := []struct {
		connectorID int
		wantNOC     int
	}{
		{0, 1}, // The station itself registers it with one connector
		{2, 2},
		{1, 2}, // A lower connector never lowers the count
	}
	for _, step := range steps {
		if err := s.RegisterConnector(ctx, 261001, "ST1", step.connectorID); err != nil {
			t.Fatalf("RegisterConnector(%d): %v", step.connectorID, err)
		}
		noc, ok, err := s.StationConnectorCount(ctx, "ST1")
		if err != nil || !ok || noc != step.wantNOC {
			t.Fatalf("after connector %d: noc = %d (ok %v, err %v); want %d", step.connectorID, noc, ok, err, step.wantNOC)
		}
	}

	if err := s.UpsertConnectorStatus(ctx, ConnectorStatus{PoolCode: 261001, StationName: "ST1", ConnectorID: 1, Status: "Charging", At: time.Now()}); err != nil {
		t.Fatalf("UpsertConnectorStatus: %v", err)
	}
	deleted, err := s.DeleteStation(ctx, 261001, "ST1", time.Now())
	if err != nil || !deleted {
		t.Fatalf("DeleteStation = %v, %v; want true", deleted, err)
	}
	statuses, _ := s.ConnectorStatuses(ctx)
	if len(statuses) != 0 {
		t.Fatalf("connector statuses after delete = %+v; want none", statuses)
	}
}

func TestInsertSessionRejectsDuplicates(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	record := SessionRecord{PoolCode: 261001, StationName: "ST1", ConnectorID: 1, TransactionID: 42, CardAlias: "CARD",
		StartDate: "22/10/2026", TimeBand: "10:00 - 11:00", StartMeterValue: 1000, LastMeterValue: 6000, Cost: 2.5}
	if inserted, err := s.InsertSession(ctx, record); err != nil || !inserted {
		t.Fatalf("first InsertSession = %v, %v; want inserted", inserted, err)
	}
	if inserted, err := s.InsertSession(ctx, record); err != nil || inserted {
		t.Fatalf("repeated InsertSession = %v, %v; want ignored without error", inserted, err)
	}

	recent, err := s.RecentSessions(ctx, 261001, 10)
	if err != nil || len(recent) != 1 {
		t.Fatalf("RecentSessions = %+v, %v; want the session once", recent, err)
	}
	summary, err := s.Session(ctx, recent[0].ID)
	if err != nil || summary.TransactionID != 42 || summary.TotalEnergyKWh != 5 {
		t.Fatalf("Session = %+v, %v; want transaction 42 with 5 kWh", summary, err)
	}
	if _, err := s.Session(ctx, recent[0].ID+1); err != ErrNotFound {
		t.Fatalf("Session(missing) error = %v; want ErrNotFound", err)
	}
	recent, err = s.RecentSessions(ctx, 261002, 10)
	if err != nil || len(recent) != 0 {
		t.Fatalf("RecentSessions(other pool) = %+v, %v; want none", recent, err)
	}
}

func TestSessionsSharingATransactionIDStayApart(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	// Two charge points (of two pools, as with two Central Systems) that both reach transaction 7783.
	points := []SessionRecord{
		{PoolCode: 261001, StationName: "ST1", ConnectorID: 1, StartMeterValue: 1000, LastMeterValue: 2000},
		{PoolCode: 261002, StationName: "ST7", ConnectorID: 2, StartMeterValue: 5000, LastMeterValue: 9000},
	}
	for _, p := range points {
		p.TransactionID, p.CardAlias, p.StartDate, p.TimeBand = 7783, "CARD", "22/10/2026", "10:00 - 11:00"
		if _, err := s.InsertSession(ctx, p); err != nil {
			t.Fatal(err)
		}
		for _, ts := range []string{"2026-10-22T10:00:00Z", "2026-10-22T10:01:00Z"} {
			err := s.InsertTelemetry(ctx, TelemetryRecord{PoolCode: p.PoolCode, StationName: p.StationName,
				ConnectorID: p.ConnectorID, TransactionID: 7783, Timestamp: ts, MeterValue: p.LastMeterValue, CurrentTariffBand: "Flat"})
			if err != nil {
				t.Fatalf("InsertTelemetry: %v", err)
			}
		}
	}

	sessions, err := s.RecentSessions(ctx, 0, 10)
	if err != nil || len(sessions) != 2 || sessions[0].ID == sessions[1].ID {
		t.Fatalf("RecentSessions = %+v, %v; want two sessions with distinct ids", sessions, err)
	}
	for _, p := range points {
		telemetry, err := s.SessionTelemetry(ctx, p.PoolCode, p.StationName, p.ConnectorID, 7783)
		if err != nil || len(telemetry) != 2 {
			t.Fatalf("SessionTelemetry(%s) = %d rows, %v; want its own 2 rows", p.StationName, len(telemetry), err)
		}
		for _, row := range telemetry {
			if row.MeterValue != p.LastMeterValue {
				t.Fatalf("SessionTelemetry(%s) has a meter value of the other charge point: %+v", p.StationName, row)
			}
		}
	}
}

func TestPurgeTelemetryAcceptsISOTimestamps(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	for _, ts := range []string{"2020-01-01T10:00:00Z", "2099-01-01T10:00:00.123+00:00"} {
		if err := s.InsertTelemetry(ctx, TelemetryRecord{TransactionID: 1, Timestamp: ts, CurrentTariffBand: "Flat"}); err != nil {
			t.Fatalf("InsertTelemetry: %v", err)
		}
	}
	deleted, remaining, err := s.PurgeTelemetry(ctx, 120)
	if err != nil || deleted != 1 || remaining != 1 {
		t.Fatalf("PurgeTelemetry = %d deleted, %d remaining, %v; want 1 and 1", deleted, remaining, err)
	}
}

func TestBackupFlags(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	if err := s.UpsertDevice(ctx, Device{261001, "dev-a", "tok-a"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.PendingBackupRows(ctx); n != 1 {
		t.Fatalf("pending rows = %d; want 1", n)
	}

	dest := filepath.Join(t.TempDir(), "snapshot.sqlite3")
	if err := s.Snapshot(ctx, dest); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	// A change made while the backup is written must stay pending after it succeeds.
	if err := s.UpsertDevice(ctx, Device{261002, "dev-b", "tok-b"}); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishBackup(ctx, true); err != nil {
		t.Fatalf("FinishBackup: %v", err)
	}
	if n, _ := s.PendingBackupRows(ctx); n != 1 {
		t.Fatalf("pending rows after the backup = %d; want 1 (the row changed while it was written)", n)
	}

	snapshot, err := Open(ctx, dest)
	if err != nil {
		t.Fatalf("opening snapshot: %v", err)
	}
	defer snapshot.Close()
	if devices, _ := snapshot.Devices(ctx); len(devices) != 1 {
		t.Fatalf("snapshot devices = %+v; want the one device stored before the snapshot", devices)
	}
}

func TestBaselineMigrationKeepsHistoryAndRemovesDuplicates(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.sqlite3")

	// A legacy database: old history columns and no unique index, with one duplicated session.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE charging_session_history(
			created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, pool_code INTEGER NOT NULL, station_name TEXT NOT NULL,
			connector_id INTEGER NOT NULL, transaction_id INTEGER NOT NULL DEFAULT 0, card_alias TEXT NOT NULL,
			start_date TEXT NOT NULL, time_band TEXT NOT NULL, start_meter_value INTEGER NOT NULL,
			last_meter_value INTEGER NOT NULL, cost REAL NOT NULL, is_modified INTEGER NOT NULL DEFAULT 1);
		INSERT INTO charging_session_history (pool_code, station_name, connector_id, transaction_id, card_alias,
			start_date, time_band, start_meter_value, last_meter_value, cost)
		VALUES (1, 'ST', 1, 7, 'A', 'd', 't', 0, 10, 1), (1, 'ST', 1, 7, 'A', 'd', 't', 0, 10, 1),
			(1, 'ST', 1, 8, 'A', 'd', 't', 10, 20, 1);`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	sessions, err := s.RecentSessions(ctx, 0, 10)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions after migration = %d, %v; want 2 (the duplicate removed, the rest kept)", len(sessions), err)
	}
}

func TestTelemetryMigrationTakesTheChargePointOfTheHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v1.sqlite3")

	// A version 1 database: telemetry without charge point. Transaction 1 belongs to one charge point, 2 to two of
	// them, and 3 is a session still in progress (no history yet).
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DROP TABLE payter_terminal_station; DROP TABLE payter_terminal; -- Added by later migrations
		DROP TABLE scheduled_job_run; DROP TABLE station_connection; DROP TABLE station_outage; DROP TABLE outage_recording;
		ALTER TABLE charging_session_history DROP COLUMN stop_motive;
		DROP TABLE charging_session_telemetry;
		CREATE TABLE charging_session_telemetry(transaction_id INTEGER NOT NULL, timestamp TEXT NOT NULL,
			meter_value INTEGER NOT NULL, power INTEGER NOT NULL, cost REAL NOT NULL, current_tariff_band TEXT NOT NULL,
			energy_off_peak INTEGER NOT NULL DEFAULT 0, energy_flat INTEGER NOT NULL DEFAULT 0,
			energy_peak INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (transaction_id, timestamp));
		INSERT INTO charging_session_telemetry (transaction_id, timestamp, meter_value, power, cost, current_tariff_band)
		VALUES (1, 't1', 0, 0, 0, 'Flat'), (2, 't1', 0, 0, 0, 'Flat'), (3, 't1', 0, 0, 0, 'Flat');
		INSERT INTO charging_session_history (pool_code, station_name, connector_id, transaction_id, card_alias,
			start_date, time_band, start_meter_value, last_meter_value, cost)
		VALUES (1, 'ST1', 1, 1, 'A', 'd', 't', 0, 10, 1), (1, 'ST1', 1, 2, 'A', 'd', 't', 10, 20, 1),
			(2, 'ST2', 1, 2, 'A', 'd', 't', 0, 10, 1);
		PRAGMA user_version = 1;`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	var unknown int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM charging_session_telemetry WHERE pool_code IS NULL`).Scan(&unknown); err != nil {
		t.Fatal(err)
	}
	if unknown != 2 {
		t.Fatalf("meter values without charge point = %d; want 2 (the shared transaction and the one in progress)", unknown)
	}
	if rows, _ := s.SessionTelemetry(ctx, 1, "ST1", 1, 1); len(rows) != 1 {
		t.Fatalf("telemetry of transaction 1 = %d rows; want 1 (charge point taken from the history)", len(rows))
	}
	if rows, _ := s.SessionTelemetry(ctx, 9, "OTHER", 1, 1); len(rows) != 0 {
		t.Fatalf("telemetry of transaction 1 on another charge point = %d rows; want none", len(rows))
	}
	// The session in progress goes on after the migration: its old and new meter values are exported together.
	if err := s.InsertTelemetry(ctx, TelemetryRecord{PoolCode: 3, StationName: "ST3", ConnectorID: 1, TransactionID: 3,
		Timestamp: "t2", CurrentTariffBand: "Flat"}); err != nil {
		t.Fatalf("InsertTelemetry: %v", err)
	}
	if rows, _ := s.SessionTelemetry(ctx, 3, "ST3", 1, 3); len(rows) != 2 {
		t.Fatalf("telemetry of the session in progress = %d rows; want 2 (before and after the migration)", len(rows))
	}
}

// TestOpenDatabaseCopy opens a copy of a real database (STORE_TEST_DB, never the original file) to check that the
// migrations accept it. It is skipped unless the variable is set.
func TestOpenDatabaseCopy(t *testing.T) {
	source := os.Getenv("STORE_TEST_DB")
	if source == "" {
		t.Skip("STORE_TEST_DB not set")
	}
	dest := filepath.Join(t.TempDir(), "copy.sqlite3")
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	_ = out.Close()

	ctx := context.Background()
	s, err := Open(ctx, dest)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	devices, err := s.Devices(ctx)
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	statuses, err := s.ConnectorStatuses(ctx)
	if err != nil {
		t.Fatalf("ConnectorStatuses: %v", err)
	}
	sessions, err := s.RecentSessions(ctx, 0, 1000)
	if err != nil {
		t.Fatalf("RecentSessions: %v", err)
	}
	t.Logf("devices %d, connector statuses %d, sessions %d", len(devices), len(statuses), len(sessions))
}

func TestStopMotiveMigrationKeepsTheHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v3.sqlite3")

	// A version 3 database, whose history has no stop motive yet, with a session in it
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DROP TABLE scheduled_job_run; DROP TABLE station_connection; DROP TABLE station_outage; DROP TABLE outage_recording; -- Added by later migrations
		ALTER TABLE charging_session_history DROP COLUMN stop_motive;
		INSERT INTO charging_session_history (pool_code, station_name, connector_id, transaction_id, card_alias,
			start_date, time_band, start_meter_value, last_meter_value, cost)
		VALUES (990001, 'ST1', 1, 4321, 'A', '04/11/2026', '19:00 - 19:30', 0, 3000, 1.05);
		PRAGMA user_version = 3;`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	old, err := s.SessionByKey(ctx, 990001, "ST1", 1, 4321)
	if err != nil || old.StopMotive != "" || old.TotalEnergyKWh != 3 {
		t.Fatalf("session stored before the migration = %+v, %v; want it unchanged, without stop motive", old, err)
	}

	_, err = s.InsertSession(ctx, SessionRecord{PoolCode: 990001, StationName: "ST2", ConnectorID: 1, TransactionID: 4321,
		CardAlias: "A", StartDate: "04/11/2026", TimeBand: "19:00 - 19:30", LastMeterValue: 9000, StopMotive: "USER"})
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := s.SessionsByTransaction(ctx, 4321, 10)
	if err != nil || len(sessions) != 2 || sessions[0].StationName != "ST2" || sessions[0].StopMotive != "USER" {
		t.Fatalf("SessionsByTransaction = %+v, %v; want ST2 (newest, USER) then ST1", sessions, err)
	}
	if _, err := s.SessionByKey(ctx, 990001, "ST3", 1, 4321); err != ErrNotFound {
		t.Errorf("SessionByKey of another charge point: %v; want ErrNotFound", err)
	}
}

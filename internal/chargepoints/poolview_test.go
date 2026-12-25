package chargepoints

import (
	"context"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/jsonx"
	"github.com/dgarciacampelo/tagoio-handler/internal/store"
)

func TestPoolViewTracksConnectionsStatusesAndSessions(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	update := func(station string, connector int, connection, status string) {
		t.Helper()
		if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 220001, StationName: station, ConnectorID: jsonx.Int(connector),
			ConnectionStatus: connection, ChargePointStatus: status}); err != nil {
			t.Fatal(err)
		}
	}
	update("B", 1, ConnectionOnline, "Available")
	update("A", 2, ConnectionOnline, "Available")
	update("A", 1, ConnectionOnline, "Available")
	update("OTHER", 1, ConnectionOnline, "Available")
	version := s.PoolVersion(220001)

	now = now.Add(5 * time.Minute)
	update("A", 1, ConnectionOnline, "Charging")
	if s.PoolVersion(220001) == version {
		t.Error("the pool version did not change with a status update")
	}
	if err := s.UpdateSession(ctx, SessionUpdate{PoolCode: 220001, StationName: "A", ConnectorID: 1, TransactionID: 9,
		Step: StepInProgress, LastMeterTS: "2026-11-23T11:05:00+01:00", Power: 7000}); err != nil {
		t.Fatal(err)
	}

	view := s.PoolView(220001)
	if len(view) != 3 || view[0].Name != "A" || view[1].Name != "B" {
		t.Fatalf("stations = %+v; want A, B, OTHER in order", view)
	}
	a := view[0]
	if len(a.Connectors) != 2 || a.Connectors[0].ID != 1 || a.Connectors[1].ID != 2 {
		t.Fatalf("connectors of A = %+v", a.Connectors)
	}
	if c := a.Connectors[0]; c.Status != StatusCharging || !c.Since.Equal(now) || c.Session == nil || c.Session.TransactionID != 9 {
		t.Errorf("A[1] = %+v; want charging since now, with its session", c)
	}
	if c := a.Connectors[1]; c.Session != nil || !c.Since.Equal(now.Add(-5*time.Minute)) {
		t.Errorf("A[2] = %+v; want no session, unchanged since the first update", c)
	}

	now = now.Add(time.Minute)
	update("B", 0, ConnectionOffline, "")
	view = s.PoolView(220001)
	if b := view[1]; b.Connection != ConnectionOffline || !b.ConnectionSince.Equal(now) || b.Connectors[0].Status != StatusUnavailable {
		t.Errorf("B after going offline = %+v", b)
	}
	if !s.HasStation(220001, "B") || s.HasStation(220001, "C") || s.HasStation(221006, "A") {
		t.Error("HasStation answers wrong")
	}
}

func TestARestartKeepsTheConnectionOfTheStations(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 24, 4, 30, 57, 0, time.UTC)
	s.now = func() time.Time { return start }
	for station, connection := range map[string]string{"OFF": ConnectionOffline, "ON": ConnectionOnline} {
		if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 220001, StationName: station, ConnectorID: 1,
			ConnectionStatus: connection, ChargePointStatus: "Available"}); err != nil {
			t.Fatal(err)
		}
	}

	restarted := New(db, &recordingBucket{}, s.log)
	if err := restarted.Load(ctx); err != nil {
		t.Fatal(err)
	}
	view := restarted.PoolView(220001)
	if len(view) != 2 {
		t.Fatalf("view after a restart = %+v", view)
	}
	if off := view[0]; off.Connection != ConnectionOffline || !off.ConnectionSince.Equal(start) || off.Connectors[0].Status != StatusUnavailable {
		t.Errorf("offline station after a restart = %+v; want offline since %v", off, start)
	}
	if on := view[1]; on.Connection != ConnectionOnline || !on.ConnectionSince.Equal(start) || on.Connectors[0].Status != StatusAvailable {
		t.Errorf("online station after a restart = %+v; want online since %v", on, start)
	}
}

// noRestart is a CSMS that didn't restart.
func noRestart(StationKey) time.Time { return time.Time{} }

func TestDisconnectAbsentPutsOfflineWhatNoCSMSHasConnected(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 24, 4, 0, 0, 0, time.UTC)
	now := start
	s.now = func() time.Time { return now }
	report := func(station string, connection string) {
		t.Helper()
		for id := range 3 {
			if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 221006, StationName: station, ConnectorID: jsonx.Int(id),
				ConnectionStatus: connection, ChargePointStatus: "Available", HasPublicDashboard: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, station := range []string{"GONE", "BACK", "HEARD"} {
		report(station, ConnectionOnline)
	}
	report("OFF", ConnectionOffline)

	// The service restarts, and so does the CSMS: GONE never comes back, and HEARD does while the CSMS are asked
	restarted := New(db, &recordingBucket{}, s.log)
	if err := restarted.Load(ctx); err != nil {
		t.Fatal(err)
	}
	asOf := start.Add(time.Hour)
	now = asOf.Add(time.Second)
	restarted.now, s = s.now, restarted
	report("HEARD", ConnectionOnline)
	drain(s)

	disconnected, err := s.DisconnectAbsent(ctx, map[StationKey]bool{{221006, "BACK"}: true}, asOf, noRestart)
	if err != nil || len(disconnected) != 1 || disconnected[0] != (StationKey{221006, "GONE"}) {
		t.Fatalf("DisconnectAbsent = %v, %v; want GONE alone", disconnected, err)
	}

	for _, station := range s.PoolView(221006) {
		connection, status, since := ConnectionOnline, StatusAvailable, start
		switch station.Name {
		case "GONE":
			connection, status, since = ConnectionOffline, StatusUnavailable, now
		case "OFF":
			connection, status = ConnectionOffline, StatusUnavailable
		}
		if station.Connection != connection || !station.ConnectionSince.Equal(since) || station.Connectors[0].Status != status {
			t.Errorf("%s = %+v; want %s since %v, connectors %s", station.Name, station, connection, since, status)
		}
	}
	shown := map[string]any{}
	for _, r := range drain(s) {
		shown[r.Variable] = r.Value
	}
	if shown["state"] != "GONE" || shown["state_GONE_1"] != "Desconectado" || shown["state_GONE_2"] != "Desconectado" {
		t.Errorf("dashboard writes = %v; want GONE shown as disconnected", shown)
	}
	if again, err := s.DisconnectAbsent(ctx, map[StationKey]bool{{221006, "BACK"}: true, {221006, "HEARD"}: true}, now.Add(time.Minute), noRestart); err != nil || len(again) != 0 {
		t.Errorf("second DisconnectAbsent = %v, %v; want nothing left to do", again, err)
	}
}

func TestASessionInProgressPutsItsStationOnline(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 220001, StationName: "A", ConnectorID: 1,
		ConnectionStatus: ConnectionOffline}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSession(ctx, SessionUpdate{PoolCode: 220001, StationName: "A", ConnectorID: 1, TransactionID: 9,
		Step: StepInProgress, LastMeterTS: "2026-12-24T11:05:00+01:00", Power: 7000}); err != nil {
		t.Fatal(err)
	}
	if view := s.PoolView(220001); view[0].Connection != ConnectionOnline || view[0].Connectors[0].Status != StatusCharging {
		t.Errorf("station with a session in progress = %+v; want online and charging", view[0])
	}
}

// openOutages returns the open outages of a store, as "<kind> <station>/<connector> <cause>" -> start.
func openOutages(t *testing.T, db *store.Store) map[string]time.Time {
	t.Helper()
	outages, err := db.OpenOutages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	open := map[string]time.Time{}
	for _, o := range outages {
		open[fmt.Sprintf("%s %s/%d %s", o.Kind, o.StationName, o.ConnectorID, o.Cause)] = o.Start
	}
	return open
}

func TestAStationLostByACSMSRestartIsOfflineSinceTheRestart(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	now := start
	s.now = func() time.Time { return now }
	online := func(station string) {
		t.Helper()
		if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 221006, StationName: station, ConnectorID: 1,
			ConnectionStatus: ConnectionOnline, ChargePointStatus: "Available"}); err != nil {
			t.Fatal(err)
		}
	}
	online("LOST")
	online("DROPPED")
	restart := start.Add(time.Hour)
	now = restart.Add(time.Minute)
	online("DROPPED") // It came back, so what happened later isn't the restart
	now = restart.Add(6 * time.Minute)

	if _, err := s.DisconnectAbsent(ctx, nil, now, func(StationKey) time.Time { return restart }); err != nil {
		t.Fatal(err)
	}

	want := map[string]time.Time{"OFFLINE LOST/0 CSMS_RESTART": restart, "OFFLINE DROPPED/0 UNREPORTED": now}
	if got := openOutages(t, db); !maps.EqualFunc(got, want, time.Time.Equal) {
		t.Errorf("open outages = %v; want %v", got, want)
	}
	for _, station := range s.PoolView(221006) {
		if since := want["OFFLINE LOST/0 CSMS_RESTART"]; station.Name == "LOST" && !station.ConnectionSince.Equal(since) {
			t.Errorf("LOST is offline since %v; want %v", station.ConnectionSince, since)
		}
	}
}

func TestConnectPresentPutsOnlineWhatTheCSMSHasConnected(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	now := start
	s.now = func() time.Time { return now }
	report := func(station, connection string, connectorID int) {
		t.Helper()
		if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 221006, StationName: station, ConnectorID: jsonx.Int(connectorID),
			ConnectionStatus: connection, ChargePointStatus: "Available"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, station := range []string{"BACK", "RECENT", "AWAY"} {
		report(station, ConnectionOnline, 1)
	}
	report("BACK", ConnectionOffline, 0)
	report("AWAY", ConnectionOffline, 0)
	asOf := start.Add(10 * time.Minute)
	now = asOf.Add(-30 * time.Second)
	report("RECENT", ConnectionOffline, 0) // The CSMS may not have noticed yet: the next check settles it
	now = asOf

	connected := map[StationKey]bool{{221006, "BACK"}: true, {221006, "RECENT"}: true, {221006, "UNKNOWN"}: true}
	back, err := s.ConnectPresent(ctx, connected, asOf)
	if err != nil || len(back) != 1 || back[0] != (StationKey{221006, "BACK"}) {
		t.Fatalf("ConnectPresent = %v, %v; want BACK alone", back, err)
	}
	if s.IsOffline(221006, "BACK") || !s.IsOffline(221006, "RECENT") || !s.IsOffline(221006, "AWAY") {
		t.Error("the connections are wrong after the check")
	}
	if status, _ := s.Connector(ConnectorKey{221006, "BACK", 1}); status != StatusUnavailable {
		t.Errorf("the connector of BACK is %s; want %s until it reports", status, StatusUnavailable)
	}
	if open := openOutages(t, db); len(open) != 2 {
		t.Errorf("open outages = %v; want those of RECENT and AWAY", open)
	}
}

func TestAFaultIsRecordedUntilTheConnectorReportsAnotherStatus(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	now := start
	s.now = func() time.Time { return now }
	report := func(after time.Duration, connectorID int, connection, status, errorCode string) {
		t.Helper()
		now = start.Add(after)
		if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 221006, StationName: "ST1", ConnectorID: jsonx.Int(connectorID),
			ConnectionStatus: connection, ChargePointStatus: status, ErrorCode: errorCode}); err != nil {
			t.Fatal(err)
		}
	}
	report(0, 1, ConnectionOnline, "Faulted", "GroundFailure")
	report(time.Hour, 1, ConnectionOnline, "Faulted", "OtherError") // Reported again: the same fault
	report(2*time.Hour, 0, ConnectionOffline, "Unavailable", "NoError")
	want := map[string]time.Time{"FAULTED ST1/1 REPORTED": start, "OFFLINE ST1/0 REPORTED": start.Add(2 * time.Hour)}
	if got := openOutages(t, db); !maps.EqualFunc(got, want, time.Time.Equal) {
		t.Fatalf("open outages = %v; want %v", got, want)
	}

	// A session shows that the station is back and charging, though its status got lost
	now = start.Add(3 * time.Hour)
	if err := s.UpdateSession(ctx, SessionUpdate{PoolCode: 221006, StationName: "ST1", ConnectorID: 1, TransactionID: 9, Step: StepStarted}); err != nil {
		t.Fatal(err)
	}
	outages, err := db.Outages(ctx, start, start.Add(24*time.Hour), 221006)
	if err != nil || len(outages) != 2 {
		t.Fatalf("Outages = %+v, %v; want two", outages, err)
	}
	for _, o := range outages {
		if !o.End.Equal(now) {
			t.Errorf("%s ended at %v; want %v", o.Kind, o.End, now)
		}
	}
	if outages[0].ErrorCode != "GroundFailure" {
		t.Errorf("error code %q; want the one the fault started with", outages[0].ErrorCode)
	}
}

func TestMeterValuesDoNotEndAFaultOfTheirSession(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	key := ConnectorKey{221006, "ST1", 1}
	report := func(status string) {
		t.Helper()
		if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 221006, StationName: "ST1", ConnectorID: 1,
			ConnectionStatus: ConnectionOnline, ChargePointStatus: status, ErrorCode: "GroundFailure"}); err != nil {
			t.Fatal(err)
		}
	}
	session := func(transactionID int, step string) {
		t.Helper()
		if err := s.UpdateSession(ctx, SessionUpdate{PoolCode: 221006, StationName: "ST1", ConnectorID: 1,
			TransactionID: jsonx.Int(transactionID), Step: step, LastMeterTS: "2026-12-25T10:00:00Z"}); err != nil {
			t.Fatal(err)
		}
	}
	report("Charging")
	session(9, StepInProgress)
	report("Faulted")
	session(9, StepInProgress)
	if status, _ := s.Connector(key); status != StatusFaulted || len(openOutages(t, db)) != 1 {
		t.Errorf("after a meter value the connector is %s, with outages %v; want its fault still open", status, openOutages(t, db))
	}

	session(10, StepStarted) // It takes a new session, so the fault is over
	if status, _ := s.Connector(key); status != StatusCharging || len(openOutages(t, db)) != 0 {
		t.Errorf("after a new session the connector is %s, with outages %v; want it charging", status, openOutages(t, db))
	}
}

func TestAFailedWriteLeavesTheStationToTheNextMeterValue(t *testing.T) {
	s, db := newTestService(t)
	ctx := context.Background()
	if _, err := s.UpdateStatus(ctx, StatusUpdate{PoolCode: 221006, StationName: "ST1", ConnectorID: 1,
		ConnectionStatus: ConnectionOffline, ChargePointStatus: "Unavailable"}); err != nil {
		t.Fatal(err)
	}
	update := SessionUpdate{PoolCode: 221006, StationName: "ST1", ConnectorID: 1, TransactionID: 9, Step: StepStarted}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.UpdateSession(canceled, update); err == nil || !s.IsOffline(221006, "ST1") {
		t.Fatalf("UpdateSession = %v, offline %v; want an error and the station still offline", err, s.IsOffline(221006, "ST1"))
	}
	if err := s.UpdateSession(ctx, update); err != nil || s.IsOffline(221006, "ST1") || len(openOutages(t, db)) != 0 {
		t.Errorf("UpdateSession = %v, offline %v, outages %v; want the station back", err, s.IsOffline(221006, "ST1"), openOutages(t, db))
	}
}

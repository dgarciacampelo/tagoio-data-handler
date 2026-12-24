package chargepoints

import (
	"context"
	"testing"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/jsonx"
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

	disconnected, err := s.DisconnectAbsent(ctx, map[StationKey]bool{{221006, "BACK"}: true}, asOf)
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
	if again, err := s.DisconnectAbsent(ctx, map[StationKey]bool{{221006, "BACK"}: true, {221006, "HEARD"}: true}, now.Add(time.Minute)); err != nil || len(again) != 0 {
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

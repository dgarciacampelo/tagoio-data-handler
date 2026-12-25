package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/chargepoints"
	"github.com/dgarciacampelo/tagoio-handler/internal/dto"
	"github.com/dgarciacampelo/tagoio-handler/internal/jsonx"
	"github.com/dgarciacampelo/tagoio-handler/internal/store"
)

func TestStationsViewListsWhatIsDownNow(t *testing.T) {
	app := newTestApp(t)
	app.Config.TestPoolCode = 990009
	ctx := context.Background()
	report := func(poolCode int, station string, connectorID int, connection, status, errorCode string) {
		t.Helper()
		if _, err := app.ChargePoints.UpdateStatus(ctx, chargepoints.StatusUpdate{
			PoolCode: poolCode, StationName: station, ConnectorID: jsonx.Int(connectorID),
			ConnectionStatus: connection, ChargePointStatus: status, ErrorCode: errorCode,
		}); err != nil {
			t.Fatal(err)
		}
	}
	report(990001, "UP", 1, chargepoints.ConnectionOnline, "Available", "NoError")
	report(990001, "BROKEN", 2, chargepoints.ConnectionOnline, "Faulted", "GroundFailure")
	report(990001, "DOWN", 1, chargepoints.ConnectionOnline, "Faulted", "GroundFailure")
	report(990001, "DOWN", 0, chargepoints.ConnectionOffline, "Unavailable", "NoError") // Its fault isn't listed too
	report(990009, "LAB", 1, chargepoints.ConnectionOffline, "Unavailable", "NoError")

	open, err := app.Store.OpenOutages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	view := app.stationsView(time.Now(), time.Now(), open)

	if view.Stations != 3 || len(view.Pools) != 1 || view.Check != dto.ConnectionCheckDisabled {
		t.Errorf("view of %d stations and pools %+v, check %s; want 3, 990001 and disabled", view.Stations, view.Pools, view.Check)
	}
	if len(view.Offline) != 1 || view.Offline[0].StationName != "DOWN" || view.Offline[0].Since == nil || view.Offline[0].AfterRestart {
		t.Errorf("offline = %+v; want DOWN", view.Offline)
	}
	if len(view.Faults) != 1 || view.Faults[0].StationName != "BROKEN" || view.Faults[0].ConnectorID != 2 || view.Faults[0].ErrorCode != "GroundFailure" {
		t.Errorf("faults = %+v; want connector 2 of BROKEN", view.Faults)
	}
}

type comparedAt time.Time

func (c comparedAt) LastCompared() time.Time { return time.Time(c) }

func TestStationsViewSaysWhetherTheConnectionsWereChecked(t *testing.T) {
	app := newTestApp(t)
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		last      time.Time
		want      dto.ConnectionCheck
		checkedAt string
	}{
		{now.Add(-time.Minute), dto.ConnectionCheckDone, "2026-12-25T09:59:00Z"},
		{now.Add(-3 * time.Hour), dto.ConnectionCheckStale, "2026-12-25T07:00:00Z"}, // A CSMS is down
		{time.Time{}, dto.ConnectionCheckStale, ""},
	} {
		app.Presence = comparedAt(tt.last)
		if view := app.stationsView(now, now, nil); view.Check != tt.want || deref(view.CheckedAt) != tt.checkedAt {
			t.Errorf("compared at %v: check %s at %q; want %s at %q", tt.last, view.Check, deref(view.CheckedAt), tt.want, tt.checkedAt)
		}
	}
}

func TestOutagesAreGroupedByStation(t *testing.T) {
	app := newTestApp(t)
	app.Config.TestPoolCode = 990009
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	until, now := since.AddDate(0, 0, 10), since.AddDate(0, 0, 8)
	outage := func(station, kind, cause string, start, duration time.Duration) store.Outage {
		o := store.Outage{Kind: kind, PoolCode: 990001, StationName: station, Start: since.Add(start), Cause: cause}
		if duration > 0 {
			o.End = o.Start.Add(duration)
		}
		return o
	}
	const day = 24 * time.Hour
	lab := outage("LAB", store.OutageOffline, store.CauseReported, 0, day)
	lab.PoolCode = 990009

	result := app.outagesResult([]store.Outage{
		outage("A", store.OutageOffline, store.CauseReported, -day, 2*day), // Half of it before the period
		outage("A", store.OutageOffline, store.CauseReported, 2*day, time.Minute),
		outage("A", store.OutageOffline, store.CauseCSMSRestart, 3*day, time.Hour),
		outage("A", store.OutageFault, store.CauseReported, 4*day, time.Hour),
		outage("B", store.OutageOffline, store.CauseCSMSRestart, 6*day, 0),         // It never came back
		outage("C", store.OutageOffline, store.CauseUnknown, 8*day-time.Minute, 0), // First recorded a minute ago
		lab,
	}, since, until, now)

	if len(result.Stations) != 3 || result.Stations[0].StationName != "B" || result.Stations[1].StationName != "A" {
		t.Fatalf("stations = %+v; want B, offline for longer, A and C", result.Stations)
	}
	b, a := result.Stations[0], result.Stations[1]
	if b.OfflineSeconds != int64((2*day).Seconds()) || b.OfflineCount != 1 || b.Outages[0].End != nil || !b.Outages[0].AfterRestart {
		t.Errorf("B = %+v; want two days offline until now, after a restart", b)
	}
	if a.OfflineSeconds != int64(day.Seconds()) || a.OfflineCount != 1 || a.FaultCount != 1 || a.ShortCount != 1 || a.RestartCount != 1 {
		t.Errorf("A = %+v; want a day offline, a fault, a short outage and a restart", a)
	}
	if c := result.Stations[2]; c.OfflineCount != 1 || len(c.Outages) != 1 || !c.Outages[0].StartBefore {
		t.Errorf("C = %+v; want its disconnection listed, started before it was recorded", c)
	}
	if len(a.Outages) != 2 || a.Outages[0].Kind != dto.OutageKindFaulted || a.Outages[1].Seconds != int64((2*day).Seconds()) {
		t.Errorf("outages of A = %+v; want the fault, then the whole disconnection", a.Outages)
	}
}

func TestOutagesAPIChecksItsRange(t *testing.T) {
	app := newTestApp(t)
	for target, want := range map[string]int{
		"/api/admin/outages?from=2026-12-01&to=2026-12-25":                  http.StatusOK,
		"/api/admin/outages?from=2026-12-01&to=2026-12-25&pool_code=221006": http.StatusOK,
		"/api/admin/outages?from=2026-12-25&to=2026-12-01":                  http.StatusBadRequest,
		"/api/admin/outages?from=2024-12-01&to=2026-12-01":                  http.StatusBadRequest,
		"/api/admin/outages?from=2026-12-01&to=2026-12-25&pool_code=x":      http.StatusBadRequest,
		"/api/admin/outages": http.StatusBadRequest,
	} {
		rec := httptest.NewRecorder()
		app.OutagesAPI(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != want {
			t.Errorf("%s: %d %s; want %d", target, rec.Code, rec.Body, want)
			continue
		}
		var result dto.OutagesResult
		if want == http.StatusOK && (json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Stations == nil) {
			t.Errorf("%s: %s; want a list, even empty", target, rec.Body)
		}
	}
}

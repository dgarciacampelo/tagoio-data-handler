package handlers

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/chargepoints"
	"github.com/dgarciacampelo/tagoio-handler/internal/csms"
	"github.com/dgarciacampelo/tagoio-handler/internal/dto"
	"github.com/dgarciacampelo/tagoio-handler/internal/reports"
)

type reportsSource struct{ err error }

func ptr[T any](v T) *T { return &v }

func (s reportsSource) Sessions(context.Context) ([]csms.Session, []csms.Failure, error) {
	session := csms.Session{TransactionID: 1, StartedAt: "2026-03-01T10:00:00+01:00", PoolCode: 990001, StationName: "UP", ConnectorID: 1,
		Step: "COMPLETED", StopMotive: ptr("CAR"), Energy: 10_000, EnergyPeak: 6_000, Cost: "4.0", KnownCard: true}
	gone := session // Of a station in use that doesn't answer
	gone.TransactionID, gone.StationName, gone.StartedAt = 3, "OLD", "2026-11-01T10:00:00+01:00"
	broken := session
	broken.TransactionID, broken.Energy = 2, 700_000
	return []csms.Session{session, broken, gone}, nil, s.err
}

func (reportsSource) Installations(context.Context) ([]csms.Installation, []csms.Failure, error) {
	return []csms.Installation{
		{PoolCode: 990001, Description: ptr(" Campsite "), OperatorName: ptr("Operator"), Stations: []csms.InstalledStation{
			{StationName: "NEW"}, {StationName: "UP", Vendor: ptr("Vendor"), Model: ptr("Duo"), LastBootAt: ptr("2026-01-01T00:00:00Z")},
			{StationName: "OLD", LastBootAt: ptr("2025-01-01T00:00:00Z")},
		}},
		{PoolCode: 990002, OperatorName: ptr("Operator")},
	}, nil, nil
}

func (reportsSource) AllPayments(context.Context, time.Time, time.Time) ([]csms.Payment, []csms.Failure, error) {
	return nil, nil, nil
}

func reportsApp(t *testing.T, source reportsSource) *App {
	t.Helper()
	app := newTestApp(t)
	app.Reports = reports.NewLoader(source, 0, time.UTC, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := app.ChargePoints.UpdateStatus(context.Background(), chargepoints.StatusUpdate{PoolCode: 990001, StationName: "UP", ConnectorID: 1,
		ConnectionStatus: chargepoints.ConnectionOnline, ChargePointStatus: "Available"}); err != nil {
		t.Fatal(err)
	}
	return app
}

func getSummary(app *App, query string) (int, string) {
	rec := httptest.NewRecorder()
	app.SummaryAPI(rec, httptest.NewRequest(http.MethodGet, "/api/admin/reports/summary?"+query, nil))
	return rec.Code, rec.Body.String()
}

// summaryOf makes the summary of a period as if today were 25 December 2026.
func summaryOf(t *testing.T, from, to time.Time, poolCode int) dto.SummaryResult {
	t.Helper()
	app := reportsApp(t, reportsSource{})
	data, err := app.Reports.Data(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return app.summaryResult(data, reports.Period{Since: from, Until: to}, poolCode, time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC))
}

func date(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func TestSummaryOfEveryInstallation(t *testing.T) {
	got := summaryOf(t, date(2026, 1, 1), date(2027, 1, 1), 0)

	if got.Totals.Charges != 2 || got.Totals.Value != 800 || !got.Monthly || got.Name != "" {
		t.Fatalf("%+v; want two charges worth 8 €", got)
	}
	if len(got.Installations) != 1 || got.Installations[0].Name != "Campsite" || got.Installations[0].Stations != 2 ||
		got.Installations[0].Connected != 1 || got.Offline != 1 {
		t.Errorf("installations = %+v, offline %d; want the campsite, with 1 of its 2 stations in use connected", got.Installations, got.Offline)
	}
	if len(got.Pools) != 2 || got.Pools[1].CPOName != "Operator" || len(got.Stations) != 0 {
		t.Errorf("pools %+v, stations %+v; want both installations by name, and no stations", got.Pools, got.Stations)
	}
	if got.Bands != (dto.ReportBands{Peak: 12_000, Unknown: 8_000}) {
		t.Errorf("bands = %+v; want 12 kWh in the peak and 8 unknown", got.Bands)
	}
	if got.ReviewCount != 1 || got.Review[0].TransactionID != 2 || got.Review[0].Issues[0] != dto.ChargeIssueEnergyHigh {
		t.Errorf("review = %+v; want the charge of 700 kWh", got.Review)
	}
}

func TestSummaryOfAnInstallationListsAllItsStations(t *testing.T) {
	got := summaryOf(t, date(2026, 6, 1), date(2026, 7, 1), 990001) // Between its charges

	if got.Name != "Campsite" || len(got.Installations) != 0 || got.Monthly || len(got.Stations) != 3 || got.Totals.Charges != 0 {
		t.Fatalf("%+v; want the three stations of the campsite, without charges", got)
	}
	want := []string{"OLD unknown 2026-11-01T09:00:00Z", "UP online 2026-03-01T09:00:00Z", "NEW never "}
	for i, s := range got.Stations {
		if text := fmt.Sprintf("%s %s %s", s.StationName, s.Connection, deref(s.LastCharge)); text != want[i] {
			t.Errorf("station %d = %q; want %q: the last used first", i, text, want[i])
		}
	}
}

func TestSummaryAPIRejectsWhatItCannotAnswer(t *testing.T) {
	app := reportsApp(t, reportsSource{})
	unset := newTestApp(t)
	down := reportsApp(t, reportsSource{err: context.DeadlineExceeded})
	for _, tt := range []struct {
		app   *App
		query string
		want  int
	}{
		{app, "from=2020-01-01&to=2026-12-31", http.StatusOK},
		{app, "from=2010-01-01&to=2026-12-31", http.StatusBadRequest},
		{app, "from=2999-01-01&to=2999-12-31", http.StatusBadRequest},
		{app, "from=2026-01-01&to=2026-12-31&pool_code=123456", http.StatusNotFound},
		{unset, "from=2026-01-01&to=2026-12-31", http.StatusServiceUnavailable},
		{down, "from=2026-01-01&to=2026-12-31", http.StatusServiceUnavailable},
	} {
		code, body := getSummary(tt.app, tt.query)
		if code != tt.want {
			t.Errorf("%s: %d; want %d", tt.query, code, tt.want)
		}
		for _, list := range []string{"steps", "kinds", "installations", "stations", "stop_motives", "silent", "review", "pools", "issues"} {
			if strings.Contains(body, `"`+list+`":null`) {
				t.Errorf("%s: %s is null, not an empty list", tt.query, list)
			}
		}
	}
}

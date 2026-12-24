package presence

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/chargepoints"
	"github.com/dgarciacampelo/tagoio-handler/internal/csms"
)

type fakeCSMS struct {
	answer csms.Connections
	err    error
}

func (f *fakeCSMS) Connections(context.Context) (csms.Connections, error) { return f.answer, f.err }

// fakeStations records the checks that reach the stations.
type fakeStations struct {
	calls     int
	connected map[chargepoints.StationKey]bool
	asOf      time.Time
}

func (f *fakeStations) DisconnectAbsent(_ context.Context, connected map[chargepoints.StationKey]bool, asOf time.Time) ([]chargepoints.StationKey, error) {
	f.calls++
	f.connected, f.asOf = connected, asOf
	return []chargepoints.StationKey{{PoolCode: 221006, StationName: "GONE"}}, nil
}

func newChecker(client *fakeCSMS, streams int) (*Checker, *fakeStations, *bytes.Buffer) {
	stations, logs := &fakeStations{}, &bytes.Buffer{}
	c := New(client, 2, func() int { return streams }, stations, slog.New(slog.NewTextHandler(logs, nil)))
	return c, stations, logs
}

func TestCheckComparesTheStationsWithTheOnesConnected(t *testing.T) {
	client := &fakeCSMS{answer: csms.Connections{Uptime: time.Hour, Stations: []csms.Station{{PoolCode: 221018, StationName: "P1"}}}}
	c, stations, logs := newChecker(client, 2)
	now := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	c.check(context.Background())

	if stations.calls != 1 || !stations.asOf.Equal(now) || len(stations.connected) != 1 ||
		!stations.connected[chargepoints.StationKey{PoolCode: 221018, StationName: "P1"}] {
		t.Fatalf("DisconnectAbsent got %+v; want P1 connected as of %v", stations, now)
	}
	if !strings.Contains(logs.String(), "station=GONE") {
		t.Errorf("log %q doesn't name the station put offline", logs)
	}
}

func TestCheckConcludesNothingWithoutTheWholePicture(t *testing.T) {
	for name, tc := range map[string]struct {
		client  fakeCSMS
		streams int
	}{
		"a CSMS doesn't answer":    {fakeCSMS{err: errors.New("down")}, 1},
		"a CSMS has just started":  {fakeCSMS{answer: csms.Connections{Uptime: 4 * time.Minute}}, 2},
		"an unknown CSMS connects": {fakeCSMS{answer: csms.Connections{Uptime: time.Hour}}, 3},
	} {
		c, stations, _ := newChecker(&tc.client, tc.streams)
		c.check(context.Background())
		if stations.calls != 0 {
			t.Errorf("%s: the stations were compared anyway", name)
		}
	}
}

func TestAnUnreachableCSMSIsLoggedOnce(t *testing.T) {
	client := &fakeCSMS{err: errors.New("HTTP 403")}
	c, stations, logs := newChecker(client, 2)
	for range 3 {
		c.check(context.Background())
	}
	if n := strings.Count(logs.String(), "HTTP 403"); n != 1 {
		t.Errorf("the failure was logged %d times; want once", n)
	}

	client.err, client.answer = nil, csms.Connections{Uptime: time.Hour}
	c.check(context.Background())
	if stations.calls != 1 || !strings.Contains(logs.String(), "answer again") {
		t.Errorf("after the CSMS came back: %d comparisons, log %q", stations.calls, logs)
	}
}

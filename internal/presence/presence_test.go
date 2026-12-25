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
	answer []csms.Instance
	err    error
}

func (f *fakeCSMS) Connections(context.Context) ([]csms.Instance, error) { return f.answer, f.err }

// fakeStations records the checks that reach the stations.
type fakeStations struct {
	calls     int
	connected map[chargepoints.StationKey]bool
	asOf      time.Time
	restarts  map[chargepoints.StationKey]time.Time // Of the stations in it, as the checker says
	present   int                                   // Calls to ConnectPresent
}

func (f *fakeStations) DisconnectAbsent(_ context.Context, connected map[chargepoints.StationKey]bool, asOf time.Time, restartOf func(chargepoints.StationKey) time.Time) ([]chargepoints.StationKey, error) {
	f.calls++
	f.connected, f.asOf = connected, asOf
	for key := range f.restarts {
		f.restarts[key] = restartOf(key)
	}
	return []chargepoints.StationKey{{PoolCode: 221006, StationName: "GONE"}}, nil
}

func (f *fakeStations) ConnectPresent(context.Context, map[chargepoints.StationKey]bool, time.Time) ([]chargepoints.StationKey, error) {
	f.present++
	return nil, nil
}

func newChecker(client *fakeCSMS, streams int) (*Checker, *fakeStations, *bytes.Buffer) {
	stations, logs := &fakeStations{}, &bytes.Buffer{}
	c := New(client, 2, func() int { return streams }, stations, slog.New(slog.NewTextHandler(logs, nil)))
	c.settled = true
	return c, stations, logs
}

func TestCheckComparesTheStationsWithTheOnesConnected(t *testing.T) {
	client := &fakeCSMS{answer: []csms.Instance{{Source: "main", Uptime: time.Hour, Stations: []csms.Station{{PoolCode: 221018, StationName: "P1"}}}}}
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
		"a CSMS has just started":  {fakeCSMS{answer: []csms.Instance{{Uptime: time.Hour}, {Uptime: 4 * time.Minute}}}, 2},
		"an unknown CSMS connects": {fakeCSMS{answer: []csms.Instance{{Uptime: time.Hour}}}, 3},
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

	client.err, client.answer = nil, []csms.Instance{{Uptime: time.Hour}}
	c.check(context.Background())
	if stations.calls != 1 || !strings.Contains(logs.String(), "answer again") {
		t.Errorf("after the CSMS came back: %d comparisons, log %q", stations.calls, logs)
	}
}

func TestAnAbsentStationIsPutDownToTheRestartOfItsOwnCSMS(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	start := now
	station := func(name string) csms.Station { return csms.Station{PoolCode: 221006, StationName: name} }
	key := func(name string) chargepoints.StationKey {
		return chargepoints.StationKey{PoolCode: 221006, StationName: name}
	}
	instances := func(mainUptime, payterUptime time.Duration, main ...csms.Station) []csms.Instance {
		return []csms.Instance{{Source: "main", Uptime: mainUptime, Stations: main}, {Source: "payter", Uptime: payterUptime}}
	}

	client := &fakeCSMS{answer: instances(48*time.Hour, 48*time.Hour, station("LOST"), station("DROPPED"))}
	client.answer[1].Stations = []csms.Station{station("OTHER")}
	c, stations, _ := newChecker(client, 2)
	c.now = func() time.Time { return now }
	c.check(context.Background())

	// The main CSMS restarts 30 s later. DROPPED comes back and drops afterwards; OTHER drops from the CSMS still running
	restart := start.Add(30 * time.Second)
	now = start.Add(2 * time.Minute)
	client.answer = instances(now.Sub(restart), 48*time.Hour+2*time.Minute, station("DROPPED"))
	c.check(context.Background())
	if stations.calls != 1 {
		t.Fatalf("the stations were compared %d times; want none while the main CSMS starts", stations.calls-1)
	}
	if stations.present != 2 {
		t.Errorf("the connected stations were looked at %d times; want on every check", stations.present)
	}

	now = start.Add(6 * time.Minute)
	client.answer = instances(now.Sub(restart), 48*time.Hour+6*time.Minute)
	stations.restarts = map[chargepoints.StationKey]time.Time{key("LOST"): {}, key("DROPPED"): {}, key("OTHER"): {}, key("NEVER SEEN"): {}}
	c.check(context.Background())

	for name, want := range map[string]time.Time{"LOST": restart, "DROPPED": {}, "OTHER": {}, "NEVER SEEN": restart} {
		if got := stations.restarts[key(name)]; !got.Equal(want) {
			t.Errorf("%s was lost by a restart at %v; want %v", name, got, want)
		}
	}

	// Long after the restart, a station this service never saw connected says nothing about it
	now = start.Add(3 * time.Hour)
	client.answer = instances(now.Sub(restart), 51*time.Hour)
	c.check(context.Background())
	if got := stations.restarts[key("NEVER SEEN")]; !got.IsZero() {
		t.Errorf("a station never seen, 3 hours after the restart, was put down to it (%v)", got)
	}
}

func TestTheFirstCheckPutsNoStationOffline(t *testing.T) {
	client := &fakeCSMS{answer: []csms.Instance{{Source: "main", Uptime: time.Hour}}}
	c, stations, _ := newChecker(client, 2)
	c.settled = false

	c.check(context.Background())
	if stations.calls != 0 || stations.present != 1 || !c.LastCompared().IsZero() {
		t.Fatalf("first check: %d comparisons, %d looks at the connected ones, compared at %v; want 0, 1 and never", stations.calls, stations.present, c.LastCompared())
	}
	c.check(context.Background())
	if stations.calls != 1 || time.Since(c.LastCompared()) > time.Minute {
		t.Errorf("second check: %d comparisons, compared at %v; want one, now", stations.calls, c.LastCompared())
	}

	client.err = errors.New("down")
	compared := c.LastCompared()
	c.now = func() time.Time { return time.Now().Add(time.Hour) }
	c.check(context.Background())
	if !c.LastCompared().Equal(compared) {
		t.Errorf("a failed check counts as a comparison")
	}
}

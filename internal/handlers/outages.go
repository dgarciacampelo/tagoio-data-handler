// This file holds the stations page of the eMSP dashboard: which stations aren't connected and which connectors are out
// of order now, and its API with the outages recorded over a period (internal/store/outages.go).

package handlers

import (
	"cmp"
	"net/http"
	"slices"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/chargepoints"
	"github.com/dgarciacampelo/tagoio-handler/internal/dto"
	"github.com/dgarciacampelo/tagoio-handler/internal/pools"
	"github.com/dgarciacampelo/tagoio-handler/internal/store"
)

const (
	stationsPageTitle = "Velo Energy - Estaciones"

	// shortOutage is the shortest outage worth listing: a station that reconnects drops its old connection first.
	shortOutage = 5 * time.Minute
	// restartOutage is how long the disconnections after a CSMS restart are put down to it. Some stations only notice
	// that they lost it through their heartbeats, one every 30 minutes, and have taken an hour to come back.
	restartOutage = 90 * time.Minute
	// staleCheck is how old the last comparison with the CSMS can be. It outlasts the restart of a CSMS, whose stations
	// aren't compared for 5 minutes.
	staleCheck = 10 * time.Minute
)

// Presence compares the connection of the stations with the CSMS (internal/presence).
type Presence interface {
	LastCompared() time.Time // Zero: not since the service started
}

// StationsPage renders the stations page (GET /emsp-dashboard/stations). The page asks the API for the history.
func (a *App) StationsPage(w http.ResponseWriter, r *http.Request) {
	recordedSince, err := a.Store.OutagesRecordedSince(r.Context())
	if err != nil {
		a.Log.Error("Stations: reading the start of the outages failed", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	open, err := a.Store.OpenOutages(r.Context())
	if err != nil {
		a.Log.Error("Stations: reading the open outages failed", "error", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	a.page(w, "stations", stationsPageTitle, a.stationsView(time.Now(), recordedSince, open))
}

func (a *App) stationsView(now, recordedSince time.Time, open []store.Outage) dto.StationsPage {
	view := dto.StationsPage{
		Today: now.In(a.location()).Format(dateLayout), Now: rfc3339(now), RecordedSince: rfc3339(recordedSince),
		Check: dto.ConnectionCheckDisabled, Offline: []dto.OfflineStation{}, Faults: []dto.FaultedConnector{}, Pools: []dto.PoolOption{},
	}
	if a.Presence != nil {
		last := a.Presence.LastCompared()
		view.CheckedAt, view.Check = optionalTime(last), dto.ConnectionCheckDone
		if now.Sub(last) > staleCheck {
			view.Check = dto.ConnectionCheckStale
		}
	}
	afterRestart := map[chargepoints.StationKey]bool{}
	for _, o := range open {
		if o.Kind == store.OutageOffline && o.Cause == store.CauseCSMSRestart {
			afterRestart[chargepoints.StationKey{PoolCode: o.PoolCode, StationName: o.StationName}] = true
		}
	}

	offline := map[chargepoints.StationKey]bool{}
	for _, poolCode := range a.ChargePoints.PoolCodes() {
		if a.isTestPool(poolCode) {
			continue
		}
		cpoName := a.cpoName(poolCode)
		view.Pools = append(view.Pools, dto.PoolOption{PoolCode: poolCode, CPOName: cpoName})
		for _, station := range a.ChargePoints.PoolView(poolCode) {
			view.Stations++
			if station.Connection != chargepoints.ConnectionOffline {
				continue
			}
			key := chargepoints.StationKey{PoolCode: poolCode, StationName: station.Name}
			offline[key] = true
			view.Offline = append(view.Offline, dto.OfflineStation{
				PoolCode: poolCode, CPOName: cpoName, StationName: station.Name,
				Since: optionalTime(station.ConnectionSince), AfterRestart: afterRestart[key],
			})
		}
	}
	// The same format and time zone sort like the instants; an unknown start is before them all
	slices.SortStableFunc(view.Offline, func(a, b dto.OfflineStation) int { return cmp.Compare(deref(a.Since), deref(b.Since)) })

	for _, o := range open {
		key := chargepoints.StationKey{PoolCode: o.PoolCode, StationName: o.StationName}
		if o.Kind != store.OutageFault || offline[key] || a.isTestPool(o.PoolCode) {
			continue
		}
		view.Faults = append(view.Faults, dto.FaultedConnector{
			PoolCode: o.PoolCode, CPOName: a.cpoName(o.PoolCode), StationName: o.StationName, ConnectorID: o.ConnectorID,
			ErrorCode: o.ErrorCode, Since: rfc3339(o.Start), SinceBefore: o.Cause == store.CauseUnknown,
		})
	}
	return view
}

// OutagesAPI lists the outages from one day to another, both included, by station (GET /api/admin/outages).
func (a *App) OutagesAPI(w http.ResponseWriter, r *http.Request) {
	days, ok := a.dayRange(w, r.URL.Query(), maxRangeDays)
	if !ok {
		return
	}
	outages, err := a.Store.Outages(r.Context(), days.Since, days.Until, days.PoolCode)
	if err != nil {
		a.Log.Error("Stations: reading the outages failed", "error", err)
		writeAPIError(w, http.StatusInternalServerError, dto.ErrorCodeInternalError, "Reading the outages failed")
		return
	}
	writeJSON(w, http.StatusOK, a.outagesResult(outages, days.Since, days.Until, time.Now()))
}

// outagesResult groups the outages by station. The time offline is the one within the period; whether an outage is too
// short to list depends on its whole duration.
func (a *App) outagesResult(outages []store.Outage, since, until, now time.Time) dto.OutagesResult {
	byStation := map[chargepoints.StationKey]*dto.StationOutages{}
	for _, o := range outages {
		if a.isTestPool(o.PoolCode) {
			continue
		}
		key := chargepoints.StationKey{PoolCode: o.PoolCode, StationName: o.StationName}
		station, ok := byStation[key]
		if !ok {
			station = &dto.StationOutages{PoolCode: o.PoolCode, CPOName: a.cpoName(o.PoolCode), StationName: o.StationName, Outages: []dto.OutageRecord{}}
			byStation[key] = station
		}

		end := o.End
		if end.IsZero() {
			end = now
		}
		duration := end.Sub(o.Start)
		afterRestart := o.Cause == store.CauseCSMSRestart
		switch {
		case afterRestart && duration < restartOutage:
			station.RestartCount++
			continue
		case duration < shortOutage && o.Cause != store.CauseUnknown:
			station.ShortCount++
			continue
		case o.Kind == store.OutageOffline:
			station.OfflineCount++
			station.OfflineSeconds += max(0, int64(earliest(end, until).Sub(latest(o.Start, since)).Seconds()))
		default:
			station.FaultCount++
		}
		station.Outages = append(station.Outages, dto.OutageRecord{
			Kind: dto.OutageKind(o.Kind), ConnectorID: o.ConnectorID, Start: rfc3339(o.Start),
			StartBefore: o.Cause == store.CauseUnknown, End: optionalTime(o.End),
			Seconds: int64(duration.Seconds()), ErrorCode: o.ErrorCode, AfterRestart: afterRestart,
		})
	}

	result := dto.OutagesResult{
		Stations:     make([]dto.StationOutages, 0, len(byStation)),
		ShortMinutes: int(shortOutage.Minutes()), RestartMinutes: int(restartOutage.Minutes()),
	}
	for _, station := range byStation {
		slices.Reverse(station.Outages)
		result.Stations = append(result.Stations, *station)
	}
	slices.SortFunc(result.Stations, func(a, b dto.StationOutages) int {
		return cmp.Or(
			cmp.Compare(b.OfflineSeconds, a.OfflineSeconds), cmp.Compare(b.FaultCount, a.FaultCount),
			cmp.Compare(b.ShortCount, a.ShortCount), cmp.Compare(a.PoolCode, b.PoolCode), cmp.Compare(a.StationName, b.StationName))
	})
	return result
}

// isTestPool reports whether a pool is the test laboratory, whose stations are switched off most of the time.
func (a *App) isTestPool(poolCode int) bool {
	return a.Config.TestPoolCode != 0 && poolCode == a.Config.TestPoolCode
}

// cpoName returns the operator of a pool, or "" when it isn't known: its configuration isn't loaded, or has no operator
// and keeps the default one, which is made up.
func (a *App) cpoName(poolCode int) string {
	if config := a.Pools.Get(poolCode); config.Loaded && config.CPOName != pools.Defaults().CPOName {
		return config.CPOName
	}
	return ""
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// optionalTime writes an instant, or nil when it is zero.
func optionalTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	text := rfc3339(t)
	return &text
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func earliest(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

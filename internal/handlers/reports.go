// This file holds the summary page of the eMSP dashboard: how much the installations are used and what is collected by
// card, for all of them or for one. The figures are made in internal/reports from the CSMS's sessions and payments.

package handlers

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/chargepoints"
	"github.com/dgarciacampelo/tagoio-handler/internal/csms"
	"github.com/dgarciacampelo/tagoio-handler/internal/dto"
	"github.com/dgarciacampelo/tagoio-handler/internal/reports"
)

const (
	summaryPageTitle  = "Velo Energy - Resumen"
	maxReportDays     = 3660 // Ten years: the data is in memory, whatever the range
	reviewChargeLimit = 200
)

// SummaryPage renders the summary of every installation, or of one (GET /emsp-dashboard/summary[/{pool_code}]). The page
// asks the API for the figures.
func (a *App) SummaryPage(w http.ResponseWriter, r *http.Request) {
	poolCode := 0
	if r.PathValue("pool_code") != "" {
		var ok bool
		if poolCode, ok = pathInt(w, r, "pool_code"); !ok {
			return
		}
	}
	a.page(w, "summary", summaryPageTitle, dto.SummaryPage{
		Configured: a.Reports != nil, Today: time.Now().In(a.location()).Format(dateLayout), PoolCode: poolCode,
	})
}

// SummaryAPI makes the summary from one day to another, both included (GET /api/admin/reports/summary).
func (a *App) SummaryAPI(w http.ResponseWriter, r *http.Request) {
	days, ok := a.dayRange(w, r.URL.Query(), maxReportDays)
	if !ok {
		return
	}
	if a.Reports == nil {
		writeAPIError(w, http.StatusServiceUnavailable, dto.ErrorCodeServiceUnavailable, "CSMS_URLS is not set")
		return
	}
	data, err := a.Reports.Data(r.Context())
	if err != nil {
		if !errors.Is(err, context.Canceled) { // The loader logged why
			writeAPIError(w, http.StatusServiceUnavailable, dto.ErrorCodeServiceUnavailable, "the CSMS didn't give the data")
		}
		return
	}
	now := time.Now().In(a.location())
	if !days.Since.Before(now) {
		writeAPIError(w, http.StatusBadRequest, dto.ErrorCodeInvalidRequest, "from must not be after today")
		return
	}
	if days.PoolCode != 0 && !slices.ContainsFunc(data.Installations, func(i csms.Installation) bool { return i.PoolCode == days.PoolCode }) {
		writeAPIError(w, http.StatusNotFound, dto.ErrorCodeNotFound, "Unknown installation")
		return
	}
	writeJSON(w, http.StatusOK, a.summaryResult(data, reports.Period{Since: days.Since, Until: days.Until}, days.PoolCode, now))
}

func (a *App) summaryResult(data reports.Data, period reports.Period, poolCode int, now time.Time) dto.SummaryResult {
	summary := data.Summarize(period, poolCode, now)
	connections := a.stationConnections()
	known, names := a.ChargePoints.PoolCodes(), map[int]string{}
	installed := map[int]csms.Installation{}
	view := dto.SummaryResult{
		ReadAt: rfc3339(data.ReadAt), Stale: data.Stale, Totals: reportTotals(summary.Totals), Monthly: summary.Monthly,
		Steps: make([]dto.ReportStep, 0, len(summary.Steps)), Kinds: []dto.ReportKind{},
		Installations: []dto.ReportInstallation{}, Stations: []dto.ReportStation{}, StopMotives: []dto.ReportStopMotive{},
		Silent: []dto.SilentInstallation{}, Review: []dto.ReviewCharge{}, ReviewCount: len(summary.Review),
		Pools: make([]dto.PoolOption, 0, len(data.Installations)),
		Bands: dto.ReportBands{
			OffPeak: summary.OffPeak, Flat: summary.Flat, Peak: summary.Peak,
			Unknown: max(0, summary.Energy-summary.OffPeak-summary.Flat-summary.Peak),
		},
	}
	for _, installation := range data.Installations {
		installed[installation.PoolCode] = installation
		names[installation.PoolCode] = a.installationName(installation, known)
		view.Pools = append(view.Pools, dto.PoolOption{PoolCode: installation.PoolCode, CPOName: names[installation.PoolCode]})
	}
	// How many stations of each installation are in use, and how many of them answer now
	inUse, connected, used := map[int]int{}, map[int]int{}, data.InUse(now)
	for _, installation := range data.Installations {
		for _, s := range installation.Stations {
			online := connections[chargepoints.StationKey{PoolCode: installation.PoolCode, StationName: s.StationName}] == dto.StationConnectionOnline
			if online {
				connected[installation.PoolCode]++
			}
			if online || used[reports.Station{PoolCode: installation.PoolCode, Name: s.StationName}] {
				inUse[installation.PoolCode]++
			}
		}
		if poolCode == 0 || poolCode == installation.PoolCode {
			view.Offline += inUse[installation.PoolCode] - connected[installation.PoolCode]
		}
	}

	view.Name = names[poolCode]
	if summary.Previous != nil {
		previous := reportTotals(*summary.Previous)
		view.Previous = &previous
	}
	for _, step := range summary.Steps {
		view.Steps = append(view.Steps, dto.ReportStep{Start: step.Start.Format(dateLayout), Totals: reportTotals(step.Totals)})
	}
	for _, kind := range []reports.Kind{reports.KindFree, reports.KindCard, reports.KindPayment, reports.KindOther} {
		if totals, ok := summary.Kinds[kind]; ok {
			view.Kinds = append(view.Kinds, dto.ReportKind{Kind: dto.ChargeKind(kind), Totals: reportTotals(totals)})
		}
	}
	for motive, charges := range summary.StopMotives {
		view.StopMotives = append(view.StopMotives, dto.ReportStopMotive{Motive: motive, Charges: charges})
	}
	slices.SortFunc(view.StopMotives, func(a, b dto.ReportStopMotive) int {
		return cmp.Or(cmp.Compare(b.Charges, a.Charges), cmp.Compare(a.Motive, b.Motive))
	})

	if poolCode == 0 {
		for _, g := range summary.Installations {
			view.Installations = append(view.Installations, dto.ReportInstallation{
				PoolCode: g.PoolCode, Name: names[g.PoolCode], Totals: reportTotals(g.Totals), LastCharge: optionalTime(g.LastCharge),
				Stations: inUse[g.PoolCode], Connected: connected[g.PoolCode],
			})
		}
		for _, s := range data.Silent(now) {
			view.Silent = append(view.Silent, dto.SilentInstallation{
				PoolCode: s.PoolCode, Name: names[s.PoolCode], LastCharge: rfc3339(s.LastCharge), Totals: reportTotals(s.Totals),
				Stations: inUse[s.PoolCode], Connected: connected[s.PoolCode],
			})
		}
	} else {
		view.Stations = reportStations(installed[poolCode], summary.Stations, connections)
	}

	for _, c := range summary.Review[:min(len(summary.Review), reviewChargeLimit)] {
		charge := dto.ReviewCharge{
			TransactionID: c.TransactionID, PoolCode: c.PoolCode, Name: names[c.PoolCode], StationName: c.StationName,
			ConnectorID: c.ConnectorID, Start: rfc3339(c.Start), Energy: c.Energy, Value: c.Value, Collected: c.Collected,
		}
		for _, issue := range c.Issues {
			charge.Issues = append(charge.Issues, dto.ChargeIssue(issue))
		}
		view.Review = append(view.Review, charge)
	}
	return view
}

// reportStations lists every station of an installation: first the used ones, the most energy first, and then the others.
func reportStations(installation csms.Installation, used []reports.Group, connections map[chargepoints.StationKey]dto.StationConnection) []dto.ReportStation {
	byName := map[string]reports.Group{}
	for _, s := range used {
		byName[s.StationName] = s
	}
	stations := make([]dto.ReportStation, 0, len(installation.Stations))
	for _, s := range installation.Stations {
		connection, ok := connections[chargepoints.StationKey{PoolCode: installation.PoolCode, StationName: s.StationName}]
		switch {
		case ok:
		case s.LastBootAt == nil:
			connection = dto.StationConnectionNever
		default:
			connection = dto.StationConnectionUnknown
		}
		use := byName[s.StationName]
		stations = append(stations, dto.ReportStation{
			StationName: s.StationName, Model: strings.TrimSpace(deref(s.Vendor) + " " + deref(s.Model)),
			Connection: connection, Totals: reportTotals(use.Totals), LastCharge: optionalTime(use.LastCharge),
		})
	}
	slices.SortStableFunc(stations, func(a, b dto.ReportStation) int {
		return cmp.Or(cmp.Compare(b.Totals.Energy, a.Totals.Energy), cmp.Compare(deref(b.LastCharge), deref(a.LastCharge)))
	})
	return stations
}

// stationConnections returns whether each station known by this service answers.
func (a *App) stationConnections() map[chargepoints.StationKey]dto.StationConnection {
	connections := map[chargepoints.StationKey]dto.StationConnection{}
	for _, poolCode := range a.ChargePoints.PoolCodes() {
		for _, s := range a.ChargePoints.PoolView(poolCode) {
			connection := dto.StationConnectionOnline
			if s.Connection == chargepoints.ConnectionOffline {
				connection = dto.StationConnectionOffline
			}
			connections[chargepoints.StationKey{PoolCode: poolCode, StationName: s.Name}] = connection
		}
	}
	return connections
}

// installationName is the description of an installation or, without one, its operator's name; "" when neither is known.
// known are the pools of this service: asking TagoIO for the operator of any other would search the whole account.
func (a *App) installationName(i csms.Installation, known []int) string {
	if name := cmp.Or(strings.TrimSpace(deref(i.Description)), strings.TrimSpace(deref(i.OperatorName))); name != "" {
		return name
	}
	if slices.Contains(known, i.PoolCode) {
		return a.cpoName(i.PoolCode)
	}
	return ""
}

func reportTotals(t reports.Totals) dto.ReportTotals {
	return dto.ReportTotals{Charges: t.Charges, Attempts: t.Attempts, Energy: t.Energy, Value: t.Value, Collected: t.Collected}
}

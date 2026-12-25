// This file holds the contract of the summary page of the eMSP dashboard: how much the installations are used and what is
// collected by card, over a period, for all of them or for one. Energies are in Wh and money in cents, VAT included.

package dto

// SummaryPage is the view model of the summary page. Its figures come from GET /api/admin/reports/summary.
type SummaryPage struct {
	Configured bool   `json:"configured"` // CSMS_URLS is set
	Today      string `json:"today"`      // Europe/Madrid, "2006-01-02"
	PoolCode   int    `json:"pool_code"`  // 0: every installation
}

// ReportTotals adds up charges and payments.
type ReportTotals struct {
	Charges   int   `json:"charges"`
	Attempts  int   `json:"attempts"` // Ended without energy: not charges
	Energy    int64 `json:"energy"`
	Value     int64 `json:"value"`     // At the installations' rates, whoever pays, also the free ones: not an income
	Collected int64 `json:"collected"` // Captured by card
}

// SummaryResult is the answer of GET /api/admin/reports/summary?from=2006-01-02&to=2006-01-02[&pool_code=221006].
type SummaryResult struct {
	ReadAt string `json:"read_at"` // RFC 3339: when the data was read from the CSMS
	Stale  bool   `json:"stale"`   // It couldn't be read again since

	Name string `json:"name"` // Of the installation asked; "" for all of them

	Totals   ReportTotals  `json:"totals"`
	Previous *ReportTotals `json:"previous" tstype:"ReportTotals | null,required"` // Same period a year before; null: no data to compare
	Offline  int           `json:"offline"`                                        // Stations with charges in the last year that don't answer now

	Monthly       bool                 `json:"monthly"` // Steps are months, not days
	Steps         []ReportStep         `json:"steps"`
	Kinds         []ReportKind         `json:"kinds"`
	Installations []ReportInstallation `json:"installations"` // Used in the period; empty when one is asked
	Stations      []ReportStation      `json:"stations"`      // Every station of the installation asked; else empty
	Bands         ReportBands          `json:"bands"`
	StopMotives   []ReportStopMotive   `json:"stop_motives"`
	Silent        []SilentInstallation `json:"silent"` // Now, not in the period; empty when an installation is asked
	Review        []ReviewCharge       `json:"review"` // The latest first, at most 200 of ReviewCount
	ReviewCount   int                  `json:"review_count"`
	Pools         []PoolOption         `json:"pools"` // Every installation, with its name as cpo_name
}

// ReportStep is a day or a month.
type ReportStep struct {
	Start  string       `json:"start"` // "2006-01-02"
	Totals ReportTotals `json:"totals"`
}

// ChargeKind is how a charge was started.
type ChargeKind string

const (
	ChargeKindFree    ChargeKind = "free"    // Installation in free mode now
	ChargeKindCard    ChargeKind = "card"    // RFID card of the installation
	ChargeKindPayment ChargeKind = "payment" // Paid by card: QR page or payment terminal
	ChargeKindOther   ChargeKind = "other"
)

// ReportKind are the charges of a kind.
type ReportKind struct {
	Kind   ChargeKind   `json:"kind"`
	Totals ReportTotals `json:"totals"` // Without collected
}

// ReportInstallation is an installation in the table of the summary.
type ReportInstallation struct {
	PoolCode   int          `json:"pool_code"`
	Name       string       `json:"name"`
	Totals     ReportTotals `json:"totals"`
	LastCharge *string      `json:"last_charge" tstype:"string | null,required"` // RFC 3339, of any time
	Stations   int          `json:"stations"`                                    // In use: connected now, or with charges in the last year
	Connected  int          `json:"connected"`                                   // Now
}

// StationConnection says whether a station answers now.
type StationConnection string

const (
	StationConnectionOnline  StationConnection = "online"
	StationConnectionOffline StationConnection = "offline"
	StationConnectionUnknown StationConnection = "unknown" // It hasn't connected since this service records the stations
	StationConnectionNever   StationConnection = "never"   // It never connected to the CSMS
)

// ReportStation is a station of the installation asked.
type ReportStation struct {
	StationName string            `json:"station_name"`
	Model       string            `json:"model"`
	Connection  StationConnection `json:"connection"`
	Totals      ReportTotals      `json:"totals"`
	LastCharge  *string           `json:"last_charge" tstype:"string | null,required"`
}

// ReportBands is the energy by tariff band.
type ReportBands struct {
	OffPeak int64 `json:"off_peak"`
	Flat    int64 `json:"flat"`
	Peak    int64 `json:"peak"`
	Unknown int64 `json:"unknown"` // Charges stored before the CSMS kept their bands
}

// ReportStopMotive counts the charges that ended for a reason: CAR, COST, CSMS, DISCONNECT, EVSE, RESERVED, USER, or ""
// when the station ended them or it isn't known.
type ReportStopMotive struct {
	Motive  string `json:"motive"`
	Charges int    `json:"charges"`
}

// SilentInstallation is an installation without charges for 30 days that was used before.
type SilentInstallation struct {
	PoolCode   int          `json:"pool_code"`
	Name       string       `json:"name"`
	LastCharge string       `json:"last_charge"` // RFC 3339
	Totals     ReportTotals `json:"totals"`      // Of the year before its last charge
	Stations   int          `json:"stations"`
	Connected  int          `json:"connected"`
}

// ChargeIssue is why a charge is to be reviewed.
type ChargeIssue string

const (
	ChargeIssueEnergyHigh     ChargeIssue = "energy_high"     // Over 100 kWh: doesn't count
	ChargeIssueEnergyNegative ChargeIssue = "energy_negative" // Doesn't count
	ChargeIssueUnfinished     ChargeIssue = "unfinished"      // Never ended in the CSMS: doesn't count
	ChargeIssueCostHigh       ChargeIssue = "cost_high"       // Counts, without its value
	ChargeIssueCostLow        ChargeIssue = "cost_low"        // Counts, with a value that is too low
	ChargeIssueNotCollected   ChargeIssue = "not_collected"   // With a payment that was never captured: counts
	ChargeIssueCollectedShort ChargeIssue = "collected_short" // Captured for less than its value: counts
)

// ReviewCharge is a charge with an issue.
type ReviewCharge struct {
	TransactionID int64         `json:"transaction_id"`
	PoolCode      int           `json:"pool_code"`
	Name          string        `json:"name"`
	StationName   string        `json:"station_name"`
	ConnectorID   int           `json:"connector_id"`
	Start         string        `json:"start"` // RFC 3339
	Energy        int64         `json:"energy"`
	Value         int64         `json:"value"`
	Collected     int64         `json:"collected"`
	Issues        []ChargeIssue `json:"issues"`
}

// This file holds the contract of the stations page of the eMSP dashboard: the stations that aren't connected and the
// connectors out of order now, and the outages recorded over a period.

package dto

// StationsPage is the view model of the stations page.
type StationsPage struct {
	Today         string             `json:"today"`                                      // Europe/Madrid, "2006-01-02": the default range ends today
	Now           string             `json:"now"`                                        // RFC 3339: when the lists below were read
	RecordedSince string             `json:"recorded_since"`                             // RFC 3339: nothing is known of the outages before
	Check         ConnectionCheck    `json:"check"`                                      // Whether the stations shown as connected really are
	CheckedAt     *string            `json:"checked_at" tstype:"string | null,required"` // RFC 3339: the last check; null: none since the service started
	Stations      int                `json:"stations"`                                   // Known stations, without the test pool's
	Offline       []OfflineStation   `json:"offline"`                                    // The longest offline first; those of unknown start, before
	Faults        []FaultedConnector `json:"faults"`                                     // Of the stations that are connected
	Pools         []PoolOption       `json:"pools"`
}

// ConnectionCheck says how far the connections shown can be trusted: every minute they are compared with the stations the
// CSMS have connected.
type ConnectionCheck string

const (
	ConnectionCheckDone     ConnectionCheck = "done"     // Compared a few minutes ago at most
	ConnectionCheckStale    ConnectionCheck = "stale"    // Not lately: a CSMS doesn't answer, or the service has just started
	ConnectionCheckDisabled ConnectionCheck = "disabled" // CSMS_URLS isn't set
)

// PoolOption is an option of a pool filter. CPOName is empty until the pool's configuration is loaded.
type PoolOption struct {
	PoolCode int    `json:"pool_code"`
	CPOName  string `json:"cpo_name"`
}

// OfflineStation is a station that isn't connected to its CSMS.
type OfflineStation struct {
	PoolCode     int     `json:"pool_code"`
	CPOName      string  `json:"cpo_name"`
	StationName  string  `json:"station_name"`
	Since        *string `json:"since" tstype:"string | null,required"` // RFC 3339; null: before the outages were recorded
	AfterRestart bool    `json:"after_restart"`                         // It didn't come back after its CSMS restarted
}

// FaultedConnector is a connector (0: the station itself) that reports a fault.
type FaultedConnector struct {
	PoolCode    int    `json:"pool_code"`
	CPOName     string `json:"cpo_name"`
	StationName string `json:"station_name"`
	ConnectorID int    `json:"connector_id"`
	ErrorCode   string `json:"error_code"`   // OCPP
	Since       string `json:"since"`        // RFC 3339
	SinceBefore bool   `json:"since_before"` // It started before Since, when it was first recorded
}

// OutagesResult is the answer of GET /api/admin/outages?from=2006-01-02&to=2006-01-02[&pool_code=221006]: the outages
// going on at some time of those days (Europe/Madrid), by station, the longest disconnected first.
type OutagesResult struct {
	Stations       []StationOutages `json:"stations"`
	ShortMinutes   int              `json:"short_minutes"`   // Shorter outages are only counted
	RestartMinutes int              `json:"restart_minutes"` // Also those shorter than this after a CSMS restart
}

// StationOutages are the outages of a station over a period.
type StationOutages struct {
	PoolCode       int            `json:"pool_code"`
	CPOName        string         `json:"cpo_name"`
	StationName    string         `json:"station_name"`
	Outages        []OutageRecord `json:"outages"`         // The newest first, without the ones only counted
	OfflineCount   int            `json:"offline_count"`   // Disconnections in Outages
	OfflineSeconds int64          `json:"offline_seconds"` // Their time within the period
	FaultCount     int            `json:"fault_count"`     // Faults in Outages
	ShortCount     int            `json:"short_count"`     // Outages too short to list
	RestartCount   int            `json:"restart_count"`   // Disconnections put down to a CSMS restart, not listed
}

// OutageKind is what an outage is.
type OutageKind string

const (
	OutageKindOffline OutageKind = "OFFLINE" // The station wasn't connected
	OutageKindFaulted OutageKind = "FAULTED" // A connector reported a fault
)

// OutageRecord is an outage of a station, with its whole duration even when part of it is out of the period.
type OutageRecord struct {
	Kind         OutageKind `json:"kind"`
	ConnectorID  int        `json:"connector_id"`                        // Of a fault (0: the station itself)
	Start        string     `json:"start"`                               // RFC 3339
	StartBefore  bool       `json:"start_before"`                        // It started before Start, when it was first recorded
	End          *string    `json:"end" tstype:"string | null,required"` // null: it goes on
	Seconds      int64      `json:"seconds"`
	ErrorCode    string     `json:"error_code"`
	AfterRestart bool       `json:"after_restart"`
}

// This file holds the routes of the service.

package main

import (
	"net/http"
)

func (app *application) routes() http.Handler {
	h := app.handlers
	service := func(f http.HandlerFunc) http.Handler { return h.RequireService(f) }
	adminAPI := func(f http.HandlerFunc) http.Handler { return h.RequireAdminAPI(f) }
	adminPage := func(f http.HandlerFunc) http.Handler { return h.RequireAdmin(f) }

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.Handle("GET /assets/", app.ui.AssetsHandler())

	// region Machine API (HTTP Basic): the CSMS (neos-ocpp) and the notification service
	mux.Handle("GET /api/stream", service(h.Stream))
	mux.Handle("POST /v1/charge-point-update/{pool_code}/{station_name}/{connector_id}", service(h.ChargePointUpdate))
	mux.Handle("POST /v1/charging-session-update/{pool_code}/{station_name}/{connector_id}", service(h.ChargingSessionUpdate))
	mux.Handle("POST /v1/charging-session-backfill", service(h.ChargingSessionBackfill))
	mux.Handle("GET /api/pools/{pool_code}", service(h.PoolSetup))
	mux.Handle("GET /api/sessions/{pool_code}/{station_name}/{connector_id}/{transaction_id}/series", service(h.SessionSeries))
	mux.Handle("GET /api/payter-terminals", service(h.PayterTerminalsAPI))
	mux.Handle("POST /api/provision-cpo", service(h.ProvisionCPO))
	mux.Handle("POST /v1/trigger-task/pool-variable-cleanup", service(h.CleanupAllPools))
	mux.Handle("POST /v1/trigger-task/backup", service(h.BackupNow))
	mux.Handle("DELETE /v1/trigger-task/single-variable/{pool_code}/{variable}", service(h.DeletePoolVariable))
	// endregion

	// region Public station page (drivers): the page itself is served by the fallback, /{pool_code}/{station_name}
	mux.HandleFunc("GET /api/station/{pool_code}/{station_name}", h.StationLiveAPI)
	mux.HandleFunc("POST /api/charge-request", h.ChargeRequest)
	mux.HandleFunc("POST /api/stop-request", h.StopRequest)
	// endregion

	// region CPO management panel (embedded in the TagoIO dashboards): its own session, see handlers/panel.go
	mux.HandleFunc("GET /panel", h.PanelPage)
	mux.HandleFunc("POST /api/panel/session", h.PanelSessionAPI)
	mux.HandleFunc("GET /api/panel/{device_id}/overview", h.PanelOverviewAPI)
	mux.HandleFunc("GET /api/panel/{device_id}/stream", h.PanelStreamAPI)
	mux.HandleFunc("GET /api/panel/{device_id}/history", h.PanelHistoryAPI)
	mux.HandleFunc("GET /api/panel/{device_id}/history.csv", h.PanelHistoryCSVAPI)
	mux.HandleFunc("GET /api/panel/{device_id}/cards", h.PanelCardsAPI)
	mux.HandleFunc("POST /api/panel/{device_id}/cards", h.PanelCreateCardAPI)
	mux.HandleFunc("PUT /api/panel/{device_id}/cards/{card_id}", h.PanelUpdateCardAPI)
	mux.HandleFunc("DELETE /api/panel/{device_id}/cards/{card_id}", h.PanelDeleteCardAPI)
	mux.HandleFunc("PUT /api/panel/{device_id}/rates", h.PanelRatesAPI)
	mux.HandleFunc("PUT /api/panel/{device_id}/max-power", h.PanelMaxPowerAPI)
	mux.HandleFunc("PUT /api/panel/{device_id}/load-balancing-mode", h.PanelModeAPI)
	mux.HandleFunc("PUT /api/panel/{device_id}/cpo", h.PanelCPOAPI)
	mux.HandleFunc("POST /api/panel/{device_id}/stations/{station}/reset", h.PanelResetAPI)
	// endregion

	// region Admin pages and APIs
	mux.HandleFunc("GET /login", h.LoginPage)
	mux.HandleFunc("POST /api/login", h.LoginAPI)
	mux.HandleFunc("POST /api/logout", h.LogoutAPI)
	mux.Handle("GET /emsp-dashboard", adminPage(h.EmspPage))
	mux.Handle("GET /emsp-dashboard/audits", adminPage(h.AuditsPage))
	mux.Handle("GET /emsp-dashboard/audits/{pool_code}", adminPage(h.AuditsPage))
	mux.Handle("GET /emsp-dashboard/poster/{pool_code}/{station_name}", adminPage(h.PosterPage))
	mux.Handle("GET /emsp-dashboard/summary", adminPage(h.SummaryPage))
	mux.Handle("GET /emsp-dashboard/summary/{pool_code}", adminPage(h.SummaryPage))
	mux.Handle("GET /emsp-dashboard/stations", adminPage(h.StationsPage))
	mux.Handle("GET /emsp-dashboard/payter", adminPage(h.PayterPage))
	mux.Handle("GET /emsp-dashboard/payments", adminPage(h.PaymentsPage))
	mux.Handle("GET /emsp-dashboard/sessions/{transaction_id}", adminPage(h.SessionByTransactionPage))
	mux.Handle("GET /emsp-dashboard/sessions/{pool_code}/{station_name}/{connector_id}/{transaction_id}", adminPage(h.SessionPage))
	mux.Handle("GET /api/admin/station-link", adminAPI(h.StationLinkAPI))
	mux.Handle("GET /api/admin/qr/{pool_code}/{station_name}", adminAPI(h.QRImage))
	mux.Handle("DELETE /api/admin/stations/{pool_code}/{station_name}", adminAPI(h.DeleteStationAPI))
	mux.Handle("GET /api/admin/audits/{session_id}/export", adminAPI(h.AuditExport))
	mux.Handle("PUT /api/admin/audits/{session_id}/card-alias", adminAPI(h.CorrectAuditCardAliasAPI))
	mux.Handle("POST /api/admin/pools/{pool_code}/users", adminAPI(h.LinkPoolUserAPI))
	mux.Handle("GET /api/admin/database/snapshot", adminAPI(h.DatabaseSnapshotAPI))
	mux.Handle("PUT /api/admin/payter-terminals/{serial_number}", adminAPI(h.SavePayterTerminalAPI))
	mux.Handle("DELETE /api/admin/payter-terminals/{serial_number}", adminAPI(h.DeactivatePayterTerminalAPI))
	mux.Handle("GET /api/admin/reports/summary", adminAPI(h.SummaryAPI))
	mux.Handle("GET /api/admin/outages", adminAPI(h.OutagesAPI))
	mux.Handle("GET /api/admin/payments", adminAPI(h.PaymentsAPI))
	mux.Handle("GET /api/admin/sessions/{pool_code}/{station_name}/{connector_id}/{transaction_id}/payments", adminAPI(h.SessionPaymentsAPI))
	// endregion

	// region Read-only TagoIO inspection: the service credentials (the `server tagoio` command) and the admin session
	mux.Handle("GET /api/tagoio/devices", service(h.TagoDevicesAPI))
	mux.Handle("GET /api/tagoio/pools/{pool_code}", service(h.TagoPoolAPI))
	mux.Handle("GET /api/tagoio/users", service(h.TagoUsersAPI))
	mux.Handle("GET /api/admin/tagoio/devices", adminAPI(h.TagoDevicesAPI))
	mux.Handle("GET /api/admin/tagoio/pools/{pool_code}", adminAPI(h.TagoPoolAPI))
	mux.Handle("GET /api/admin/tagoio/users", adminAPI(h.TagoUsersAPI))
	// endregion

	mux.HandleFunc("/", h.Fallback)

	// Rejects cross-site browser requests that change state (Sec-Fetch-Site / Origin); requests without those
	// headers, such as the CSMS's, pass.
	return securityHeaders(http.NewCrossOriginProtection().Handler(mux))
}

// securityHeaders adds the headers every answer carries: no MIME sniffing, no framing (clickjacking), and no
// referrer sent to other sites.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

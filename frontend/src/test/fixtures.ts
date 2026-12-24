// View models of the page tests, shaped like the Go server's (internal/handlers, internal/dto).

import type { AuditSession, PaymentRecord, PayterTerminal, StationLive, StationPage } from '$lib/contract.gen';

/** An active Payter terminal of pool 221006 without stations, unless overridden. */
export function payterTerminal(overrides: Partial<PayterTerminal> = {}): PayterTerminal {
	return {
		serial_number: 'P6X0000000001',
		pool_code: 221006,
		is_pool_shared: false,
		linked_stations: [],
		is_active: true,
		updated_at: '2026-11-02 18:00:00',
		...overrides
	};
}

/** The live part of a station page: an available connector of a loaded pool, unless overridden. */
export function stationLive(overrides: Partial<StationLive> = {}): StationLive {
	return {
		config_loaded: true,
		status: 'Available',
		panel: 'plug_in',
		session_card: 'none',
		show_metrics: false,
		metrics: null,
		operator: {
			name: 'Velo Energy',
			fiscal_id: 'B00000000',
			address: 'Calle Mayor 1, Madrid',
			phone: '900 000 000',
			phone_href: 'tel:+34900000000',
			email: 'info@example.com',
			email_href: 'mailto:info@example.com',
			web: 'https://example.com'
		},
		rates: { off_peak: 0.25, flat: 0.35, peak: 0.45, vat_percent: 21, preauth_amount: 50 },
		...overrides
	};
}

/** The station page of connector 1 of station EVC01 (pool 12). */
export function stationPage(live: StationLive = stationLive()): StationPage {
	return {
		pool_code: 12,
		station_name: 'EVC01',
		connector_id: 1,
		connectors: [],
		poll_url: '/api/station/12/EVC01?cid=1',
		bands: [
			{ band: 'off_peak', from_hour: 0, to_hour: 8 },
			{ band: 'flat', from_hour: 8, to_hour: 10 },
			{ band: 'peak', from_hour: 10, to_hour: 14 },
			{ band: 'flat', from_hour: 14, to_hour: 18 },
			{ band: 'peak', from_hour: 18, to_hour: 22 },
			{ band: 'flat', from_hour: 22, to_hour: 24 }
		],
		live
	};
}

/** A finished session of the audits page. */
export function auditSession(overrides: Partial<AuditSession> = {}): AuditSession {
	const transactionId = overrides.transaction_id ?? 7783;
	return {
		transaction_id: transactionId,
		pool_code: 12,
		station_name: 'EVC01',
		connector_id: 1,
		card_alias: 'Pago TPV',
		start_date: '2026-10-20 18:30',
		time_band: '2.0TD',
		total_energy_kwh: 12.345,
		cost: 4.32,
		export_url: `/api/admin/audits/${transactionId}/export`,
		session_url: `/emsp-dashboard/sessions/12/EVC01/1/${transactionId}`,
		off_peak_wh: 0,
		flat_wh: 2345,
		peak_wh: 10000,
		rate_off_peak: 0.25,
		rate_flat: 0.35,
		rate_peak: 0.45,
		...overrides
	};
}

/** A payment of the payments page: a committed LIVE Paycomet payment, with its session. */
export function paymentRecord(overrides: Partial<PaymentRecord> = {}): PaymentRecord {
	return {
		id: 1,
		created_at: '2026-11-05T10:00:00+00:00',
		updated_at: '2026-11-05T10:00:00+00:00',
		pool_code: 221006,
		cpo_name: 'Residencia',
		station_name: '22V20537CCPOS',
		connector_id: 1,
		platform: 'PAYCOMET',
		category: 'LIVE',
		status: 'COMMITTED',
		limit: 4000,
		amount: 1234,
		currency: 'EUR',
		transaction_id: 4321,
		session_energy: 9870,
		session_cost: '12.34',
		order: '1221006ABCDEF0000SNA',
		card_brand: 'VISA',
		terminal: null,
		error_stage: null,
		error_code: null,
		error_message: null,
		error_at: null,
		...overrides
	};
}

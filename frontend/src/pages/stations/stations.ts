// Logic of the stations page: how long an outage lasts, and which of the offline stations are recent or old.

import type { OfflineStation, OutageRecord, PoolOption, StationsPage } from '$lib/contract.gen';
import { m } from '$lib/paraglide/messages';
import { addDays, formatDateTime } from '../payments/payments';

export const DEFAULT_RANGE_DAYS = 30;

/** Widest range the API takes. */
export const MAX_RANGE_DAYS = 366;

/** Offline for less than this, a station may come back by itself: the monitoring only warns after it, too. */
export const RECENT_HOURS = 12;

/** Offline for more than this, a station is shown apart: it hides the ones that have just stopped answering. */
export const OLD_DAYS = 30;

/** The last DEFAULT_RANGE_DAYS days, today included. */
export function defaultRange(today: string): { from: string; to: string } {
	return { from: addDays(today, 1 - DEFAULT_RANGE_DAYS), to: today };
}

/** A duration in its two largest units, "3 d 4 h", "2 h 15 min", "8 min". */
export function formatDuration(seconds: number): string {
	const minutes = Math.max(0, Math.floor(seconds / 60));
	const [days, hours, rest] = [Math.floor(minutes / 1440), Math.floor((minutes % 1440) / 60), minutes % 60];
	if (days > 0) return hours > 0 ? `${days} d ${hours} h` : `${days} d`;
	if (hours > 0) return rest > 0 ? `${hours} h ${rest} min` : `${hours} h`;
	return minutes > 0 ? `${minutes} min` : '< 1 min';
}

/** Seconds from an instant to another, both ISO 8601. */
export function secondsBetween(start: string, end: string): number {
	return (Date.parse(end) - Date.parse(start)) / 1000;
}

/** Whether a station is offline for less than RECENT_HOURS. */
export function isRecent(station: OfflineStation, now: string): boolean {
	return station.since !== null && secondsBetween(station.since, now) < RECENT_HOURS * 3600;
}

/**
 * Splits the offline stations in those to look at, the last to drop first, and those offline for over OLD_DAYS. The
 * ones offline since before it was recorded are old once the recording itself is.
 */
export function splitOffline(stations: OfflineStation[], now: string, recordedSince: string) {
	const age = (s: OfflineStation) => secondsBetween(s.since ?? recordedSince, now);
	const byAge = (a: OfflineStation, b: OfflineStation) => age(a) - age(b);
	const old = (s: OfflineStation) => age(s) > OLD_DAYS * 86400;
	return { current: stations.filter((s) => !old(s)).sort(byAge), old: stations.filter(old).sort(byAge) };
}

/** When an outage started, or "Antes del ..." when it was already going on the first time it was recorded. */
export function formatStart(start: string, before: boolean): string {
	return before ? m.stations_since_unknown({ date: formatDateTime(start) }) : formatDateTime(start);
}

/** Why the connections shown can't be trusted. */
export function checkWarning(view: StationsPage): string {
	if (view.check === 'disabled') return m.stations_check_disabled();
	return view.checked_at ? m.stations_check_stale({ time: formatDateTime(view.checked_at) }) : m.stations_check_never();
}

/** "221006 · Operator", or the code alone while the operator is unknown. */
export function poolLabel(pool: PoolOption): string {
	return pool.cpo_name ? `${pool.pool_code} · ${pool.cpo_name}` : String(pool.pool_code);
}

/** A connector as people name it; connector 0 is the station itself. */
export function connectorLabel(id: number): string {
	return id === 0 ? m.stations_whole() : m.stations_connector({ id: String(id) });
}

export function kindLabel(outage: OutageRecord): string {
	return outage.kind === 'OFFLINE' ? m.stations_kind_offline() : m.stations_kind_fault({ where: connectorLabel(outage.connector_id) });
}

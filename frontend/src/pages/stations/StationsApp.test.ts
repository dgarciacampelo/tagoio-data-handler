import { flushSync } from 'svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { OutagesResult, StationsPage } from '$lib/contract.gen';
import { m } from '$lib/paraglide/messages';
import { setPageData } from '../../test/bootstrap';
import { stubFetch } from '../../test/fetch';
import { cleanup, render, textOf } from '../../test/render';
import StationsApp from './StationsApp.svelte';

vi.mock('$lib/bootstrap', () => import('../../test/bootstrap'));

afterEach(cleanup);

const page: StationsPage = {
	today: '2026-12-25',
	now: '2026-12-25T12:00:00Z',
	recorded_since: '2026-12-20T09:00:00Z',
	check: 'done',
	checked_at: '2026-12-25T11:59:00Z',
	stations: 9,
	offline: [
		{ pool_code: 990001, cpo_name: 'Residencia', station_name: 'UNKNOWN', since: null, after_restart: false },
		{ pool_code: 990001, cpo_name: 'Residencia', station_name: 'LATE', since: '2026-12-25T09:30:00Z', after_restart: true }
	],
	faults: [
		{ pool_code: 990002, cpo_name: '', station_name: 'BROKEN', connector_id: 0, error_code: 'GroundFailure', since: '2026-12-24T12:00:00Z', since_before: true }
	],
	pools: [{ pool_code: 990001, cpo_name: 'Residencia' }]
};

const history: OutagesResult = {
	stations: [
		{
			pool_code: 990001,
			cpo_name: 'Residencia',
			station_name: 'LATE',
			outages: [
				{ kind: 'OFFLINE', connector_id: 0, start: '2026-12-25T09:30:00Z', start_before: false, end: null, seconds: 9000, error_code: '', after_restart: true },
				{ kind: 'FAULTED', connector_id: 2, start: '2026-12-22T09:30:00Z', start_before: false, end: '2026-12-22T10:30:00Z', seconds: 3600, error_code: 'GroundFailure', after_restart: false }
			],
			offline_count: 1,
			offline_seconds: 9000,
			fault_count: 1,
			short_count: 4,
			restart_count: 3
		}
	],
	short_minutes: 5,
	restart_minutes: 90
};

async function settle(): Promise<void> {
	await new Promise((resolve) => setTimeout(resolve, 0));
	flushSync();
}

async function renderPage(view: StationsPage = page, body: OutagesResult = history) {
	const fetch = stubFetch(() => ({ body }));
	setPageData(view);
	const target = render(StationsApp, {});
	await settle();
	return { target, fetch };
}

describe('StationsApp', () => {
	it('shows what is down now, and since when', async () => {
		const { target } = await renderPage();

		expect(textOf(target.querySelector('[data-summary]'))).toBe(m.stations_summary({ offline: '2', total: '9' }));
		const late = textOf(target.querySelector('[data-offline="LATE"]'));
		expect(late).toContain('25/12/2026, 10:30');
		expect(late).toContain('2 h 30 min');
		expect(late).toContain(m.stations_recent());
		expect(late).toContain(m.stations_after_restart());
		expect(textOf(target.querySelector('[data-offline="UNKNOWN"]'))).toContain(m.stations_since_unknown({ date: '20/12/2026, 10:00' }));
		const fault = textOf(target.querySelector('[data-fault="BROKEN"]'));
		expect(fault).toContain(m.stations_whole());
		expect(fault).toContain('GroundFailure');
		expect(fault).toContain(m.stations_since_unknown({ date: '24/12/2026, 13:00' }));
		expect(target.querySelector('[data-check]')).toBeNull();
	});

	it('loads the last 30 days and opens the outages of a station', async () => {
		const { target, fetch } = await renderPage();

		expect(fetch.mock.calls[0][0]).toBe('/api/admin/outages?from=2026-11-26&to=2026-12-25');
		expect(target.querySelector('[data-outages]')).toBeNull();
		target.querySelector<HTMLButtonElement>('[data-history="LATE"] button')!.click();
		flushSync();

		const outages = textOf(target.querySelector('[data-outages="LATE"]'));
		expect(outages).toContain(m.stations_ongoing());
		expect(outages).toContain(m.stations_kind_fault({ where: m.stations_connector({ id: '2' }) }));
	});

	it('asks for the chosen pool', async () => {
		const { target, fetch } = await renderPage();

		const select = target.querySelector<HTMLSelectElement>('#stations-pool')!;
		select.selectedIndex = [...select.options].findIndex((o) => o.value === '990001');
		select.dispatchEvent(new Event('change', { bubbles: true }));
		flushSync();
		target.querySelector('form')!.dispatchEvent(new SubmitEvent('submit', { bubbles: true, cancelable: true }));
		await settle();

		expect(fetch.mock.calls[1][0]).toBe('/api/admin/outages?from=2026-11-26&to=2026-12-25&pool_code=990001');
	});

	it('says so when everything is connected and nothing was recorded', async () => {
		const { target } = await renderPage(
			{ ...page, offline: [], faults: [] },
			{ stations: [], short_minutes: 5, restart_minutes: 90 }
		);

		const text = textOf(target);
		for (const message of [m.stations_offline_none(), m.stations_faults_none(), m.stations_history_empty()]) {
			expect(text).toContain(message);
		}
	});

	it.each([
		['stale', '2026-12-25T08:00:00Z', m.stations_check_stale({ time: '25/12/2026, 09:00' })],
		['stale', null, m.stations_check_never()],
		['disabled', null, m.stations_check_disabled()]
	] as const)('does not claim that everything is connected when the check is %s (%s)', async (check, checkedAt, warning) => {
		const { target } = await renderPage({ ...page, offline: [], check, checked_at: checkedAt });

		expect(textOf(target.querySelector('[data-check]'))).toBe(warning);
		expect(textOf(target)).not.toContain(m.stations_offline_none());
		expect(textOf(target)).toContain(m.stations_offline_unknown());
	});

	it('removes the previous outages when a search fails', async () => {
		let status = 200;
		stubFetch(() => ({ status, body: status === 200 ? history : { error: { code: 'internal_error', message: '' } } }));
		setPageData(page);
		const target = render(StationsApp, {});
		await settle();
		expect(target.querySelector('[data-history]')).not.toBeNull();

		status = 500;
		target.querySelector('form')!.dispatchEvent(new SubmitEvent('submit', { bubbles: true, cancelable: true }));
		await settle();
		expect(target.querySelector('[data-history]')).toBeNull();
		expect(target.querySelector('form ~ [role="alert"]')).not.toBeNull();
	});
});

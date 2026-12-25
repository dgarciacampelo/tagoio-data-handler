import { flushSync } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReportTotals, SummaryPage, SummaryResult } from '$lib/contract.gen';
import { m } from '$lib/paraglide/messages';
import { setPageData } from '../../test/bootstrap';
import { stubFetch } from '../../test/fetch';
import { cleanup, render, textOf } from '../../test/render';
import SummaryApp from './SummaryApp.svelte';

vi.mock('$lib/bootstrap', () => import('../../test/bootstrap'));

const page: SummaryPage = { configured: true, today: '2026-12-25', pool_code: 0 };

function totals(overrides: Partial<ReportTotals> = {}): ReportTotals {
	return { charges: 0, attempts: 0, energy: 0, value: 0, collected: 0, ...overrides };
}

function summary(overrides: Partial<SummaryResult> = {}): SummaryResult {
	return {
		read_at: '2026-12-25T10:00:00Z',
		stale: false,
		name: '',
		totals: totals({ charges: 1880, attempts: 40, energy: 20_000_000, value: 800_000, collected: 123_456 }),
		previous: totals({ charges: 2000, energy: 19_000_000, collected: 100_000 }),
		offline: 2,
		monthly: true,
		steps: [
			{ start: '2026-01-01', totals: totals({ charges: 10, energy: 100_000 }) },
			{ start: '2026-02-01', totals: totals({ charges: 20, energy: 50_000, collected: 1234 }) }
		],
		kinds: [{ kind: 'free', totals: totals({ charges: 900, energy: 9_000_000 }) }],
		installations: [
			{ pool_code: 990001, name: 'Campsite', totals: totals({ charges: 5, energy: 1000 }), last_charge: '2026-12-24T18:00:00Z', stations: 3, connected: 1 }
		],
		stations: [],
		bands: { off_peak: 5_000_000, flat: 0, peak: 5_000_000, unknown: 10_000_000 },
		stop_motives: [{ motive: 'CAR', charges: 1800 }, { motive: '', charges: 80 }],
		silent: [{ pool_code: 990002, name: '', last_charge: '2026-10-01T10:00:00Z', totals: totals({ charges: 50, collected: 10_000 }), stations: 2, connected: 1 }],
		review: [
			{ transaction_id: 77, pool_code: 990001, name: 'Campsite', station_name: 'ST1', connector_id: 1, start: '2026-08-01T10:00:00Z', energy: 10_000, value: 500, collected: 0, issues: ['not_collected'] },
			{ transaction_id: 75, pool_code: 990001, name: 'Campsite', station_name: 'ST1', connector_id: 1, start: '2026-07-01T10:00:00Z', energy: 10_000, value: 500, collected: 200, issues: ['collected_short'] },
			{ transaction_id: 76, pool_code: 990001, name: 'Campsite', station_name: 'ST1', connector_id: 1, start: '2026-06-01T10:00:00Z', energy: 500_000, value: 0, collected: 0, issues: ['energy_high'] }
		],
		review_count: 90,
		pools: [{ pool_code: 990001, cpo_name: 'Campsite' }, { pool_code: 990002, cpo_name: '' }],
		...overrides
	};
}

async function settle(): Promise<void> {
	await new Promise((resolve) => setTimeout(resolve, 0));
	flushSync();
}

async function renderPage(view: SummaryPage = page, body: SummaryResult = summary()) {
	const fetch = stubFetch(() => ({ body }));
	setPageData(view);
	const target = render(SummaryApp, {});
	await settle();
	return { target, fetch };
}

beforeEach(() => window.history.replaceState(null, '', '/emsp-dashboard/summary'));
afterEach(cleanup);

describe('SummaryApp', () => {
	it('shows this year against the same part of the last one', async () => {
		const { target, fetch } = await renderPage();

		expect(fetch.mock.calls[0][0]).toBe('/api/admin/reports/summary?from=2026-01-01&to=2026-12-25');
		const charges = textOf(target.querySelector(`[data-tile="${m.summary_charges()}"]`));
		expect(charges).toContain('1.880');
		expect(charges).toContain(m.summary_change({ change: '−6 %', previous: '2.000' }));
		expect(charges).toContain(m.summary_attempts({ count: '40' }));
		expect(textOf(target.querySelector(`[data-tile="${m.summary_collected()}"]`))).toContain('1.234,56 €');
		expect(textOf(target.querySelector(`[data-tile="${m.summary_value()}"]`))).toContain(m.summary_value_hint());
		expect(textOf(target.querySelector('[data-silent="990002"]'))).toContain(m.summary_installation({ pool: '990002' }));
	});

	it('keeps the period in the address and in the links to each installation', async () => {
		const { target, fetch } = await renderPage();
		const lastMonth = [...target.querySelectorAll('button')].find((b) => textOf(b) === m.summary_last_month())!;

		lastMonth.click();
		flushSync();
		await settle();

		expect(fetch.mock.calls[1][0]).toBe('/api/admin/reports/summary?from=2026-11-01&to=2026-11-30');
		expect(window.location.search).toBe('?from=2026-11-01&to=2026-11-30');
		expect(lastMonth.getAttribute('aria-pressed')).toBe('true');
		expect(target.querySelector('[data-installation="990001"] a')?.getAttribute('href')).toBe(
			'/emsp-dashboard/summary/990001?from=2026-11-01&to=2026-11-30'
		);
	});

	it('links to the period of the figures, not to the one being typed', async () => {
		const { target } = await renderPage();
		const field = target.querySelector<HTMLInputElement>('#summary-from')!;
		field.value = '2026-06-01';
		field.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		expect(target.querySelector('[data-installation="990001"] a')?.getAttribute('href')).toContain('from=2026-01-01');
		expect(textOf(target.querySelector('[data-read-at]'))).toContain(m.summary_period({ from: '01/01/2026', to: '25/12/2026' }));
	});

	it('goes to the chosen installation only when the search is sent', async () => {
		const { target, fetch } = await renderPage();
		const visited: string[] = [];
		vi.spyOn(window.location, 'assign').mockImplementation((url) => void visited.push(String(url)));
		const select = target.querySelector<HTMLSelectElement>('#summary-pool')!;
		select.selectedIndex = [...select.options].findIndex((o) => o.value === '990002');
		select.dispatchEvent(new Event('change', { bubbles: true }));
		flushSync();
		expect(visited).toEqual([]);

		target.querySelector('form')!.dispatchEvent(new SubmitEvent('submit', { bubbles: true, cancelable: true }));
		expect(visited).toEqual(['/emsp-dashboard/summary/990002?from=2026-01-01&to=2026-12-25']);
		expect(fetch.mock.calls).toHaveLength(1);
	});

	it('draws the chosen figure, and shows the value of a bar', async () => {
		const { target } = await renderPage();
		expect(target.querySelectorAll('[data-bar]')).toHaveLength(2);

		target.querySelector<HTMLButtonElement>('[data-metric="collected"]')!.click();
		flushSync();
		expect([...target.querySelectorAll('[data-bar]')].map((b) => b.getAttribute('data-bar'))).toEqual(['2026-02-01']);

		target.querySelector('[data-slot="2026-02-01"]')!.dispatchEvent(new PointerEvent('pointerenter'));
		flushSync();
		expect(textOf(target.querySelector('[data-tooltip]'))).toBe('febrero de 2026: 12,34 €');
	});

	it('draws the energy and the charges together', async () => {
		const { target } = await renderPage();
		expect(target.querySelector('[data-line]')).toBeNull();

		target.querySelector<HTMLButtonElement>('[data-metric="both"]')!.click();
		flushSync();
		expect(target.querySelectorAll('[data-bar]')).toHaveLength(2);
		expect(target.querySelector('[data-line]')?.getAttribute('points')?.split(' ')).toHaveLength(2);
		expect(target.querySelectorAll('[data-right-label]')).toHaveLength(5);
		expect(textOf(target.querySelector('[data-legend]'))).toContain(m.summary_axis_right({ label: m.summary_charges() }));

		target.querySelector('[data-slot="2026-01-01"]')!.dispatchEvent(new PointerEvent('pointerenter'));
		flushSync();
		expect(textOf(target.querySelector('[data-tooltip]'))).toBe('enero de 2026: 100 kWh · 10 recargas');
	});

	it('lists what is to be reviewed, with the money that was not collected', async () => {
		const { target } = await renderPage();
		const review = textOf(target.querySelector('[data-review]'));

		expect(review).toContain(m.summary_review({ count: '90' }));
		expect(review).toContain(m.summary_not_collected_total({ total: '8,00 €' }));
		expect(review).toContain(m.summary_review_truncated({ count: '3' }));
		expect(textOf(target.querySelector('[data-review-charge="76"]'))).toContain(m.summary_issue_energy_high());
	});

	it('shows every station of an installation, used or not', async () => {
		const { target, fetch } = await renderPage(
			{ ...page, pool_code: 990001 },
			summary({
				name: 'Campsite',
				previous: null,
				installations: [],
				silent: [],
				stations: [
					{ station_name: 'UP', model: 'Vendor Duo', connection: 'online', totals: totals({ charges: 5 }), last_charge: '2026-12-24T18:00:00Z' },
					{ station_name: 'NEW', model: '', connection: 'never', totals: totals(), last_charge: null }
				]
			})
		);

		expect(fetch.mock.calls[0][0]).toBe('/api/admin/reports/summary?from=2026-01-01&to=2026-12-25&pool_code=990001');
		expect(textOf(target.querySelector('h1'))).toBe('Campsite');
		expect(textOf(target.querySelector(`[data-tile="${m.summary_charges()}"]`))).toContain(m.summary_change_none());
		const unused = textOf(target.querySelector('[data-station="NEW"]'));
		expect(unused).toContain(m.summary_connection_never());
		expect(unused).toContain(m.summary_never_charged());
		expect(target.querySelector('[data-all]')?.getAttribute('href')).toBe('/emsp-dashboard/summary?from=2026-01-01&to=2026-12-25');
	});

	it('says that the data is old, or that there is none', async () => {
		const { target } = await renderPage(page, summary({ stale: true }));
		expect(textOf(target.querySelector('[data-read-at]'))).toContain(m.summary_stale({ time: '25/12/2026, 11:00' }));
		cleanup();

		stubFetch(() => ({ status: 503, body: { error: { code: 'service_unavailable', message: '' } } }));
		setPageData(page);
		const failed = render(SummaryApp, {});
		await settle();
		expect(failed.querySelector('[role="alert"]')).not.toBeNull();
		expect(failed.querySelector('[data-chart]')).toBeNull();
	});

	it('ignores the answer of a period that is no longer the one chosen', async () => {
		stubFetch((url) =>
			url.includes('from=2025-01-01')
				? { body: summary({ totals: totals({ charges: 1 }) }) }
				: { body: summary({ totals: totals({ charges: 999 }) }), delay: 20 }
		);
		setPageData(page);
		const target = render(SummaryApp, {}); // Asks for this year, slowly
		[...target.querySelectorAll('button')].find((b) => textOf(b) === m.summary_last_year())!.click();
		await new Promise((resolve) => setTimeout(resolve, 40));
		flushSync();

		expect(textOf(target.querySelector(`[data-tile="${m.summary_charges()}"] p:nth-child(2)`))).toBe('1');
	});
});

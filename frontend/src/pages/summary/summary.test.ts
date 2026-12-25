import { describe, expect, it } from 'vitest';
import type { ReportStep } from '$lib/contract.gen';
import { m } from '$lib/paraglide/messages';
import { CHART, chartGeometry, changeText, formatCount, formatEuros, formatKWh, initialRange, presets, stepName, stepTick } from './summary';

function step(start: string, energy: number, charges = 0, collected = 0): ReportStep {
	return { start, totals: { charges, attempts: 0, energy, value: 0, collected } };
}

describe('presets', () => {
	it('go from month to month and year to year', () => {
		const ranges = Object.fromEntries(presets('2026-12-25').map((p) => [p.label(), p.range]));
		expect(ranges[m.summary_this_month()]).toEqual({ from: '2026-12-01', to: '2026-12-25' });
		expect(ranges[m.summary_last_month()]).toEqual({ from: '2026-11-01', to: '2026-11-30' });
		expect(ranges[m.summary_last_year()]).toEqual({ from: '2025-01-01', to: '2025-12-31' });
	});

	it('take December and the leap February as the month before', () => {
		expect(presets('2027-01-02')[1].range).toEqual({ from: '2026-12-01', to: '2026-12-31' });
		expect(presets('2028-03-31')[1].range).toEqual({ from: '2028-02-01', to: '2028-02-29' });
	});
});

it('the address gives the period, or this year when it is not one', () => {
	expect(initialRange('?from=2026-03-01&to=2026-03-31', '2026-12-25')).toEqual({ from: '2026-03-01', to: '2026-03-31' });
	for (const search of ['', '?from=2026-03-01', '?from=x&to=y', '?from=2026-04-01&to=2026-03-01']) {
		expect(initialRange(search, '2026-12-25')).toEqual({ from: '2026-01-01', to: '2026-12-25' });
	}
});

it('writes the figures the Spanish way, grouping also four digits', () => {
	expect(formatCount(1234)).toBe('1.234');
	expect(formatKWh(12_345_600)).toBe('12.346 kWh');
	expect(formatKWh(7_650)).toBe('7,7 kWh');
	expect(formatKWh(0)).toBe('0 kWh');
	expect(formatEuros(123_456)).toBe('1.234,56 €');
	expect(formatEuros(5)).toBe('0,05 €');
	expect(formatEuros(123_456_789)).toBe('1.234.567,89 €');
});

it('says how a figure changed, and when it cannot be compared', () => {
	expect(changeText(110, 100, formatCount)).toBe(m.summary_change({ change: '+10 %', previous: '100' }));
	expect(changeText(1880, 2000, formatCount)).toBe(m.summary_change({ change: '−6 %', previous: '2.000' }));
	expect(changeText(1001, 1000, formatCount)).toBe(m.summary_change_same());
	expect(changeText(0, 0, formatCount)).toBe(m.summary_change_same());
	expect(changeText(5, 0, formatCount)).toBe(m.summary_change_from_zero());
	expect(changeText(5, undefined, formatCount)).toBe(m.summary_change_none());
});

describe('the bars', () => {
	it('share a scale from zero and stay inside the plot', () => {
		const { bars, gridlines } = chartGeometry([step('2026-01-01', 5_000_000), step('2026-02-01', 0), step('2026-03-01', 10_000_000)], 'energy', true);

		const base = CHART.height - CHART.bottom;
		expect(bars.map((b) => Math.round(b.height * 100) / 100)).toEqual([bars[2].height / 2, 0, bars[2].height].map((h) => Math.round(h * 100) / 100));
		expect(bars[2].y).toBeGreaterThanOrEqual(CHART.top);
		expect(bars[2].y + bars[2].height).toBeCloseTo(base);
		expect(gridlines[0]).toEqual({ y: base, label: '0', rightLabel: '' });
		expect(gridlines.at(-1)?.y).toBeCloseTo(CHART.top);
	});

	it('have no fractional charges in the scale, nor an empty one', () => {
		expect(chartGeometry([step('2026-01-01', 0, 2)], 'charges', true).gridlines.map((l) => l.label)).toEqual(['0', '1', '2', '3', '4']);
		expect(chartGeometry([step('2026-01-01', 0)], 'collected', true).bars[0].height).toBe(0);
		expect(chartGeometry([], 'energy', true).bars).toEqual([]);
	});

	it('share the gridlines with a line of its own scale, over their middle', () => {
		const steps = [step('2026-01-01', 5_000_000, 90), step('2026-02-01', 10_000_000, 30)];
		const { bars, line, gridlines, plotRight } = chartGeometry(steps, 'energy', true, 'charges');

		expect(gridlines.map((l) => l.rightLabel)).toEqual(['0', '25', '50', '75', '100']);
		expect(line!.points.map((p) => p.x)).toEqual(bars.map((b) => b.barX + b.width / 2));
		expect(line!.points[0].y).toBeLessThan(line!.points[1].y); // More charges, with less energy
		expect(plotRight).toBeLessThan(CHART.width - CHART.right);
		expect(chartGeometry(steps, 'energy', true).line).toBeUndefined();
	});

	it('label only what fits', () => {
		const days = Array.from({ length: 62 }, (_, i) => step(new Date(Date.UTC(2026, 6, 1 + i)).toISOString().slice(0, 10), 1000));
		const labels = chartGeometry(days, 'energy', false).bars.filter((b) => b.tick);
		expect(labels.length).toBeLessThanOrEqual(19);
		expect(labels[0].tick).toBe('1/7');
	});
});

it('names the steps', () => {
	expect(stepName('2026-03-01', true)).toBe('marzo de 2026');
	expect(stepName('2026-03-02', false)).toContain('2 de marzo de 2026');
	expect([stepTick('2025-11-01', 0, true), stepTick('2025-12-01', 1, true), stepTick('2026-01-01', 2, true)]).toEqual(['nov 25', 'dic', 'ene 26']);
	expect(stepTick('2026-03-09', 3, false)).toBe('9/3');
});

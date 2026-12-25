// Logic of the summary page: the periods to choose from, how the figures and their change are written, and the geometry of
// the bars.

import type { ChargeIssue, ChargeKind, ReportStep, StationConnection } from '$lib/contract.gen';
import { formatFixed, formatUpTo } from '$lib/format';
import { m } from '$lib/paraglide/messages';
import { decimals, niceMax } from '../session/chart';

/** The first charges of the CSMS are of August 2023. */
export const FIRST_DAY = '2023-08-01';

export interface Range {
	from: string; // "2006-01-02"
	to: string;
}

const pad = (n: number) => String(n).padStart(2, '0');

/** The periods of the buttons, for a day "2006-01-02". The ones going on end today. */
export function presets(today: string): { label: () => string; range: Range }[] {
	const [year, month] = today.split('-').map(Number);
	const lastMonth = month === 1 ? { year: year - 1, month: 12 } : { year, month: month - 1 };
	const lastDay = new Date(Date.UTC(lastMonth.year, lastMonth.month, 0)).getUTCDate();
	const lastMonthStart = `${lastMonth.year}-${pad(lastMonth.month)}`;
	return [
		{ label: m.summary_this_month, range: { from: `${today.slice(0, 7)}-01`, to: today } },
		{ label: m.summary_last_month, range: { from: `${lastMonthStart}-01`, to: `${lastMonthStart}-${pad(lastDay)}` } },
		{ label: m.summary_this_year, range: { from: `${year}-01-01`, to: today } },
		{ label: m.summary_last_year, range: { from: `${year - 1}-01-01`, to: `${year - 1}-12-31` } },
		{ label: m.summary_everything, range: { from: FIRST_DAY, to: today } }
	];
}

const datePattern = /^\d{4}-\d{2}-\d{2}$/;

/** The period of the page's address, or this year. */
export function initialRange(search: string, today: string): Range {
	const params = new URLSearchParams(search);
	const [from, to] = [params.get('from') ?? '', params.get('to') ?? ''];
	return datePattern.test(from) && datePattern.test(to) && from <= to ? { from, to } : presets(today)[2].range;
}

// region Figures

/** The figures of the totals that the page draws. */
export type Metric = 'energy' | 'charges' | 'collected';

/** What the chart shows: a figure, or the energy as bars with the charges as a line. */
export type ChartView = Metric | 'both';

const count = new Intl.NumberFormat('es-ES', { useGrouping: true });

export function formatCount(n: number): string {
	return count.format(n);
}

/** Wh as whole kWh, "12.345 kWh"; with a decimal under 100 kWh. */
export function formatKWh(wh: number): string {
	const kwh = wh / 1000;
	return `${Math.abs(kwh) < 100 ? formatUpTo(kwh, 1) : count.format(Math.round(kwh))} kWh`;
}

/** Cents as euros, "1.234,56 €". */
export function formatEuros(cents: number): string {
	const [whole, fraction] = formatFixed(Math.abs(cents) / 100, 2).replaceAll('.', '').split(',');
	return `${cents < 0 ? '-' : ''}${count.format(Number(whole))},${fraction} €`;
}

export const METRICS: Record<Metric, { label: () => string; unit: string; format: (value: number) => string }> = {
	energy: { label: m.summary_energy, unit: 'kWh', format: formatKWh },
	charges: { label: m.summary_charges, unit: '', format: formatCount },
	collected: { label: m.summary_collected, unit: '€', format: formatEuros }
};

/** How a figure changed since the year before, in words. */
export function changeText(current: number, previous: number | undefined, format: (value: number) => string): string {
	if (previous === undefined) return m.summary_change_none();
	if (previous === 0) return current === 0 ? m.summary_change_same() : m.summary_change_from_zero();
	const percent = Math.round(((current - previous) / previous) * 100);
	if (percent === 0) return m.summary_change_same();
	return m.summary_change({ change: `${percent > 0 ? '+' : '−'}${count.format(Math.abs(percent))} %`, previous: format(previous) });
}

// endregion

// region Labels

/** A day "2006-01-02" as "02/01/2006". */
export function formatDay(day: string): string {
	return day.split('-').reverse().join('/');
}

export const KIND_LABELS: Record<ChargeKind, () => string> = {
	free: m.summary_kind_free,
	card: m.summary_kind_card,
	payment: m.summary_kind_payment,
	other: m.summary_kind_other
};

export const ISSUE_LABELS: Record<ChargeIssue, () => string> = {
	energy_high: m.summary_issue_energy_high,
	energy_negative: m.summary_issue_energy_negative,
	unfinished: m.summary_issue_unfinished,
	cost_high: m.summary_issue_cost_high,
	cost_low: m.summary_issue_cost_low,
	not_collected: m.summary_issue_not_collected,
	collected_short: m.summary_issue_collected_short
};

export const CONNECTION_LABELS: Record<StationConnection, () => string> = {
	online: m.summary_connection_online,
	offline: m.summary_connection_offline,
	unknown: m.summary_connection_unknown,
	never: m.summary_connection_never
};

const motiveLabels: Record<string, () => string> = {
	CAR: m.summary_motive_CAR,
	USER: m.summary_motive_USER,
	DISCONNECT: m.summary_motive_DISCONNECT,
	COST: m.summary_motive_COST
};

export function motiveLabel(motive: string): string {
	return (motiveLabels[motive] ?? m.summary_motive_other)();
}

const monthShort = new Intl.DateTimeFormat('es-ES', { timeZone: 'UTC', month: 'short' });
const monthLong = new Intl.DateTimeFormat('es-ES', { timeZone: 'UTC', month: 'long', year: 'numeric' });
const dayLong = new Intl.DateTimeFormat('es-ES', { timeZone: 'UTC', weekday: 'short', day: 'numeric', month: 'long', year: 'numeric' });

/** A step in full, "marzo de 2026" or "lun, 2 de marzo de 2026". */
export function stepName(start: string, monthly: boolean): string {
	return (monthly ? monthLong : dayLong).format(Date.parse(start));
}

/** A step under its bar: "mar", with its year in January and in the first one; or the day and the month, "9/3". */
export function stepTick(start: string, index: number, monthly: boolean): string {
	const [year, month, day] = start.split('-');
	if (!monthly) return `${Number(day)}/${Number(month)}`;
	const name = monthShort.format(Date.parse(start));
	return index === 0 || month === '01' ? `${name} ${year.slice(2)}` : name;
}

// endregion

// region Bars

export const CHART = { width: 960, height: 260, left: 64, right: 8, top: 12, bottom: 28 };
const PLOT_H = CHART.height - CHART.top - CHART.bottom;
const RIGHT_SCALE = 56; // Room for the labels of a second scale
const GRID_LINES = 4;
const MAX_BAR = 40;
const MIN_LABEL = 46; // Room for a label under a bar
const MIN_POINT = 20; // Room for a point of the line

export interface Bar {
	x: number; // Of its slot, which is what the pointer hits
	slot: number;
	barX: number;
	width: number;
	y: number;
	height: number;
	path: string; // Rounded at the top only
	tick: string; // '' when there is no room
}

/** The values of a figure over the steps, in the unit of its axis, with the top of a scale from zero that fits them. */
function scaleOf(steps: ReportStep[], metric: Metric) {
	const unit = metric === 'energy' ? 1000 : metric === 'collected' ? 100 : 1; // To kWh, € or charges
	const values = steps.map((s) => s.totals[metric] / unit);
	const highest = niceMax(Math.max(0, ...values));
	// There are no fractions of a charge in the gridlines
	return { values, top: metric === 'charges' ? Math.ceil(highest / GRID_LINES) * GRID_LINES : highest };
}

function gridLabel(line: number, top: number): string {
	const step = top / GRID_LINES;
	return step >= 1 && Number.isInteger(step) ? count.format(line * step) : formatFixed(line * step, decimals(step));
}

/** The bars of a figure over the steps and, over them, the line of another one with its own scale on the right. */
export function chartGeometry(steps: ReportStep[], metric: Metric, monthly: boolean, lineMetric?: Metric) {
	const { values, top } = scaleOf(steps, metric);
	const plotRight = CHART.width - (lineMetric ? RIGHT_SCALE : CHART.right);
	const slot = (plotRight - CHART.left) / Math.max(steps.length, 1);
	const width = Math.min(MAX_BAR, Math.max(slot - 2, 1));
	const every = Math.ceil(MIN_LABEL / slot);
	const bars: Bar[] = steps.map((step, i) => {
		const height = (values[i] / top) * PLOT_H;
		const x = CHART.left + i * slot;
		const barX = x + (slot - width) / 2;
		const y = CHART.top + PLOT_H - height;
		const r = Math.min(4, width / 2, height);
		const path = `M${barX},${y + height}V${y + r}Q${barX},${y} ${barX + r},${y}H${barX + width - r}Q${barX + width},${y} ${barX + width},${y + r}V${y + height}Z`;
		return { x, slot, barX, width, y, height, path, tick: i % every === 0 ? stepTick(step.start, i, monthly) : '' };
	});

	const second = lineMetric && scaleOf(steps, lineMetric);
	const line = second && {
		points: second.values.map((value, i) => ({ x: CHART.left + (i + 0.5) * slot, y: CHART.top + PLOT_H - (value / second.top) * PLOT_H })),
		showPoints: slot >= MIN_POINT || steps.length === 1
	};
	const gridlines = Array.from({ length: GRID_LINES + 1 }, (_, i) => ({
		y: CHART.top + PLOT_H - (i / GRID_LINES) * PLOT_H,
		label: gridLabel(i, top),
		rightLabel: second ? gridLabel(i, second.top) : ''
	}));
	return { bars, line, gridlines, plotRight };
}

// endregion

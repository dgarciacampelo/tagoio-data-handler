// Tariff bands of the CSMS: their labels, colours and hours.

import { m } from '$lib/paraglide/messages';
import type { TariffBand, TariffPeriod } from '$lib/contract.gen';

export const bandLabels: Record<TariffBand, () => string> = {
	off_peak: m.band_off_peak,
	flat: m.band_flat,
	peak: m.band_peak
};

/** Tailwind fill class of each band (theme tokens). */
export const bandFills: Record<TariffBand, string> = {
	off_peak: 'fill-band-off-peak-strong',
	flat: 'fill-band-flat-strong',
	peak: 'fill-band-peak-strong'
};

export const bandBackgrounds: Record<TariffBand, string> = {
	off_peak: 'bg-band-off-peak-strong',
	flat: 'bg-band-flat-strong',
	peak: 'bg-band-peak-strong'
};

/** The band of a weekday hour, from the weekday periods. */
export function bandAt(periods: TariffPeriod[], hour: number): TariffBand {
	return periods.find((p) => hour >= p.from_hour && hour < p.to_hour)?.band ?? 'off_peak';
}

const peninsularClock = new Intl.DateTimeFormat('en-GB', {
	timeZone: 'Europe/Madrid',
	hour: 'numeric',
	minute: 'numeric',
	hourCycle: 'h23'
});

/** The time of day in the peninsula, in hours (13.5 at 13:30), whatever the time zone of the device. */
export function peninsularHours(date: Date): number {
	const parts = peninsularClock.formatToParts(date);
	const value = (type: 'hour' | 'minute') => Number(parts.find((p) => p.type === type)?.value);
	return value('hour') + value('minute') / 60;
}

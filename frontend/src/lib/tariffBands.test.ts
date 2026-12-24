import { describe, expect, it } from 'vitest';
import { bandAt, peninsularHours } from './tariffBands';

describe('tariff bands', () => {
	it('finds the band of an hour', () => {
		const bands = [
			{ band: 'off_peak' as const, from_hour: 0, to_hour: 8 },
			{ band: 'peak' as const, from_hour: 8, to_hour: 24 }
		];
		expect(bandAt(bands, 7)).toBe('off_peak');
		expect(bandAt(bands, 8)).toBe('peak');
	});

	it('reads the time of the peninsula, in winter and in summer', () => {
		expect(peninsularHours(new Date('2026-12-24T12:30:00Z'))).toBe(13.5);
		expect(peninsularHours(new Date('2026-07-01T12:30:00Z'))).toBe(14.5);
		expect(peninsularHours(new Date('2026-12-24T23:15:00Z'))).toBe(0.25);
	});
});

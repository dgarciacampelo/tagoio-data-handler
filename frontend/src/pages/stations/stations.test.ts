import { describe, expect, it } from 'vitest';
import type { OfflineStation } from '$lib/contract.gen';
import { defaultRange, formatDuration, isRecent, splitOffline } from './stations';

const now = '2026-12-25T12:00:00Z';

function offline(name: string, since: string | null): OfflineStation {
	return { pool_code: 990001, cpo_name: '', station_name: name, since, after_restart: false };
}

describe('formatDuration', () => {
	it.each([
		[30, '< 1 min'],
		[-5, '< 1 min'],
		[8 * 60, '8 min'],
		[2 * 3600, '2 h'],
		[2 * 3600 + 15 * 60, '2 h 15 min'],
		[3 * 86400 + 4 * 3600 + 59 * 60, '3 d 4 h'],
		[86400 + 60, '1 d']
	])('%d s is %s', (seconds, text) => {
		expect(formatDuration(seconds)).toBe(text);
	});
});

describe('splitOffline', () => {
	const stations = [offline('UNKNOWN', null), offline('OLD', '2026-11-01T00:00:00Z'), offline('WEEK', '2026-12-18T00:00:00Z'), offline('TODAY', '2026-12-25T10:00:00Z')]; // prettier-ignore
	const names = (list: OfflineStation[]) => list.map((s) => s.station_name);

	it('puts first the last to drop, and apart the ones offline for over a month', () => {
		const split = splitOffline(stations, now, '2026-12-20T00:00:00Z');
		expect(names(split.current)).toEqual(['TODAY', 'UNKNOWN', 'WEEK']);
		expect(names(split.old)).toEqual(['OLD']);
	});

	it('takes the ones of unknown start as old once the recording is', () => {
		const split = splitOffline(stations, now, '2026-11-20T00:00:00Z');
		expect(names(split.old)).toEqual(['UNKNOWN', 'OLD']);
	});
});

it('a station is recent for its first 12 hours', () => {
	expect(isRecent(offline('A', '2026-12-25T00:00:01Z'), now)).toBe(true);
	expect(isRecent(offline('A', '2026-12-25T00:00:00Z'), now)).toBe(false);
	expect(isRecent(offline('A', null), now)).toBe(false);
});

it('the default range is the last 30 days', () => {
	expect(defaultRange('2026-12-25')).toEqual({ from: '2026-11-26', to: '2026-12-25' });
});

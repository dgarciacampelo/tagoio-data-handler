<!--
@component
Diagram of the tariff hours: a row for the weekdays and another one for the weekends and holidays, with the current
time, the legend and the note. It is drawn at the width it gets instead of scaled to it, so that its texts keep their
size on a phone, where the labels go above their rows.
-->
<script lang="ts">
	import type { TariffPeriod } from '$lib/contract.gen';
	import { m } from '$lib/paraglide/messages';
	import { bandAt, bandFills, bandLabels, peninsularHours } from '$lib/tariffBands';

	let { periods }: { periods: TariffPeriod[] } = $props();

	const barHeight = 26;
	const marginRight = 8; // Half of the last hour's text
	const hours = Array.from({ length: 24 }, (_, hour) => hour);

	let measured = $state(0);
	const width = $derived(measured || 520);
	const stacked = $derived(width < 420);
	const left = $derived(stacked ? 8 : 120);
	const hourWidth = $derived((width - left - marginRight) / 24);
	const rows = $derived([
		{ label: m.bands_weekdays(), weekday: true, y: stacked ? 20 : 8 },
		{ label: m.bands_weekends(), weekday: false, y: stacked ? 72 : 52 }
	]);
	const bottom = $derived(rows[1].y + barHeight);

	let now = $state(peninsularHours(new Date()));
	const nowX = $derived(left + now * hourWidth);
	$effect(() => {
		const timer = setInterval(() => (now = peninsularHours(new Date())), 60000);
		return () => clearInterval(timer);
	});
</script>

<div class="space-y-2">
	<div bind:clientWidth={measured}>
		<svg viewBox="0 0 {width} {bottom + 44}" height={bottom + 44} class="block w-full" role="img" aria-label={m.bands_title()}>
			{#each rows as row (row.weekday)}
				<text x="0" y={stacked ? row.y - 7 : row.y + 17} class="fill-on-surface-variant text-[11px]">{row.label}</text>
				{#each hours as hour (hour)}
					<rect
						x={left + hour * hourWidth + 0.5}
						y={row.y}
						width={hourWidth - 1}
						height={barHeight}
						rx="2"
						class={bandFills[row.weekday ? bandAt(periods, hour) : 'off_peak']}
					/>
				{/each}
				<line x1={nowX} x2={nowX} y1={row.y - 4} y2={row.y + barHeight + 4} class="stroke-on-surface" stroke-width="2" />
			{/each}
			{#each Array.from({ length: 13 }, (_, i) => i * 2) as hour (hour)}
				<text x={left + hour * hourWidth} y={bottom + 20} text-anchor="middle" class="fill-on-surface-variant text-[10px] tabular-nums">{hour}</text>
			{/each}
			<text x={Math.min(Math.max(nowX, 15), width - 15)} y={bottom + 36} text-anchor="middle" class="fill-on-surface text-[10px]">{m.bands_now()}</text>
		</svg>
	</div>
	<div class="flex flex-wrap gap-3 text-xs text-on-surface-variant">
		{#each ['off_peak', 'flat', 'peak'] as const as band (band)}
			<span class="inline-flex items-center gap-1">
				<svg width="10" height="10" aria-hidden="true"><rect width="10" height="10" rx="2" class={bandFills[band]} /></svg>
				{bandLabels[band]()}
			</span>
		{/each}
	</div>
	<p class="text-xs text-on-surface-variant">{m.bands_note()}</p>
</div>

<!--
@component
Bars of one figure of the report over its days or months, with the value of the one under the pointer or the focus, and
the same data as a table.
-->
<script lang="ts">
	import type { ReportStep } from '$lib/contract.gen';
	import { m } from '$lib/paraglide/messages';
	import { CHART, METRICS, barGeometry, stepName, type Metric } from './summary';

	let { steps, metric, monthly }: { steps: ReportStep[]; metric: Metric; monthly: boolean } = $props();

	const geometry = $derived(barGeometry(steps, metric, monthly));
	let hovered = $state<number | null>(null);
	// The steps can change under the pointer
	const shown = $derived(hovered !== null && hovered < steps.length ? hovered : null);

	function moveFocus(event: KeyboardEvent) {
		const delta = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0;
		if (delta === 0 || steps.length === 0) return;
		event.preventDefault();
		hovered = Math.min(steps.length - 1, Math.max(0, (shown ?? -delta) + delta));
	}
</script>

<figure>
	<div class="relative overflow-x-auto">
		<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
		<svg
			viewBox="0 0 {CHART.width} {CHART.height}"
			class="w-full min-w-[640px] h-auto select-none focus:outline-none focus-visible:ring-1 focus-visible:ring-primary"
			role="img"
			tabindex="0"
			aria-label="{METRICS[metric].label()}. {monthly ? m.summary_evolution_month() : m.summary_evolution_day()}"
			onpointerleave={() => (hovered = null)}
			onblur={() => (hovered = null)}
			onkeydown={moveFocus}
			data-chart
		>
			{#each geometry.gridlines as line, i (i)}
				<line
					x1={CHART.left}
					x2={CHART.width - CHART.right}
					y1={line.y}
					y2={line.y}
					class={i === 0 ? 'stroke-outline' : 'stroke-surface-container-high'}
				/>
				<text x={CHART.left - 8} y={line.y + 4} text-anchor="end" font-size="12" class="fill-on-surface-variant">{line.label}</text>
			{/each}
			{#each geometry.bars as bar, i (steps[i].start)}
				{#if bar.height > 0}
					<path d={bar.path} class={shown === null || shown === i ? 'fill-primary' : 'fill-primary/50'} data-bar={steps[i].start} />
				{/if}
				{#if bar.tick}
					<text
						x={bar.x + bar.slot / 2}
						y={CHART.height - CHART.bottom + 18}
						text-anchor="middle"
						font-size="12"
						class="fill-on-surface-variant">{bar.tick}</text
					>
				{/if}
				<rect
					x={bar.x}
					y={CHART.top}
					width={bar.slot}
					height={CHART.height - CHART.top - CHART.bottom}
					fill="transparent"
					role="presentation"
					onpointerenter={() => (hovered = i)}
					data-slot={steps[i].start}
				/>
			{/each}
		</svg>
	</div>
	<p class="h-5 text-label-sm text-on-surface-variant" aria-live="polite" data-tooltip>
		{#if shown !== null}
			{stepName(steps[shown].start, monthly)}: <strong class="text-on-surface">{METRICS[metric].format(steps[shown].totals[metric])}</strong>
		{/if}
	</p>
	<details class="text-label-sm">
		<summary class="cursor-pointer text-on-surface-variant py-1">{m.summary_chart_table()}</summary>
		<div class="overflow-x-auto">
			<table class="text-left tabular-nums">
				<thead>
					<tr class="text-on-surface-variant">
						<th class="py-1 pr-6">{m.summary_col_period()}</th>
						{#each Object.values(METRICS) as column (column.label())}
							<th class="py-1 pr-6 text-right">{column.label()}</th>
						{/each}
					</tr>
				</thead>
				<tbody>
					{#each steps as step (step.start)}
						<tr>
							<td class="py-0.5 pr-6">{stepName(step.start, monthly)}</td>
							{#each Object.entries(METRICS) as [key, column] (key)}
								<td class="py-0.5 pr-6 text-right">{column.format(step.totals[key as Metric])}</td>
							{/each}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	</details>
</figure>

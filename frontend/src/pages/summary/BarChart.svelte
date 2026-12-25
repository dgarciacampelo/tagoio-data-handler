<!--
@component
Figures of the report over its days or months: the bars of one, or the energy as bars (left scale) with the charges as a
line (right scale). It shows the values under the pointer or the focus, and the same data as a table.
-->
<script lang="ts">
	import type { ReportStep } from '$lib/contract.gen';
	import { m } from '$lib/paraglide/messages';
	import { CHART, METRICS, chartGeometry, stepName, type ChartView, type Metric } from './summary';

	let { steps, view, monthly }: { steps: ReportStep[]; view: ChartView; monthly: boolean } = $props();

	const metric = $derived<Metric>(view === 'both' ? 'energy' : view);
	const lineMetric = $derived<Metric | undefined>(view === 'both' ? 'charges' : undefined);
	const shownMetrics = $derived(lineMetric ? [metric, lineMetric] : [metric]);
	const geometry = $derived(chartGeometry(steps, metric, monthly, lineMetric));
	const linePoints = $derived(geometry.line?.points.map((p) => `${p.x},${p.y}`).join(' '));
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
	{#if lineMetric}
		<div class="flex flex-wrap gap-x-6 gap-y-1 mb-2 text-label-sm text-on-surface-variant" data-legend>
			<span class="flex items-center gap-2">
				<span class="inline-block w-3 h-3 rounded-sm bg-chart-bar"></span>
				{m.summary_axis_left({ label: METRICS[metric].label(), unit: METRICS[metric].unit })}
			</span>
			<span class="flex items-center gap-2">
				<span class="inline-block w-4 h-0.5 bg-chart-line"></span>
				{m.summary_axis_right({ label: METRICS[lineMetric].label() })}
			</span>
		</div>
	{/if}
	<div class="relative overflow-x-auto">
		<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
		<svg
			viewBox="0 0 {CHART.width} {CHART.height}"
			class="w-full min-w-[640px] h-auto select-none focus:outline-none focus-visible:ring-1 focus-visible:ring-primary"
			role="img"
			tabindex="0"
			aria-label="{shownMetrics.map((key) => METRICS[key].label()).join(', ')}. {monthly ? m.summary_evolution_month() : m.summary_evolution_day()}"
			onpointerleave={() => (hovered = null)}
			onblur={() => (hovered = null)}
			onkeydown={moveFocus}
			data-chart
		>
			{#each geometry.gridlines as line, i (i)}
				<line
					x1={CHART.left}
					x2={geometry.plotRight}
					y1={line.y}
					y2={line.y}
					class={i === 0 ? 'stroke-outline' : 'stroke-surface-container-high'}
				/>
				<text x={CHART.left - 8} y={line.y + 4} text-anchor="end" font-size="12" class="fill-on-surface-variant">{line.label}</text>
				{#if line.rightLabel}
					<text x={geometry.plotRight + 8} y={line.y + 4} font-size="12" class="fill-on-surface-variant" data-right-label>{line.rightLabel}</text>
				{/if}
			{/each}
			{#each geometry.bars as bar, i (steps[i].start)}
				{#if bar.height > 0}
					<path d={bar.path} class={lineMetric
							? shown === null || shown === i
								? 'fill-chart-bar'
								: 'fill-chart-bar/50'
							: shown === null || shown === i
								? 'fill-primary'
								: 'fill-primary/50'} data-bar={steps[i].start} />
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
			{/each}
			{#if geometry.line}
				<!-- The white under the line and around its points keeps them apart from the bars -->
				<polyline points={linePoints} fill="none" stroke="white" stroke-width="5" stroke-linejoin="round" />
				<polyline points={linePoints} fill="none" stroke-width="2" stroke-linejoin="round" class="stroke-chart-line" data-line />
				{#each geometry.line.points as point, i (steps[i].start)}
					{#if geometry.line.showPoints || shown === i}
						<circle cx={point.x} cy={point.y} r={shown === i ? 6 : 4} stroke="white" stroke-width="2" class="fill-chart-line" data-point={steps[i].start} />
					{/if}
				{/each}
			{/if}
			<!-- What the pointer hits, over everything drawn -->
			{#each geometry.bars as bar, i (steps[i].start)}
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
			{stepName(steps[shown].start, monthly)}: <strong class="text-on-surface"
				>{shownMetrics.map((key) => `${METRICS[key].format(steps[shown].totals[key])}${key === 'charges' && lineMetric ? ` ${METRICS[key].label().toLowerCase()}` : ''}`).join(' · ')}</strong
			>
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

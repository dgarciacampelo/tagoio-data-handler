<!--
@component
Summary of the eMSP dashboard: charges, energy and money of a period, for every installation or for one
(/emsp-dashboard/summary[/{pool_code}]?from=&to=), compared with the year before. The figures come from
GET /api/admin/reports/summary.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { apiFetch } from '$lib/api';
	import { getPageData } from '$lib/bootstrap';
	import type { StationConnection, SummaryPage, SummaryResult } from '$lib/contract.gen';
	import AdminHeader from '$lib/components/AdminHeader.svelte';
	import Icon from '$lib/components/Icon.svelte';
	import { errorMessage } from '$lib/errors';
	import { m } from '$lib/paraglide/messages';
	import { formatDateTime } from '../payments/payments';
	import BarChart from './BarChart.svelte';
	import {
		CONNECTION_LABELS,
		ISSUE_LABELS,
		KIND_LABELS,
		METRICS,
		changeText,
		formatCount,
		formatDay,
		formatEuros,
		formatKWh,
		initialRange,
		motiveLabel,
		presets,
		type ChartView,
		type Range
	} from './summary';

	const view = getPageData<SummaryPage>();
	const today = view?.today ?? new Date().toISOString().slice(0, 10);
	const poolCode = view?.pool_code ?? 0;
	const initial = initialRange(window.location.search, today);

	let from = $state(initial.from);
	let to = $state(initial.to);
	let selectedPool = $state(poolCode ? String(poolCode) : '');
	let result = $state.raw<SummaryResult | null>(null);
	let shown = $state.raw<Range>(initial); // The period of the result, which the fields can be ahead of
	let loading = $state(false);
	let error = $state('');
	let chartView = $state<ChartView>('energy');
	let request = 0; // The last one asked: an older answer that arrives later is ignored

	const chartViews: { key: ChartView; label: () => string }[] = [
		{ key: 'energy', label: METRICS.energy.label },
		{ key: 'charges', label: METRICS.charges.label },
		{ key: 'both', label: m.summary_both },
		{ key: 'collected', label: METRICS.collected.label }
	];

	const queryOf = (range: Range) => new URLSearchParams({ from: range.from, to: range.to }).toString();
	const uncollected = $derived(
		(result?.review ?? [])
			.filter((c) => c.issues.includes('not_collected') || c.issues.includes('collected_short'))
			.reduce((sum, c) => sum + c.value - c.collected, 0)
	);
	const bands = $derived(
		result
			? [
					{ label: m.summary_band_peak(), energy: result.bands.peak },
					{ label: m.summary_band_flat(), energy: result.bands.flat },
					{ label: m.summary_band_off_peak(), energy: result.bands.off_peak },
					{ label: m.summary_band_unknown(), energy: result.bands.unknown }
				].filter((b) => b.energy > 0)
			: []
	);

	async function load() {
		if (!view?.configured) return;
		const current = ++request;
		const range = { from, to };
		loading = true;
		error = '';
		window.history.replaceState(null, '', `${window.location.pathname}?${queryOf(range)}`);
		try {
			const answer = await apiFetch<SummaryResult>(
				'GET',
				`/api/admin/reports/summary?${queryOf(range)}${poolCode ? `&pool_code=${poolCode}` : ''}`
			);
			if (current === request) {
				result = answer;
				shown = range;
			}
		} catch (failure) {
			if (current !== request) return;
			error = errorMessage(failure);
			result = null; // It answers another period than the one shown
		} finally {
			if (current === request) loading = false;
		}
	}

	function choose(range: Range) {
		({ from, to } = range);
		void load();
	}

	function submit(event: SubmitEvent) {
		event.preventDefault();
		if (selectedPool === (poolCode ? String(poolCode) : '')) void load();
		else window.location.assign(poolUrl(selectedPool, { from, to }));
	}

	const poolUrl = (code: number | string, range: Range = shown) => `/emsp-dashboard/summary${code ? `/${code}` : ''}?${queryOf(range)}`;

	onMount(() => {
		void load();
		// The browser's back button can bring the page as it was left, with another installation chosen
		const restore = (event: PageTransitionEvent) => {
			if (event.persisted) selectedPool = poolCode ? String(poolCode) : '';
		};
		window.addEventListener('pageshow', restore);
		return () => window.removeEventListener('pageshow', restore);
	});

	const inputClass =
		'bg-surface border border-outline-variant rounded-lg px-3 py-2 text-body-md focus:outline-none focus:border-primary focus:ring-1 focus:ring-primary transition-shadow';
	const labelClass = 'block text-label-sm font-bold text-on-surface-variant mb-1';
	const cardClass = 'bg-surface-container-lowest border border-outline-variant rounded-xl shadow-sm';
	const headRowClass = 'bg-surface-container-low border-b border-outline-variant text-on-surface-variant font-label-sm';
	const headingClass = 'text-title-md font-bold text-on-surface mb-3 flex items-center gap-2';
	const connectionClasses: Record<StationConnection, string> = {
		online: 'text-primary',
		offline: 'text-error font-bold',
		unknown: 'text-on-surface-variant',
		never: 'text-on-surface-variant'
	};
</script>

{#snippet tile(label: string, value: string, note: string, hint?: string)}
	<div class="{cardClass} p-4" title={hint} data-tile={label}>
		<p class="text-label-sm text-on-surface-variant">{label}</p>
		<p class="text-[28px] leading-9 font-bold">{value}</p>
		<p class="text-label-sm text-on-surface-variant mt-1">{note}</p>
		{#if hint}<p class="text-label-sm text-on-surface-variant mt-1">{hint}</p>{/if}
	</div>
{/snippet}

{#snippet installationCell(code: number, name: string)}
	<a href={poolUrl(code)} class="text-primary hover:underline">{name || m.summary_installation({ pool: String(code) })}</a>
	<div class="text-label-sm text-on-surface-variant">{code}</div>
{/snippet}

<div class="bg-background text-on-background min-h-screen pt-16 pb-10 font-body-md text-body-md antialiased">
	<AdminHeader
		title={m.summary_title()}
		icon="tableChart"
		back={{ href: '/emsp-dashboard', label: m.payments_back(), icon: 'adminPanelSettings' }}
	/>

	<main class="max-w-[1440px] mx-auto p-4 md:p-8 w-full">
		{#if !view}
			<p class="text-error text-center py-10" role="alert">{m.summary_unavailable()}</p>
		{:else if !view.configured}
			<p class="text-error text-center py-10" role="alert">{m.summary_not_configured()}</p>
		{:else}
			<div class="flex flex-wrap items-baseline gap-x-4 mb-4">
				<h1 class="text-headline-md font-headline-md">
					{poolCode ? result?.name || m.summary_installation({ pool: String(poolCode) }) : m.summary_all()}
				</h1>
				{#if poolCode}
					<span class="text-on-surface-variant">{poolCode}</span>
					<a href={poolUrl('')} class="text-primary hover:underline" data-all>{m.summary_back_to_all()}</a>
				{/if}
			</div>

			<section class="{cardClass} p-4 mb-6">
				<!-- Two groups, so that what doesn't fit in one row goes to a second one as a whole: the periods above, the fields below -->
				<form onsubmit={submit} class="flex flex-wrap gap-4 items-end">
					<div class="flex flex-wrap gap-2">
						{#each presets(today) as preset (preset.label())}
							{@const active = preset.range.from === from && preset.range.to === to}
							<button
								type="button"
								aria-pressed={active}
								onclick={() => choose(preset.range)}
								class="px-3 py-2 rounded-lg border whitespace-nowrap transition-colors {active
									? 'bg-primary text-on-primary border-primary'
									: 'border-outline-variant hover:bg-surface-container-low'}">{preset.label()}</button
							>
						{/each}
					</div>
					<div class="grow flex flex-wrap gap-4 items-end" data-fields>
						<div class="grow sm:grow-0">
							<label for="summary-from" class={labelClass}>{m.payments_from()}</label>
							<input type="date" id="summary-from" required max={to} class="{inputClass} w-full" bind:value={from} />
						</div>
						<div class="grow sm:grow-0">
							<label for="summary-to" class={labelClass}>{m.payments_to()}</label>
							<input type="date" id="summary-to" required min={from} max={today} class="{inputClass} w-full" bind:value={to} />
						</div>
						<div class="grow basis-[10rem] min-w-0">
							<label for="summary-pool" class={labelClass}>{m.payments_pool()}</label>
							<select
								id="summary-pool"
								class="{inputClass} w-full"
								disabled={!result}
								value={selectedPool}
								onchange={(e) => (selectedPool = e.currentTarget.value)}
							>
								<option value="">{m.payments_all_pools()}</option>
								{#each result?.pools ?? [] as pool (pool.pool_code)}
									<option value={String(pool.pool_code)}
										>{pool.pool_code}{pool.cpo_name ? ` · ${pool.cpo_name}` : ''}</option
									>
								{/each}
							</select>
						</div>
						<button
							type="submit"
							disabled={loading}
							class="grow sm:grow-0 bg-primary hover:bg-on-primary-fixed-variant text-on-primary font-label-caps text-label-caps py-2 px-6 rounded-lg transition-colors flex items-center justify-center gap-2 h-[38px] disabled:opacity-50"
						>
							<Icon name={loading ? 'progressActivity' : 'manageSearch'} size={18} class={loading ? 'animate-spin' : ''} />
							{m.payments_search()}
						</button>
					</div>
				</form>
				{#if error}
					<p class="text-error text-label-sm mt-sm" role="alert">{error}</p>
				{/if}
			</section>

			{#if !result && loading}
				<p class="text-center text-on-surface-variant py-10" role="status">{m.summary_loading()}</p>
			{:else if result}
				{@const { totals, previous } = result}
				<div class="transition-opacity {loading ? 'opacity-50' : ''}">
					<p class="text-label-sm mb-3 {result.stale ? 'text-error font-bold' : 'text-on-surface-variant'}" data-read-at>
						{m.summary_period({ from: formatDay(shown.from), to: formatDay(shown.to) })}
						{result.stale
							? m.summary_stale({ time: formatDateTime(result.read_at) })
							: m.summary_read_at({ time: formatDateTime(result.read_at) })}
					</p>
					<section class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-5 gap-4 mb-8">
						{@render tile(
							m.summary_charges(),
							formatCount(totals.charges),
							changeText(totals.charges, previous?.charges, formatCount),
							totals.attempts > 0 ? m.summary_attempts({ count: formatCount(totals.attempts) }) : undefined
						)}
						{@render tile(m.summary_energy(), formatKWh(totals.energy), changeText(totals.energy, previous?.energy, formatKWh))}
						{@render tile(
							m.summary_collected(),
							formatEuros(totals.collected),
							changeText(totals.collected, previous?.collected, formatEuros),
							m.summary_collected_hint()
						)}
						{@render tile(
							m.summary_value(),
							formatEuros(totals.value),
							changeText(totals.value, previous?.value, formatEuros),
							m.summary_value_hint()
						)}
						<a href="/emsp-dashboard/stations" class="{cardClass} p-4 block hover:bg-surface-container-low transition-colors" data-offline>
							<p class="text-label-sm text-on-surface-variant">{m.summary_offline()}</p>
							<p class="text-[28px] leading-9 font-bold">{formatCount(result.offline)}</p>
							<p class="text-label-sm text-on-surface-variant mt-1">{m.summary_offline_hint()}</p>
							<p class="text-label-sm text-primary mt-1">{m.summary_offline_link()}</p>
						</a>
					</section>

					<section class="{cardClass} p-4 mb-8">
						<div class="flex flex-wrap justify-between gap-3 mb-3">
							<h2 class="text-title-md font-bold">{result.monthly ? m.summary_evolution_month() : m.summary_evolution_day()}{chartView !== 'both' && METRICS[chartView].unit ? ` (${METRICS[chartView].unit})` : ''}</h2>
							<div class="flex flex-wrap gap-2">
								{#each chartViews as option (option.key)}
									<button
										type="button"
										aria-pressed={chartView === option.key}
										onclick={() => (chartView = option.key)}
										class="px-3 py-1 rounded-full border text-label-sm {chartView === option.key
											? 'bg-primary text-on-primary border-primary'
											: 'border-outline-variant hover:bg-surface-container-low'}"
										data-metric={option.key}>{option.label()}</button
									>
								{/each}
							</div>
						</div>
						<BarChart steps={result.steps} view={chartView} monthly={result.monthly} />
					</section>

					{#if poolCode}
						<section class="mb-8">
							<h2 class={headingClass}><Icon name="evStation" class="text-primary" />{m.summary_by_station()}</h2>
							<div class="{cardClass} overflow-x-auto">
								<table class="w-full text-left border-collapse tabular-nums">
									<thead>
										<tr class={headRowClass}>
											<th class="p-3">{m.stations_col_station()}</th>
											<th class="p-3">{m.summary_col_connection()}</th>
											<th class="p-3 text-right">{m.summary_charges()}</th>
											<th class="p-3 text-right">{m.summary_energy()}</th>
											<th class="p-3 text-right">{m.summary_collected()}</th>
											<th class="p-3 text-right">{m.summary_value()}</th>
											<th class="p-3">{m.summary_col_last_charge()}</th>
										</tr>
									</thead>
									<tbody class="divide-y divide-outline-variant">
										{#each result.stations as station (station.station_name)}
											<tr class="align-top" data-station={station.station_name}>
												<td class="p-3">
													<div class="font-mono text-sm break-all">{station.station_name}</div>
													<div class="text-label-sm text-on-surface-variant">{station.model}</div>
												</td>
												<td
													class="p-3 whitespace-nowrap {connectionClasses[station.connection]}"
													title={station.connection === 'unknown' ? m.summary_connection_unknown_hint() : undefined}
												>
													{CONNECTION_LABELS[station.connection]()}
												</td>
												<td class="p-3 text-right">{formatCount(station.totals.charges)}</td>
												<td class="p-3 text-right whitespace-nowrap">{formatKWh(station.totals.energy)}</td>
												<td class="p-3 text-right whitespace-nowrap">{formatEuros(station.totals.collected)}</td>
												<td class="p-3 text-right whitespace-nowrap text-on-surface-variant">{formatEuros(station.totals.value)}</td>
												<td class="p-3 whitespace-nowrap">{station.last_charge ? formatDateTime(station.last_charge) : m.summary_never_charged()}</td>
											</tr>
										{/each}
									</tbody>
								</table>
							</div>
						</section>
					{:else}
						<section class="mb-8">
							<h2 class={headingClass}><Icon name="evStation" class="text-primary" />{m.summary_by_installation()}</h2>
							<div class="{cardClass} overflow-x-auto">
								<table class="w-full text-left border-collapse tabular-nums">
									<thead>
										<tr class={headRowClass}>
											<th class="p-3">{m.stations_col_pool()}</th>
											<th class="p-3 text-right">{m.summary_charges()}</th>
											<th class="p-3 text-right">{m.summary_energy()}</th>
											<th class="p-3 text-right">{m.summary_collected()}</th>
											<th class="p-3 text-right">{m.summary_value()}</th>
											<th class="p-3">{m.summary_col_last_charge()}</th>
											<th class="p-3 text-right">{m.summary_col_stations()}</th>
										</tr>
									</thead>
									<tbody class="divide-y divide-outline-variant">
										{#each result.installations as installation (installation.pool_code)}
											<tr class="hover:bg-surface-container-low transition-colors align-top" data-installation={installation.pool_code}>
												<td class="p-3">{@render installationCell(installation.pool_code, installation.name)}</td>
												<td class="p-3 text-right">{formatCount(installation.totals.charges)}</td>
												<td class="p-3 text-right whitespace-nowrap font-bold">{formatKWh(installation.totals.energy)}</td>
												<td class="p-3 text-right whitespace-nowrap">{formatEuros(installation.totals.collected)}</td>
												<td class="p-3 text-right whitespace-nowrap text-on-surface-variant">{formatEuros(installation.totals.value)}</td>
												<td class="p-3 whitespace-nowrap">
													{installation.last_charge ? formatDateTime(installation.last_charge) : m.summary_never_charged()}
												</td>
												<td class="p-3 text-right whitespace-nowrap">{installation.connected} / {installation.stations}</td>
											</tr>
										{:else}
											<tr><td colspan="7" class="p-10 text-center text-on-surface-variant">{m.summary_empty()}</td></tr>
										{/each}
									</tbody>
								</table>
							</div>
						</section>

						<section class="mb-8">
							<h2 class={headingClass}><Icon name="hourglassEmpty" class="text-error" />{m.summary_silent()}</h2>
							<div class="{cardClass} overflow-x-auto">
								{#if result.silent.length === 0}
									<p class="p-6 text-on-surface-variant">{m.summary_silent_none()}</p>
								{:else}
									<table class="w-full text-left border-collapse tabular-nums">
										<thead>
											<tr class={headRowClass}>
												<th class="p-3">{m.stations_col_pool()}</th>
												<th class="p-3">{m.summary_col_last_charge()}</th>
												<th class="p-3 text-right">{m.summary_col_year_before()}</th>
												<th class="p-3 text-right">{m.summary_energy()}</th>
												<th class="p-3 text-right">{m.summary_collected()}</th>
												<th class="p-3 text-right">{m.summary_col_stations()}</th>
											</tr>
										</thead>
										<tbody class="divide-y divide-outline-variant">
											{#each result.silent as silent (silent.pool_code)}
												<tr class="align-top" data-silent={silent.pool_code}>
													<td class="p-3">{@render installationCell(silent.pool_code, silent.name)}</td>
													<td class="p-3 whitespace-nowrap font-bold">{formatDateTime(silent.last_charge)}</td>
													<td class="p-3 text-right">{formatCount(silent.totals.charges)}</td>
													<td class="p-3 text-right whitespace-nowrap">{formatKWh(silent.totals.energy)}</td>
													<td class="p-3 text-right whitespace-nowrap">{formatEuros(silent.totals.collected)}</td>
													<td class="p-3 text-right whitespace-nowrap">{silent.connected} / {silent.stations}</td>
												</tr>
											{/each}
										</tbody>
									</table>
								{/if}
							</div>
							<p class="text-label-sm text-on-surface-variant mt-2">{m.summary_silent_hint()}</p>
						</section>
					{/if}

					<div class="grid grid-cols-1 lg:grid-cols-3 gap-6 mb-8 items-start">
						<section class="{cardClass} p-4">
							<h2 class="text-title-md font-bold mb-2">{m.summary_kinds()}</h2>
							<table class="w-full text-left tabular-nums">
								<tbody>
									{#each result.kinds as kind (kind.kind)}
										<tr data-kind={kind.kind}>
											<td class="py-1">{KIND_LABELS[kind.kind]()}</td>
											<td class="py-1 text-right">{formatCount(kind.totals.charges)}</td>
											<td class="py-1 text-right whitespace-nowrap">{formatKWh(kind.totals.energy)}</td>
										</tr>
									{/each}
								</tbody>
							</table>
							<p class="text-label-sm text-on-surface-variant mt-2">{m.summary_kinds_hint()}</p>
						</section>
						<section class="{cardClass} p-4">
							<h2 class="text-title-md font-bold mb-2">{m.summary_bands()}</h2>
							<table class="w-full text-left tabular-nums">
								<tbody>
									{#each bands as band (band.label)}
										<tr>
											<td class="py-1">{band.label}</td>
											<td class="py-1 text-right whitespace-nowrap">{formatKWh(band.energy)}</td>
											<td class="py-1 text-right">{Math.round((band.energy / totals.energy) * 100)} %</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</section>
						<section class="{cardClass} p-4">
							<h2 class="text-title-md font-bold mb-2">{m.summary_motives()}</h2>
							<table class="w-full text-left tabular-nums">
								<tbody>
									{#each result.stop_motives as motive (motive.motive)}
										<tr>
											<td class="py-1">{motiveLabel(motive.motive)}</td>
											<td class="py-1 text-right">{formatCount(motive.charges)}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</section>
					</div>

					{#if result.review_count > 0}
						<details class={cardClass} data-review>
							<summary class="p-4 cursor-pointer text-title-md font-bold">{m.summary_review({ count: formatCount(result.review_count) })}</summary>
							<div class="px-4 pb-3 text-label-sm text-on-surface-variant">
								<p>{m.summary_review_hint()}</p>
								{#if uncollected > 0}<p class="text-on-surface font-bold">{m.summary_not_collected_total({ total: formatEuros(uncollected) })}</p>{/if}
								{#if result.review_count > result.review.length}
									<p>{m.summary_review_truncated({ count: formatCount(result.review.length) })}</p>
								{/if}
							</div>
							<div class="overflow-x-auto">
								<table class="w-full text-left border-collapse tabular-nums">
									<thead>
										<tr class={headRowClass}>
											<th class="p-3">{m.summary_col_date()}</th>
											<th class="p-3">{m.stations_col_pool()}</th>
											<th class="p-3">{m.stations_col_station()}</th>
											<th class="p-3">{m.summary_col_issue()}</th>
											<th class="p-3 text-right">{m.summary_energy()}</th>
											<th class="p-3 text-right">{m.summary_value()}</th>
											<th class="p-3 text-right">{m.summary_collected()}</th>
											<th class="p-3 text-right">{m.payments_col_session()}</th>
										</tr>
									</thead>
									<tbody class="divide-y divide-outline-variant">
										{#each result.review as charge (charge.transaction_id)}
											<tr class="align-top" data-review-charge={charge.transaction_id}>
												<td class="p-3 whitespace-nowrap">{formatDateTime(charge.start)}</td>
												<td class="p-3">{@render installationCell(charge.pool_code, charge.name)}</td>
												<td class="p-3 font-mono text-sm break-all">{charge.station_name} [{charge.connector_id}]</td>
												<td class="p-3">{charge.issues.map((issue) => ISSUE_LABELS[issue]()).join(', ')}</td>
												<td class="p-3 text-right whitespace-nowrap">{formatKWh(charge.energy)}</td>
												<td class="p-3 text-right whitespace-nowrap">{charge.value > 0 ? formatEuros(charge.value) : '—'}</td>
												<td class="p-3 text-right whitespace-nowrap">{charge.collected > 0 ? formatEuros(charge.collected) : '—'}</td>
												<td class="p-3 text-right font-mono text-sm">#{charge.transaction_id}</td>
											</tr>
										{/each}
									</tbody>
								</table>
							</div>
						</details>
					{/if}
				</div>
			{/if}
		{/if}
	</main>
</div>

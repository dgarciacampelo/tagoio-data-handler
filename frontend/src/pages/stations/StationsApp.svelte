<!--
@component
Stations page of the eMSP dashboard: the stations that don't answer and the connectors out of order now, and the outages
recorded over a range of days, by station (GET /api/admin/outages).
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { apiFetch } from '$lib/api';
	import { getPageData } from '$lib/bootstrap';
	import type { OfflineStation, OutagesResult, PoolOption, StationOutages, StationsPage } from '$lib/contract.gen';
	import AdminHeader from '$lib/components/AdminHeader.svelte';
	import Icon from '$lib/components/Icon.svelte';
	import { errorMessage } from '$lib/errors';
	import { m } from '$lib/paraglide/messages';
	import { addDays, formatDateTime } from '../payments/payments';
	import {
		MAX_RANGE_DAYS,
		OLD_DAYS,
		RECENT_HOURS,
		checkWarning,
		connectorLabel,
		defaultRange,
		formatDuration,
		formatStart,
		isRecent,
		kindLabel,
		poolLabel,
		secondsBetween,
		splitOffline
	} from './stations';

	const view = getPageData<StationsPage>();
	const range = defaultRange(view?.today ?? new Date().toISOString().slice(0, 10));
	const offline = view ? splitOffline(view.offline, view.now, view.recorded_since) : { current: [], old: [] };

	let from = $state(range.from);
	let to = $state(range.to);
	let poolCode = $state('');
	let result = $state<OutagesResult | null>(null);
	let loading = $state(false);
	let error = $state('');
	const expanded = new SvelteSet<string>();

	async function load(event?: SubmitEvent) {
		event?.preventDefault();
		loading = true;
		error = '';
		try {
			const params = new URLSearchParams({ from, to });
			if (poolCode) params.set('pool_code', poolCode);
			result = await apiFetch<OutagesResult>('GET', `/api/admin/outages?${params}`);
			expanded.clear();
		} catch (failure) {
			error = errorMessage(failure);
			result = null; // It answers other filters than the ones shown
		} finally {
			loading = false;
		}
	}

	const keyOf = (s: { pool_code: number; station_name: string }) => `${s.pool_code}/${s.station_name}`;

	function toggle(station: StationOutages) {
		const key = keyOf(station);
		if (!expanded.delete(key)) expanded.add(key);
	}

	onMount(() => {
		if (view) void load();
	});

	const inputClass =
		'w-full bg-surface border border-outline-variant rounded-lg px-3 py-2 text-body-md focus:outline-none focus:border-primary focus:ring-1 focus:ring-primary transition-shadow';
	const labelClass = 'block text-label-sm font-bold text-on-surface-variant mb-1';
	const cardClass = 'bg-surface-container-lowest border border-outline-variant rounded-xl shadow-sm';
	const headRowClass = 'bg-surface-container-low border-b border-outline-variant text-on-surface-variant font-label-sm';
	const headingClass = 'text-title-md font-bold text-on-surface mb-3 flex items-center gap-2';
	const tagClass = 'font-label-caps text-label-caps px-2 py-1 rounded whitespace-nowrap';
</script>

{#snippet stationCell(station: PoolOption & { station_name: string })}
	<div class="font-mono text-sm break-all">{station.station_name}</div>
	<div class="text-label-sm text-on-surface-variant">{poolLabel(station)}</div>
{/snippet}

{#snippet offlineTable(stations: OfflineStation[], view: StationsPage)}
	<div class="overflow-x-auto">
		<table class="w-full text-left border-collapse">
			<thead>
				<tr class={headRowClass}>
					<th class="p-3">{m.stations_col_station()}</th>
					<th class="p-3">{m.stations_col_since()}</th>
					<th class="p-3">{m.stations_col_duration()}</th>
					<th class="p-3">{m.stations_col_note()}</th>
				</tr>
			</thead>
			<tbody class="divide-y divide-outline-variant">
				{#each stations as station (keyOf(station))}
					<tr class="align-top" data-offline={station.station_name}>
						<td class="p-3">{@render stationCell(station)}</td>
						<td class="p-3 whitespace-nowrap">
							{formatStart(station.since ?? view.recorded_since, station.since === null)}
						</td>
						<td class="p-3 whitespace-nowrap font-bold">
							{station.since ? formatDuration(secondsBetween(station.since, view.now)) : '—'}
						</td>
						<td class="p-3">
							{#if isRecent(station, view.now)}
								<span
									class="{tagClass} bg-status-preparing text-black"
									title={m.stations_recent_hint({ hours: String(RECENT_HOURS) })}>{m.stations_recent()}</span
								>
							{/if}
							{#if station.after_restart}
								<span class="text-label-sm text-on-surface-variant">{m.stations_after_restart()}</span>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{/snippet}

<div class="bg-background text-on-background min-h-screen pt-16 pb-10 font-body-md text-body-md antialiased">
	<AdminHeader
		title={m.stations_title()}
		icon="evStation"
		back={{ href: '/emsp-dashboard', label: m.payments_back(), icon: 'adminPanelSettings' }}
	/>

	<main class="max-w-[1440px] mx-auto p-4 md:p-8 w-full">
		{#if !view}
			<p class="text-error text-center py-10" role="alert">{m.stations_unavailable()}</p>
		{:else}
			<div class="flex flex-wrap items-center justify-between gap-3 mb-6">
				<div>
					<p class="text-title-md font-bold" data-summary>
						{m.stations_summary({ offline: String(view.offline.length), total: String(view.stations) })}
					</p>
					<p class="text-label-sm text-on-surface-variant">
						{m.stations_as_of({ time: formatDateTime(view.now) })}
						{m.stations_scope()}
					</p>
				</div>
				<button
					type="button"
					onclick={() => window.location.reload()}
					class="border border-outline hover:bg-surface-container-low text-primary font-label-caps text-label-caps py-1.5 px-4 rounded-lg transition-colors flex items-center gap-2"
				>
					<Icon name="refresh" size={18} />
					{m.stations_reload()}
				</button>
			</div>
			{#if view.check !== 'done'}
				<p class="text-error font-bold mb-4" role="alert" data-check={view.check}>{checkWarning(view)}</p>
			{/if}

			<section class="mb-8">
				<h2 class={headingClass}><Icon name="powerOff" class="text-error" />{m.stations_offline_heading()}</h2>
				<div class="{cardClass} overflow-hidden">
					{#if view.offline.length === 0}
						<p class="p-6 text-on-surface-variant">
							{view.check === 'done' ? m.stations_offline_none() : m.stations_offline_unknown()}
						</p>
					{/if}
					{#if offline.current.length > 0}
						{@render offlineTable(offline.current, view)}
					{/if}
					{#if offline.old.length > 0}
						<details class="border-t border-outline-variant">
							<summary class="p-3 cursor-pointer text-on-surface-variant">
								{m.stations_offline_old({ days: String(OLD_DAYS), count: String(offline.old.length) })}
							</summary>
							{@render offlineTable(offline.old, view)}
						</details>
					{/if}
				</div>
			</section>

			<section class="mb-8">
				<h2 class={headingClass}><Icon name="plumbing" class="text-error" />{m.stations_faults_heading()}</h2>
				<div class="{cardClass} overflow-x-auto">
					{#if view.faults.length === 0}
						<p class="p-6 text-on-surface-variant">{m.stations_faults_none()}</p>
					{:else}
						<table class="w-full text-left border-collapse">
							<thead>
								<tr class={headRowClass}>
									<th class="p-3">{m.stations_col_station()}</th>
									<th class="p-3">{m.stations_col_connector()}</th>
									<th class="p-3">{m.stations_col_error()}</th>
									<th class="p-3">{m.stations_col_since()}</th>
									<th class="p-3">{m.stations_col_duration()}</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-outline-variant">
								{#each view.faults as fault (`${keyOf(fault)}/${fault.connector_id}`)}
									<tr class="align-top" data-fault={fault.station_name}>
										<td class="p-3">{@render stationCell(fault)}</td>
										<td class="p-3 whitespace-nowrap">{connectorLabel(fault.connector_id)}</td>
										<td class="p-3 font-mono text-sm">{fault.error_code || '—'}</td>
										<td class="p-3 whitespace-nowrap">{formatStart(fault.since, fault.since_before)}</td>
										<td class="p-3 whitespace-nowrap font-bold">{formatDuration(secondsBetween(fault.since, view.now))}</td>
									</tr>
								{/each}
							</tbody>
						</table>
					{/if}
				</div>
			</section>

			<section>
				<h2 class={headingClass}><Icon name="tableChart" class="text-primary" />{m.stations_history_heading()}</h2>
				<div class="{cardClass} p-4 mb-4">
					<form onsubmit={load} class="flex flex-col md:flex-row gap-4 items-end">
						<div class="w-full md:flex-1">
							<label for="stations-from" class={labelClass}>{m.payments_from()}</label>
							<input type="date" id="stations-from" required min={addDays(to, 1 - MAX_RANGE_DAYS)} max={to} class={inputClass} bind:value={from} />
						</div>
						<div class="w-full md:flex-1">
							<label for="stations-to" class={labelClass}>{m.payments_to()}</label>
							<input type="date" id="stations-to" required min={from} max={view.today} class={inputClass} bind:value={to} />
						</div>
						<div class="w-full md:flex-1">
							<label for="stations-pool" class={labelClass}>{m.payments_pool()}</label>
							<select id="stations-pool" class={inputClass} value={poolCode} onchange={(e) => (poolCode = e.currentTarget.value)}>
								<option value="">{m.payments_all_pools()}</option>
								{#each view.pools as pool (pool.pool_code)}
									<option value={String(pool.pool_code)}>{poolLabel(pool)}</option>
								{/each}
							</select>
						</div>
						<button
							type="submit"
							disabled={loading}
							class="w-full md:w-auto bg-primary hover:bg-on-primary-fixed-variant text-on-primary font-label-caps text-label-caps py-2 px-6 rounded-lg transition-colors flex items-center justify-center gap-2 h-[42px] disabled:opacity-50"
						>
							<Icon name={loading ? 'progressActivity' : 'manageSearch'} size={18} class={loading ? 'animate-spin' : ''} />
							{m.payments_search()}
						</button>
					</form>
					<p class="text-label-sm text-on-surface-variant mt-3">
						{m.stations_history_recorded({ date: formatDateTime(view.recorded_since) })}
					</p>
					{#if error}
						<p class="text-error text-label-sm mt-sm" role="alert">{error}</p>
					{/if}
				</div>

				{#if result}
					<div class="{cardClass} overflow-x-auto">
						<table class="w-full text-left border-collapse">
							<thead>
								<tr class={headRowClass}>
									<th class="p-3">{m.stations_col_station()}</th>
									<th class="p-3 text-right">{m.stations_history_offline()}</th>
									<th class="p-3 text-right">{m.stations_history_time()}</th>
									<th class="p-3 text-right">{m.stations_history_faults()}</th>
									<th class="p-3 text-right">{m.stations_history_short()}</th>
									<th class="p-3 text-right">{m.stations_history_restarts()}</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-outline-variant">
								{#each result.stations as station (keyOf(station))}
									{@const open = expanded.has(keyOf(station))}
									<tr class="hover:bg-surface-container-low transition-colors align-top" data-history={station.station_name}>
										<td class="p-3">
											{#if station.outages.length > 0}
												<button
													type="button"
													class="text-left text-primary hover:underline"
													aria-expanded={open}
													title={m.stations_history_toggle({ station: station.station_name })}
													onclick={() => toggle(station)}
												>
													{@render stationCell(station)}
												</button>
											{:else}
												{@render stationCell(station)}
											{/if}
										</td>
										<td class="p-3 text-right">{station.offline_count}</td>
										<td class="p-3 text-right whitespace-nowrap font-bold">
											{station.offline_count > 0 ? formatDuration(station.offline_seconds) : '—'}
										</td>
										<td class="p-3 text-right">{station.fault_count}</td>
										<td class="p-3 text-right text-on-surface-variant">{station.short_count}</td>
										<td class="p-3 text-right text-on-surface-variant">{station.restart_count}</td>
									</tr>
									{#if open}
										<tr data-outages={station.station_name}>
											<td colspan="6" class="p-3 bg-surface-container-low">
												<table class="w-full text-left text-label-sm">
													<thead>
														<tr class="text-on-surface-variant">
															<th class="p-2">{m.stations_col_kind()}</th>
															<th class="p-2">{m.stations_col_since()}</th>
															<th class="p-2">{m.stations_col_end()}</th>
															<th class="p-2">{m.stations_col_total()}</th>
															<th class="p-2">{m.stations_col_note()}</th>
														</tr>
													</thead>
													<tbody>
														{#each station.outages as outage, i (i)}
															<tr>
																<td class="p-2 whitespace-nowrap">{kindLabel(outage)}</td>
																<td class="p-2 whitespace-nowrap">{formatStart(outage.start, outage.start_before)}</td>
																<td class="p-2 whitespace-nowrap">{outage.end ? formatDateTime(outage.end) : m.stations_ongoing()}</td>
																<td class="p-2 whitespace-nowrap">{formatDuration(outage.seconds)}</td>
																<td class="p-2">{outage.after_restart ? m.stations_after_restart() : outage.error_code}</td>
															</tr>
														{/each}
													</tbody>
												</table>
											</td>
										</tr>
									{/if}
								{:else}
									<tr>
										<td colspan="6" class="p-10 text-center text-on-surface-variant">{m.stations_history_empty()}</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
					<p class="text-label-sm text-on-surface-variant mt-2">
						{m.stations_history_rules({ short: String(result.short_minutes), restart: String(result.restart_minutes) })}
					</p>
				{/if}
			</section>
		{/if}
	</main>
</div>

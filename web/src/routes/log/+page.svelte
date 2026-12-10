<script lang="ts">
	import { onMount } from 'svelte';
	import { get, errText } from '#lib/api.ts';
	import { when, actionText, isFailedLogin } from '#lib/format.ts';
	import type { AuditEntry } from '#lib/types.ts';

	let entries = $state<AuditEntry[]>([]);
	let loading = $state(true);
	let loadErr = $state('');
	let retrying = $state(false);
	let query = $state('');

	const visible = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (!q) return entries;
		return entries.filter((e) =>
			[e.actor, actionText(e.action), e.target, e.detail, e.ip].join(' ').toLowerCase().includes(q)
		);
	});

	async function load() {
		try {
			entries = (await get<{ entries: AuditEntry[] }>('/audit')).entries;
			loadErr = '';
		} catch (e) {
			loadErr = errText(e);
		} finally {
			loading = false;
		}
	}

	async function retry() {
		retrying = true;
		await load();
		retrying = false;
	}

	onMount(load);
</script>

<svelte:head><title>Audit log · Avion</title></svelte:head>

<main class="page">
	<div class="head">
		<div class="title">
			<h1>Audit log</h1>
			{#if !loading && !loadErr}<p class="count">{entries.length === 300 ? 'Latest 300 entries' : `${entries.length} ${entries.length === 1 ? 'entry' : 'entries'}`}{query.trim() ? ` · ${visible.length} shown` : ''}</p>{/if}
		</div>
	</div>
	{#if entries.length}
		<div class="toolbar">
			<input type="search" placeholder="Search admin, action, target or IP" aria-label="Search the audit log" bind:value={query} />
		</div>
	{/if}

	{#if loading}
		<p class="empty wide">Loading audit log…</p>
	{:else if loadErr}
		<div class="empty wide" role="alert">
			<strong>Could not load audit log</strong>
			{loadErr} <button class="link" onclick={retry} disabled={retrying}>{retrying ? 'Trying again…' : 'Try again'}</button>
		</div>
	{:else if !visible.length}
		<p class="empty wide">{entries.length ? 'No entries match your search.' : 'No audit entries yet.'}</p>
	{:else}
		<div class="table-wrap wide">
			<table class="log">
				<thead>
					<tr><th>Time</th><th>Admin</th><th>Action</th><th>Target</th><th>Details</th><th>IP address</th></tr>
				</thead>
				<tbody>
					{#each visible as e (e.id)}
						<tr>
							<td class="num nowrap" data-label="Time">{when(e.at)}</td>
							<td class="wrap" data-label="Admin">{e.actor}</td>
							<td class:bad={isFailedLogin(e.action)} data-label="Action">{actionText(e.action)}</td>
							<td class="wrap" data-label="Target">{e.target}</td>
							<td class="wrap" data-label="Details">{e.detail}</td>
							<td class="num" data-label="IP address">{e.ip}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</main>

<style>
	/* Names and addresses never break inside a word on a wide table. */
	.log td.wrap { overflow-wrap: break-word; min-width: 8ch; }

	/* On a phone each entry is a card of labelled lines instead of six squeezed columns. */
	@media (max-width: 700px) {
		.log thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
		.log, .log tbody { display: block; }
		.log tr { display: grid; gap: 4px; padding: 12px 14px; border-bottom: 1px solid var(--line-soft); }
		.log tr:last-child { border-bottom: 0; }
		.log td { display: grid; grid-template-columns: 6.5rem minmax(0, 1fr); gap: 10px; padding: 0; border: 0; white-space: normal; overflow-wrap: anywhere; }
		.log td::before { content: attr(data-label); color: var(--ink-2); font-size: 12px; font-weight: 600; line-height: 1.7; }
		.log td:empty { display: none; }
		tbody tr:hover td { background: none; }
	}

	.nowrap {
		white-space: nowrap;
	}

	.bad {
		color: var(--red);
		font-weight: 600;
	}
</style>

<script lang="ts">
	import { onMount } from 'svelte';
	import { ChevronDown, CircleAlert, CircleCheck, CircleHelp } from '@lucide/svelte';
	import { get } from '#lib/api.ts';
	import { clock } from '#lib/format.ts';
	import type { Status } from '#lib/types.ts';

	let status = $state<Status | null>(null);
	let failed = $state(false);
	let open = $state(false);
	const count = (state: string) => status?.checks.filter((c) => c.state === state).length ?? 0;
	const ok = $derived(count('ok'));
	const unknown = $derived(count('unknown'));
	const issues = $derived(status?.checks.filter((c) => c.state === 'bad') ?? []);
	const checkedAt = $derived.by(() => {
		const d = status ? new Date(status.at) : null;
		return d && !isNaN(d.getTime()) ? clock.format(d) : '';
	});

	async function load() {
		try {
			status = await get<Status>('/status');
			failed = false;
		} catch {
			failed = true;
		}
	}

	onMount(() => {
		load();
		// The server caches the checks for two minutes; asking more often gains nothing.
		const timer = setInterval(load, 120_000);
		return () => clearInterval(timer);
	});
</script>

<section class="status" class:alert={issues.length > 0} aria-labelledby="status-title">
	<div class="summary">
		<h2 id="status-title">Server status{#if status?.domain}<span class="host">{status.domain}</span>{/if}</h2>
		{#if status}
			<ul class="counts" aria-label="Check results">
				{#if issues.length}<li class="bad"><CircleAlert size={16} aria-hidden="true" /><span class="num">{issues.length}</span> {issues.length === 1 ? 'issue' : 'issues'}</li>{/if}
				{#if unknown}<li class="unknown"><CircleHelp size={16} aria-hidden="true" /><span class="num">{unknown}</span> unchecked</li>{/if}
				<li class="ok"><CircleCheck size={16} aria-hidden="true" /><span class="num">{ok}</span> passing</li>
			</ul>
		{:else}
			<p class="hint" role={failed ? 'alert' : undefined}>{failed ? 'Could not load server status.' : 'Checking server…'}</p>
		{/if}
		<span class="sp"></span>
		{#if checkedAt}<span class="at">Checked {checkedAt}</span>{/if}
		{#if status}
			<button class="toggle" aria-expanded={open} aria-controls="status-checks" onclick={() => (open = !open)}>
				{open ? 'Hide checks' : 'All checks'}<ChevronDown size={16} aria-hidden="true" />
			</button>
		{/if}
	</div>

	{#if issues.length && !open}
		<ul class="checks issues" aria-label="Failing checks">
			{#each issues as c (c.key)}
				<li class="bad"><CircleAlert size={16} aria-hidden="true" /><strong>{c.label}</strong><span>{c.text}</span></li>
			{/each}
		</ul>
	{/if}
	{#if status && open}
		<ul class="checks" id="status-checks" aria-label="All server and DNS checks">
			{#each status.checks as c (c.key)}
				{@const Icon = c.state === 'bad' ? CircleAlert : c.state === 'unknown' ? CircleHelp : CircleCheck}
				<li class={c.state}><Icon size={16} aria-label={c.state === 'bad' ? 'Issue' : c.state === 'unknown' ? 'Unchecked' : 'Passing'} /><strong>{c.label}</strong><span>{c.text}</span></li>
			{/each}
		</ul>
	{/if}
</section>

<style>
	.status {
		--amber: #8a5a0b;
		grid-column: 1 / -1;
		border: 1px solid var(--line);
		border-radius: 12px;
		background: var(--surface);
	}
	.status.alert { border-color: var(--danger-line); }
	.summary { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 18px; padding: 8px 8px 8px 16px; min-height: 52px; }
	h2 { font-size: 14px; font-weight: 650; margin: 0; letter-spacing: 0; }
	.host { font-weight: 450; color: var(--ink-2); margin-left: 8px; }
	.counts { display: flex; flex-wrap: wrap; gap: 4px 16px; margin: 0; padding: 0; list-style: none; font-size: 13px; }
	.counts li { display: inline-flex; align-items: center; gap: 6px; font-weight: 550; }
	.counts .num { font-weight: 700; }
	.ok { color: var(--blue); }
	.unknown { color: var(--amber); }
	.bad { color: var(--red-dark); }
	.hint { margin: 0; }
	.sp { flex: 1; }
	.at { font-size: 12px; color: var(--ink-2); font-variant-numeric: tabular-nums; }
	.toggle { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; padding: 6px 10px; background: transparent; border-color: transparent; }
	.toggle :global(svg) { transition: transform .2s cubic-bezier(.16, 1, .3, 1); }
	.toggle[aria-expanded='true'] :global(svg) { transform: rotate(180deg); }

	.checks {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 240px), 1fr));
		gap: 0 24px;
		margin: 0;
		padding: 4px 16px 10px;
		list-style: none;
		border-top: 1px solid var(--line-soft);
	}
	.checks.issues { grid-template-columns: minmax(0, 1fr); background: #fff8f6; border-top-color: var(--danger-line); border-radius: 0 0 11px 11px; }
	.checks li { display: grid; grid-template-columns: 16px minmax(0, 1fr); column-gap: 8px; align-items: start; padding: 8px 0; font-size: 13px; }
	.checks li :global(svg) { margin-top: 1px; }
	.checks strong { color: var(--ink); font-weight: 650; }
	.checks span { grid-column: 2; color: var(--ink-2); overflow-wrap: anywhere; }
	.checks li.bad span { color: var(--red-dark); }
	.checks.issues li { grid-template-columns: 16px auto minmax(0, 1fr); }
	.checks.issues span { grid-column: 3; }

	@media (max-width: 600px) {
		.summary { padding: 8px 6px 8px 14px; }
		.at { display: none; }
		.checks.issues li { grid-template-columns: 16px minmax(0, 1fr); }
		.checks.issues span { grid-column: 2; }
	}
	@media (prefers-reduced-motion: reduce) { .toggle :global(svg) { transition: none; } }
</style>

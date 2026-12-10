<script lang="ts">
	import ActionIcon from '#lib/components/ActionIcon.svelte';
	import EditorDialog from '#lib/components/EditorDialog.svelte';
	import { onMount } from 'svelte';
	import { get, post, del, errText } from '#lib/api.ts';
	import { notify } from '#lib/session.svelte.ts';
	import type { Alias, Domain } from '#lib/types.ts';

	let aliases = $state<Alias[]>([]);
	let domains = $state<Domain[]>([]);
	let editor: EditorDialog | undefined = $state();
	let loading = $state(true);
	let loadErr = $state('');
	let retrying = $state(false);
	let query = $state('');

	let source = $state('');
	let destination = $state('');
	let err = $state('');
	let busy = $state(false);
	let confirmId = $state<number | null>(null);

	const visible = $derived(
		aliases.filter((a) => (a.source + ' ' + a.destination).includes(query.trim().toLowerCase()))
	);

	async function load() {
		try {
			const [a, d] = await Promise.all([
				get<{ aliases: Alias[] }>('/aliases'),
				get<{ domains: Domain[] }>('/domains')
			]);
			aliases = a.aliases;
			domains = d.domains;
			loadErr = '';
		} catch (e) {
			loadErr = errText(e);
		} finally {
			loading = false;
		}
	}

	async function add(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		err = '';
		try {
			const s = source.trim().toLowerCase();
			const d = destination.trim().toLowerCase();
			await post('/aliases', { source: s, destination: d });
			notify('ok', `${s} now forwards to ${d}.`);
			source = '';
			destination = '';
			editor?.close();
			await load();
		} catch (e) {
			err = errText(e);
		} finally {
			busy = false;
		}
	}

	async function remove(a: Alias) {
		busy = true;
		try {
			await del(`/aliases/${a.id}`);
			notify('ok', `Removed forwarding from ${a.source} to ${a.destination}.`);
			await load();
		} catch (e) {
			notify('fail', errText(e));
		} finally {
			busy = false;
			confirmId = null;
		}
	}

	async function retry() {
		retrying = true;
		await load();
		retrying = false;
	}

	onMount(load);
</script>

<svelte:head><title>Aliases · Avion</title></svelte:head>

<main class="page">
	<div class="head">
		<div class="title">
			<h1>Aliases</h1>
			{#if !loading && !loadErr}<p class="count">{aliases.length} forwarding {aliases.length === 1 ? 'rule' : 'rules'}</p>{/if}
		</div>
		<span class="sp"></span>
		<button class="primary" disabled={!editor} onclick={() => { source = ''; destination = ''; err = ''; editor?.show(); }}><ActionIcon name="add" label="Add alias" /></button>
	</div>
	{#if aliases.length}
		<div class="toolbar">
			<input type="search" placeholder="Search addresses" aria-label="Search addresses" bind:value={query} />
		</div>
	{/if}

	{#if loading}
		<p class="empty wide">Loading aliases…</p>
	{:else if loadErr}
		<div class="empty wide" role="alert">
			<strong>Could not load aliases</strong>
			{loadErr} <button class="link" onclick={retry} disabled={retrying}>{retrying ? 'Trying again…' : 'Try again'}</button>
		</div>
	{:else}
		{#if !aliases.length}
			<p class="empty">
				<strong>No aliases yet</strong>
				An alias forwards email from one address to another, such as from info@ to your mailbox.
			</p>
		{:else if !visible.length}
			<p class="empty">No aliases match your search.</p>
		{:else}
			<div class="table-wrap">
				<table>
					<thead>
						<tr><th>Alias address</th><th>Forward to</th><th class="r">Actions</th></tr>
					</thead>
					<tbody>
						{#each visible as a (a.id)}
							<tr>
								<td class="wrap">{a.source}</td>
								<td class="wrap">{a.destination}</td>
								<td class="r">
									{#if confirmId === a.id}
										<span class="row-btns end">
											<button class="danger" onclick={() => remove(a)} disabled={busy}>Yes, delete</button>
											<button onclick={() => (confirmId = null)}>Cancel</button>
										</span>
									{:else}
										<button class="action danger" onclick={() => (confirmId = a.id)}><ActionIcon name="delete" label="Delete" /></button>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}

		<EditorDialog bind:this={editor} label="Add alias" {busy} error={err}>
			<h2>Add alias</h2>
			{#if domains.length}
				<p>An alias can forward to multiple addresses. Add each destination separately.</p>
				<form onsubmit={add}>
					<div class="field">
						<label for="alias-source">Alias address</label>
						<input id="alias-source" bind:value={source} placeholder="info@{domains[0].name}" autocomplete="off" autocapitalize="off" spellcheck="false" required />
						<small>Use a domain managed here.</small>
					</div>
					<div class="field">
						<label for="alias-dest">Forward to</label>
						<input id="alias-dest" bind:value={destination} placeholder="admin@{domains[0].name}" autocomplete="off" autocapitalize="off" spellcheck="false" required />
						<small>You can use a local mailbox or an external address. If the alias address is also a mailbox, it will stop receiving copies.</small>
					</div>
					{#if err}<p class="error" role="alert">{err}</p>{/if}
					<div class="row-btns">
						<button class="primary" disabled={busy}>{busy ? 'Saving…' : 'Add alias'}</button>
					</div>
				</form>
			{:else}
				<p><a href="/domain">Add a domain</a> first.</p>
			{/if}
		</EditorDialog>
	{/if}
</main>

<style>
	.end {
		justify-content: flex-end;
	}
</style>

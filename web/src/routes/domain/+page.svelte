<script lang="ts">
	import ActionIcon from '#lib/components/ActionIcon.svelte';
	import EditorDialog from '#lib/components/EditorDialog.svelte';
	import { onMount } from 'svelte';
	import { get, post, del, errText } from '#lib/api.ts';
	import { app, notify } from '#lib/session.svelte.ts';
	import type { Domain } from '#lib/types.ts';

	let domains = $state<Domain[]>([]);
	let editor: EditorDialog | undefined = $state();
	let loading = $state(true);
	let loadErr = $state('');
	let retrying = $state(false);

	let name = $state('');
	let err = $state('');
	let busy = $state(false);
	let confirmId = $state<number | null>(null);

	async function load() {
		try {
			domains = (await get<{ domains: Domain[] }>('/domains')).domains;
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
			const n = name.trim().toLowerCase();
			await post('/domains', { name: n });
			notify('ok', `Domain ${n} added.`);
			name = '';
			editor?.close();
			await load();
		} catch (e) {
			err = errText(e);
		} finally {
			busy = false;
		}
	}

	async function remove(d: Domain) {
		busy = true;
		try {
			await del(`/domains/${d.id}`);
			notify('ok', `Domain ${d.name} deleted.`);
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

<svelte:head><title>Domains · Avion</title></svelte:head>

<main class="page">
	<div class="head">
		<div class="title">
			<h1>Domains</h1>
			{#if !loading && !loadErr}<p class="count">{domains.length} receiving mail on this server</p>{/if}
		</div>
		<span class="sp"></span>
		<button class="primary" disabled={!editor} onclick={() => { name = ''; err = ''; editor?.show(); }}><ActionIcon name="add" label="Add domain" /></button>
	</div>

	{#if loading}
		<p class="empty wide">Loading domains…</p>
	{:else if loadErr}
		<div class="empty wide" role="alert">
			<strong>Could not load domains</strong>
			{loadErr} <button class="link" onclick={retry} disabled={retrying}>{retrying ? 'Trying again…' : 'Try again'}</button>
		</div>
	{:else}
		{#if !domains.length}
			<p class="empty">
				<strong>No domains yet</strong>
				Select Add domain to create your first domain.
			</p>
		{:else}
			<div class="table-wrap">
				<table>
					<thead>
						<tr><th>Domain</th><th class="r">Mailboxes</th><th class="r">Aliases</th><th class="r">Actions</th></tr>
					</thead>
					<tbody>
						{#each domains as d (d.id)}
							{@const used = d.mailboxes + d.aliases > 0}
							<tr>
								<td class="wrap">{d.name}</td>
								<td class="r num">{d.mailboxes}</td>
								<td class="r num">{d.aliases}</td>
								<td class="r">
									{#if used}
										<span class="hint">In use</span>
									{:else if confirmId === d.id}
										<span class="row-btns end">
											<button class="danger" onclick={() => remove(d)} disabled={busy}>Yes, delete</button>
											<button onclick={() => (confirmId = null)}>Cancel</button>
										</span>
									{:else}
										<button class="action danger" onclick={() => (confirmId = d.id)}><ActionIcon name="delete" label="Delete" /></button>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}

		<EditorDialog bind:this={editor} label="Add domain" {busy} error={err}>
			<h2>Add domain</h2>
			<p>The server starts accepting mail for this domain as soon as you save it.</p>
			<form onsubmit={add}>
				<div class="field">
					<label for="domain-name">Domain name</label>
					<input id="domain-name" bind:value={name} placeholder="example.com" autocomplete="off" autocapitalize="off" spellcheck="false" required />
				</div>
				{#if err}<p class="error" role="alert">{err}</p>{/if}
				<div class="row-btns">
					<button class="primary" disabled={busy}>{busy ? 'Saving…' : 'Add domain'}</button>
				</div>
			</form>
			<h3>Setup outside Avion</h3>
			<ul>
				<li>Point the domain’s MX record to {app.session?.mailHost}</li>
				<li>Add SPF and DMARC records</li>
				<li>Set up a DKIM key for the new domain in your signing service</li>
			</ul>
			<p class="hint after">Remove all mailboxes and aliases before deleting the domain.</p>
		</EditorDialog>
	{/if}
</main>

<style>
	.end {
		justify-content: flex-end;
	}

	.after {
		margin: 14px 0 0;
	}
</style>

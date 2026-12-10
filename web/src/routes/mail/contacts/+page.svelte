<script lang="ts">
	import ActionIcon from '#lib/components/ActionIcon.svelte';
	import EditorDialog from '#lib/components/EditorDialog.svelte';
	import { onMount } from 'svelte';
	import { get, post, put, del, errText } from '#lib/api.ts';
	import { notify } from '#lib/session.svelte.ts';
	import type { Contact } from '#lib/types.ts';

	let contacts = $state<Contact[]>([]);
	let editor: EditorDialog | undefined = $state();
	let loading = $state(true);
	let loadErr = $state('');
	let query = $state('');

	let editing = $state<Contact | null>(null);
	let name = $state('');
	let email = $state('');
	let err = $state('');
	let busy = $state(false);
	let confirmId = $state<number | null>(null);

	const visible = $derived(
		contacts.filter((c) => (c.name + ' ' + c.email).toLowerCase().includes(query.trim().toLowerCase()))
	);

	async function load() {
		try {
			contacts = (await get<{ contacts: Contact[] }>('/mail/contacts')).contacts;
			loadErr = '';
		} catch (e) {
			loadErr = errText(e);
		} finally {
			loading = false;
		}
	}

	function open(c: Contact | null) {
		editor?.show();
		editing = c;
		name = c?.name ?? '';
		email = c?.email ?? '';
		err = '';
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		err = '';
		try {
			const body = { name: name.trim(), email: email.trim().toLowerCase() };
			if (editing) {
				await put(`/mail/contacts/${editing.id}`, body);
				notify('ok', `Contact ${body.email} saved.`);
			} else {
				await post('/mail/contacts', body);
				notify('ok', `${body.email} added to contacts.`);
			}
			editor?.close();
			await load();
		} catch (e) {
			err = errText(e);
		} finally {
			busy = false;
		}
	}

	async function remove(c: Contact) {
		busy = true;
		try {
			await del(`/mail/contacts/${c.id}`);
			notify('ok', `Contact ${c.email} deleted.`);
			if (editing?.id === c.id) editing = null;
			await load();
		} catch (e) {
			notify('fail', errText(e));
		} finally {
			busy = false;
			confirmId = null;
		}
	}

	onMount(load);
</script>

<svelte:head><title>Contacts · Avion</title></svelte:head>

<!-- "close" does not bubble, so it is caught on the way down: once the form is
     closed, the row it was editing is no longer highlighted. -->
<main class="page" onclosecapture={(e) => { if (e.target instanceof HTMLDialogElement) editing = null; }}>
	<div class="head">
		<div>
			<h1>Contacts</h1>
			{#if !loading && !loadErr}<p>{contacts.length} {contacts.length === 1 ? 'contact' : 'contacts'}, visible only to you</p>{/if}
		</div>
		<span class="sp"></span>
		<input type="search" placeholder="Search names or addresses" aria-label="Search names or addresses" bind:value={query} />
		<button class="primary" disabled={!editor} onclick={() => open(null)}><ActionIcon name="add" label="Add contact" /></button>
	</div>

	{#if loading}
		<p class="empty wide">Loading contacts…</p>
	{:else if loadErr}
		<div class="empty wide" role="alert">
			<strong>Could not load contacts</strong>
			{loadErr} <button class="link" onclick={load}>Try again</button>
		</div>
	{:else}
		{#if !contacts.length}
			<p class="empty">
				<strong>No contacts yet</strong>
				Addresses you email are added automatically and appear as suggestions when you compose a message.
			</p>
		{:else if !visible.length}
			<p class="empty">No contacts match your search.</p>
		{:else}
			<div class="table-wrap">
				<table>
					<thead>
						<tr><th>Name</th><th>Email address</th><th class="r">Actions</th></tr>
					</thead>
					<tbody>
						{#each visible as c (c.id)}
							<tr class:sel={editing?.id === c.id}>
								<td class="wrap">{c.name || '(no name)'}</td>
								<td class="wrap">{c.email}</td>
								<td class="r">
									{#if confirmId === c.id}
										<span class="row-btns end">
											<button class="danger" onclick={() => remove(c)} disabled={busy}>Yes, delete</button>
											<button onclick={() => (confirmId = null)}>Cancel</button>
										</span>
									{:else}
										<span class="row-btns end">
											<a class="action" href="/mail?to={encodeURIComponent(c.email)}"><ActionIcon name="mail" label="Compose" /></a>
											<button class="action" onclick={() => open(c)}><ActionIcon name="edit" label="Edit" /></button>
											<button class="action danger" onclick={() => (confirmId = c.id)}><ActionIcon name="delete" label="Delete" /></button>
										</span>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}

		<EditorDialog bind:this={editor} label="Contact form" {busy}>
			<form onsubmit={submit}>
				<h2>{editing ? 'Edit contact' : 'Add contact'}</h2>
				<div class="field">
					<label for="contact-name">Name</label>
					<input id="contact-name" bind:value={name} maxlength="100" autocomplete="off" />
					<small>Optional.</small>
				</div>
				<div class="field">
					<label for="contact-email">Email address</label>
					<input id="contact-email" bind:value={email} type="email" autocomplete="off" autocapitalize="off" spellcheck="false" required />
				</div>
				{#if err}<p class="error" role="alert">{err}</p>{/if}
				<div class="row-btns">
					<button class="primary" disabled={busy}>{busy ? 'Saving…' : editing ? 'Save contact' : 'Add contact'}</button>
				</div>
			</form>
		</EditorDialog>
	{/if}
</main>

<style>
	.row-btns.end {
		justify-content: flex-end;
		gap: 6px;
	}
</style>

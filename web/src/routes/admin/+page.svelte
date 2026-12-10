<script lang="ts">
	import ActionIcon from '#lib/components/ActionIcon.svelte';
	import EditorDialog from '#lib/components/EditorDialog.svelte';
	import { onMount } from 'svelte';
	import { get, post, put, del, errText } from '#lib/api.ts';
	import { app, notify } from '#lib/session.svelte.ts';
	import { onDay } from '#lib/format.ts';
	import type { Admin } from '#lib/types.ts';
	import PasswordField from '#lib/components/PasswordField.svelte';
	import { MAX_PASSWORD } from '#lib/password.ts';

	type Mode = 'add' | 'own' | 'reset';

	let admins = $state<Admin[]>([]);
	let editor: EditorDialog | undefined = $state();
	let loading = $state(true);
	let loadErr = $state('');
	let retrying = $state(false);

	let mode = $state<Mode>('add');
	let target = $state<Admin | null>(null); // whose password is being reset
	let username = $state('');
	let password = $state('');
	let current = $state('');
	let err = $state('');
	let busy = $state(false);
	let confirmId = $state<number | null>(null);

	const myId = $derived(app.session?.user?.id);
	// An admin that is a mailbox signs in with the mailbox password: there is none to set here.
	const isBox = (name: string) => name.includes('@');
	const meBox = $derived(isBox(app.session?.user?.username ?? ''));
	const addBox = $derived(isBox(username));

	async function load() {
		try {
			admins = (await get<{ admins: Admin[] }>('/admins')).admins;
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

	function open(next: Mode, who: Admin | null = null) {
		editor?.show();
		mode = next;
		target = who;
		username = '';
		password = '';
		current = '';
		err = '';
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		err = '';
		try {
			if (mode === 'add') {
				const name = username.trim().toLowerCase();
				await post('/admins', isBox(name) ? { username: name } : { username: name, password });
				notify('ok', isBox(name) ? `${name} now has admin access and can sign in with the mailbox password.` : `Admin ${name} added.`);
			} else if (mode === 'own') {
				await put('/account/password', { current, password });
				notify('ok', 'Your password changed. Other devices were signed out.');
			} else if (target) {
				await put(`/admins/${target.id}/password`, { password });
				notify('ok', `Password changed for ${target.username}. All their sessions were signed out.`);
			}
			editor?.close();
			password = current = '';
			target = null;
			await load();
		} catch (e) {
			err = errText(e);
		} finally {
			busy = false;
		}
	}

	async function remove(a: Admin) {
		busy = true;
		try {
			await del(`/admins/${a.id}`);
			notify('ok', `Admin ${a.username} removed.`);
			if (target?.id === a.id) target = null;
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

<svelte:head><title>Admin · Avion</title></svelte:head>

<main class="page">
	<div class="head">
		<div class="title">
			<h1>Admin</h1>
			{#if !loading && !loadErr}<p class="count">{admins.length} {admins.length === 1 ? 'account' : 'accounts'} with full access</p>{/if}
		</div>
		<span class="sp"></span>
		{#if !meBox}<button disabled={!editor} onclick={() => open('own')}>Change my password</button>{/if}
		<button class="primary" disabled={!editor} onclick={() => open('add')}><ActionIcon name="add" label="Add admin" /></button>
	</div>

	{#if loading}
		<p class="empty wide">Loading admins…</p>
	{:else if loadErr}
		<div class="empty wide" role="alert">
			<strong>Could not load admins</strong>
			{loadErr} <button class="link" onclick={retry} disabled={retrying}>{retrying ? 'Trying again…' : 'Try again'}</button>
		</div>
	{:else}
		<div class="table-wrap">
			<table>
				<thead>
					<tr><th>Username</th><th>Created</th><th class="r">Actions</th></tr>
				</thead>
				<tbody>
					{#each admins as a (a.id)}
						<tr class:sel={mode === 'reset' && target?.id === a.id}>
							<td class="wrap">{a.username}{a.id === myId ? ' (you)' : ''}</td>
							<td>{onDay(a.createdAt)}</td>
							<td class="r">
								{#if a.id === myId}
									{#if meBox}<span class="muted">Mailbox password</span>{:else}<button class="action" onclick={() => open('own')}><ActionIcon name="key" label="Change password" /></button>{/if}
								{:else if confirmId === a.id}
									<span class="row-btns end">
										<button class="danger" onclick={() => remove(a)} disabled={busy}>Yes, delete</button>
										<button onclick={() => (confirmId = null)}>Cancel</button>
									</span>
								{:else}
									<span class="row-btns end">
										{#if isBox(a.username)}<span class="muted">Mailbox password</span>{:else}<button class="action" onclick={() => open('reset', a)}><ActionIcon name="key" label="Reset password" /></button>{/if}
										<button class="action danger" onclick={() => (confirmId = a.id)}><ActionIcon name="delete" label="Delete" /></button>
									</span>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>

		<EditorDialog bind:this={editor} label="Admin form" {busy} error={err} onclose={() => (target = null)}>
			<form onsubmit={submit}>
				{#if mode === 'add'}
					<h2>Add admin</h2>
					<div class="field">
						<label for="admin-name">Username or mailbox address</label>
						<input id="admin-name" bind:value={username} autocomplete="off" autocapitalize="off" spellcheck="false" required />
						<small>
							{#if addBox}
								The mailbox owner can sign in with their email address and mailbox password to access webmail and the admin panel.
							{:else}
								Enter a username of 2–32 characters using lowercase letters, numbers, periods, hyphens, or underscores. You can also enter an existing mailbox address so its owner can sign in with their mailbox password.
							{/if}
						</small>
					</div>
					{#if !addBox}<PasswordField id="admin-pass" bind:value={password} />{/if}
				{:else if mode === 'own'}
					<h2>Change my password</h2>
					<!-- Tells a password manager which account the new password belongs to. -->
					<input type="text" autocomplete="username" value={app.session?.user?.username ?? ''} readonly hidden />
					<div class="field">
						<label for="own-current">Current password</label>
						<input id="own-current" bind:value={current} type="password" autocomplete="current-password" maxlength={MAX_PASSWORD} required />
					</div>
					<PasswordField id="own-pass" bind:value={password} label="New password" secret />
				{:else}
					<h2>Reset password for {target?.username}</h2>
					<PasswordField id="reset-pass" bind:value={password} label="New password" />
				{/if}
				{#if err}<p class="error" role="alert">{err}</p>{/if}
				<div class="row-btns">
					<button class="primary" disabled={busy}>
						{busy ? 'Saving…' : mode === 'add' ? 'Add admin' : 'Change password'}
					</button>
				</div>
			</form>
		</EditorDialog>
	{/if}
</main>

<style>
	.end {
		justify-content: flex-end;
	}

	.row-btns.end {
		gap: 6px;
	}

	.muted {
		color: var(--ink-2);
		font-size: 13px;
	}
</style>

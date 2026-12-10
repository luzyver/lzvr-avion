<script lang="ts">
	import { onMount } from 'svelte';
	import { get, put, errText } from '#lib/api.ts';
	import { app, notify } from '#lib/session.svelte.ts';
	import type { MailPrefs } from '#lib/types.ts';

	let loading = $state(true);
	let loadErr = $state('');

	let name = $state('');
	let signature = $state('');
	let remoteImages = $state(false);
	let err = $state('');
	let busy = $state(false);

	let current = $state('');
	let password = $state('');
	let again = $state('');
	let passErr = $state('');
	let passBusy = $state(false);

	const email = $derived(app.session?.mailbox?.email ?? '');
	const host = $derived(app.session?.mailHost ?? '');

	async function load() {
		try {
			const { prefs } = await get<{ prefs: MailPrefs }>('/mail/prefs');
			name = prefs.name;
			signature = prefs.signature;
			remoteImages = prefs.remoteImages;
			loadErr = '';
		} catch (e) {
			loadErr = errText(e);
		} finally {
			loading = false;
		}
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		err = '';
		try {
			const { prefs } = await put<{ prefs: MailPrefs }>('/mail/prefs', { name, signature, remoteImages });
			name = prefs.name;
			signature = prefs.signature;
			if (app.session?.mailbox) app.session.mailbox.name = prefs.name;
			notify('ok', 'Mail settings saved.');
		} catch (e) {
			err = errText(e);
		} finally {
			busy = false;
		}
	}

	async function changePassword(e: SubmitEvent) {
		e.preventDefault();
		passErr = '';
		if (password !== again) {
			passErr = 'The new passwords do not match.';
			return;
		}
		passBusy = true;
		try {
			await put('/mail/password', { current, password });
			current = password = again = '';
			notify('ok', 'Password changed. Other devices were signed out. Update the password in your email apps.');
		} catch (e) {
			passErr = errText(e);
		} finally {
			passBusy = false;
		}
	}

	onMount(load);
</script>

<svelte:head><title>Settings · Avion</title></svelte:head>

<main class="page">
	<div class="head">
		<div>
			<h1>Settings</h1>
			<p>{email}</p>
		</div>
	</div>

	{#if loading}
		<p class="empty wide">Loading settings…</p>
	{:else if loadErr}
		<div class="empty wide" role="alert">
			<strong>Could not load settings</strong>
			{loadErr} <button class="link" onclick={load}>Try again</button>
		</div>
	{:else}
		<section class="panel" aria-label="Mail settings">
			<form onsubmit={save}>
				<h2>Outgoing mail</h2>
				<div class="field">
					<label for="pref-name">Sender name</label>
					<input id="pref-name" bind:value={name} maxlength="100" autocomplete="name" />
					<small>Appears next to your email address on outgoing messages. Leave it blank to show only your address.</small>
				</div>
				<div class="field">
					<label for="pref-sign">Signature</label>
					<textarea id="pref-sign" bind:value={signature} rows="5" maxlength="2000"></textarea>
					<small>Added to new messages, replies, and forwards. Use up to 2,000 characters of plain text.</small>
				</div>
				<h2 class="next">Incoming mail</h2>
				<label class="check">
					<input type="checkbox" bind:checked={remoteImages} />
					<span>
						Always load remote images
						<small class="hint">When this is off, you can load images individually for each message. This helps prevent senders from tracking when you open messages.</small>
					</span>
				</label>
				{#if err}<p class="error" role="alert">{err}</p>{/if}
				<div class="row-btns">
					<button class="primary" disabled={busy}>{busy ? 'Saving…' : 'Save settings'}</button>
				</div>
			</form>
		</section>

		<section class="panel" aria-label="Change password">
			<form onsubmit={changePassword}>
				<h2>Change password</h2>
				{#if app.session?.demo}
					<p class="hint">Password changes are unavailable in demo mode.</p>
				{:else}
					<div class="field">
						<label for="pass-current">Current password</label>
						<input id="pass-current" bind:value={current} type="password" autocomplete="current-password" required />
					</div>
					<div class="field">
						<label for="pass-new">New password</label>
						<input id="pass-new" bind:value={password} type="password" autocomplete="new-password" minlength={app.session?.minPassword ?? 10} required />
						<small>Use at least {app.session?.minPassword ?? 10} characters.</small>
					</div>
					<div class="field">
						<label for="pass-again">Confirm new password</label>
						<input id="pass-again" bind:value={again} type="password" autocomplete="new-password" required />
					</div>
					{#if passErr}<p class="error" role="alert">{passErr}</p>{/if}
					<div class="row-btns">
						<button class="primary" disabled={passBusy}>{passBusy ? 'Saving…' : 'Change password'}</button>
					</div>
				{/if}
			</form>
		</section>

		<section class="panel" aria-label="Email apps">
			<h2>Set up an email app</h2>
			<p>Use these settings to open this mailbox in an email app on your computer or phone.</p>
			<h3>Incoming mail (IMAP)</h3>
			<dl>
				<dt>Server</dt>
				<dd>{host}</dd>
				<dt>Port</dt>
				<dd class="num">993</dd>
				<dt>Security</dt>
				<dd>SSL/TLS</dd>
			</dl>
			<h3>Outgoing mail (SMTP)</h3>
			<dl>
				<dt>Server</dt>
				<dd>{host}</dd>
				<dt>Port</dt>
				<dd class="num">587</dd>
				<dt>Security</dt>
				<dd>STARTTLS</dd>
			</dl>
			<h3>Sign in</h3>
			<dl>
				<dt>Username</dt>
				<dd>{email}</dd>
				<dt>Password</dt>
				<dd>This mailbox’s password</dd>
			</dl>
		</section>
	{/if}
</main>

<style>
	.page { max-width: 900px; }

	.next {
		margin-top: 8px;
	}

	.check span {
		display: grid;
		gap: 3px;
	}

	.panel h3:first-of-type {
		margin-top: 0;
	}

	.panel dl:last-child {
		margin-bottom: 0;
	}
</style>

<script lang="ts">
	import { post, errText } from '#lib/api.ts';
	import Brand from './Brand.svelte';
	import { app } from '#lib/session.svelte.ts';
	import type { Session } from '#lib/types.ts';

	let recovery = $state(false);
	let code = $state('');
	let notice = $state('');
	let username = $state('');
	let password = $state('');
	let err = $state('');
	let busy = $state(false);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		err = '';
		try {
			if (recovery) {
				await post('/recover', { email: username, password, code });
				recovery = false;
				password = code = '';
				notice = 'Password saved. Sign in with your new password.';
				return;
			}
			app.session = await post<Session>('/login', { username, password });
		} catch (e) {
			err = errText(e);
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{recovery ? 'Mailbox recovery' : 'Sign in'} · Avion</title></svelte:head>

<main class="entry">
	<section class="entry-form" aria-labelledby="entry-title">
		<header>
			<Brand />
			<span class="post">
				<img class="stamp" src="/airmail.webp" alt="" width="72" height="58" />
				<svg class="postmark" viewBox="0 0 120 64" aria-hidden="true">
					<circle cx="32" cy="32" r="26" />
					<circle cx="32" cy="32" r="20" />
					<text x="32" y="29" text-anchor="middle">PAR</text>
					<text x="32" y="41" text-anchor="middle">AVION</text>
					<path d="M60 16c8-5 16 5 24 0s16 5 24 0M60 28c8-5 16 5 24 0s16 5 24 0M60 40c8-5 16 5 24 0s16 5 24 0M60 52c8-5 16 5 24 0s16 5 24 0" />
				</svg>
			</span>
		</header>
		<form onsubmit={submit}>
			<h1 id="entry-title">{recovery ? 'Activate or recover a mailbox' : 'Sign in'}</h1>
			{#if notice}<p role="status">{notice}</p>{/if}
			<div class="field">
				<label for="login-user">{recovery ? 'Mailbox address' : app.session?.webmail ? 'Email address or username' : 'Username'}</label>
				<input id="login-user" bind:value={username} autocomplete="username" autocapitalize="off" spellcheck="false" required />
				{#if app.session?.webmail && !recovery}
					<small>Mailbox owners sign in with their email address and mailbox password.</small>
				{/if}
			</div>
			{#if recovery}
				<div class="field">
					<label for="recovery-code">Code from your server operator</label>
					<input id="recovery-code" bind:value={code} autocomplete="one-time-code" required />
				</div>
			{/if}
			<div class="field">
				<label for="login-pass">{recovery ? 'New password' : 'Password'}</label>
				<input id="login-pass" bind:value={password} type="password" autocomplete={recovery ? "new-password" : "current-password"} required />
			</div>
			{#if err}<p class="error" role="alert">{err}</p>{/if}
			<button class="primary" disabled={busy}>{busy ? 'Checking…' : recovery ? 'Save password' : 'Sign in'}</button>
			{#if !app.session?.demo}<button class="recovery" type="button" disabled={busy} onclick={() => {recovery = !recovery; password = code = err = notice = '';}}>{recovery ? 'Back to sign-in' : 'Activate or recover a mailbox'}</button>{/if}
			{#if app.session?.demo}
				<details><summary>Demo accounts</summary><p>
					This demo uses sample data. Sign in as an admin with <strong>admin</strong>{#if app.session.webmail}, or open the
						mailbox with <strong>admin@example.com</strong>{/if}. The password is <strong>avion-demo-123</strong>.
				</p></details>
			{/if}
		</form>
	</section>
</main>

<style>
	.entry {
		min-height: 100svh;
		display: grid;
		place-items: center;
		padding: clamp(20px, 5vw, 64px);
	}
	.entry-form {
		position: relative;
		overflow: hidden;
		width: min(100%, 468px);
		min-width: 0;
		padding: 30px 42px 24px;
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: 8px;
		box-shadow: 0 10px 30px -20px rgb(32 51 43 / 25%);
	}
	/* The red and blue edge of an airmail envelope. */
	.entry-form::before {
		content: '';
		position: absolute;
		inset: 0 0 auto;
		height: 6px;
		background: repeating-linear-gradient(-45deg, var(--red) 0 10px, var(--surface) 10px 16px, #2d4f86 16px 26px, var(--surface) 26px 32px);
	}
	.post { position: relative; display: inline-grid; margin-right: 6px; }
	.postmark {
		position: absolute; left: -66px; top: 10px; width: 96px; height: 52px;
		fill: none; stroke: var(--navy); stroke-width: 1.4; opacity: .55; transform: rotate(-12deg); pointer-events: none;
	}
	.postmark text { fill: var(--navy); stroke: none; font: 700 8px/1 'Libre Franklin Variable', system-ui, sans-serif; letter-spacing: .12em; }
	header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding-bottom: 20px;
		border-bottom: 1px solid var(--line);
	}
	.stamp {
		object-fit: cover;
		object-position: center 34%;
		border: 3px solid var(--surface);
		outline: 1px dashed var(--off);
		transform: rotate(4deg);
	}
	form { padding-top: 26px; gap: 18px; }
	h1 { font-size: 32px; line-height: 1.15; text-wrap: balance; }
	.field { gap: 6px; }
	.field input { min-height: 44px; font-size: 16px; }
	.primary { min-height: 46px; }
	.recovery {
		justify-self: center;
		min-height: 42px;
		color: var(--accent);
		background: transparent;
		border-color: transparent;
		font-size: 13px;
		text-decoration: underline;
		text-underline-offset: 3px;
	}
	.recovery:hover { background: var(--rail); }
	form p { margin: 0; }
	details { padding-top: 14px; border-top: 1px solid var(--line); font-size: 13px; color: var(--ink-2); }
	summary { cursor: pointer; }
	details p { margin-top: 10px; overflow-wrap: anywhere; }
	@media (max-width: 520px) {
		.entry { min-height: 100dvh; padding: clamp(16px, 6vw, 30px) 12px; }
		.entry-form { padding: 22px clamp(18px, 5vw, 26px) 16px; }
		.stamp { width: 62px; height: 50px; }
	}
</style>

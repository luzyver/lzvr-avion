<script lang="ts">
	import { app, notify } from '#lib/session.svelte.ts';
	import { randomPassword, MAX_PASSWORD } from '#lib/password.ts';

	// secret: the admin's own password. It is masked, with a show/hide toggle, and marked
	// as a new password so a password manager can offer to save it.
	let { value = $bindable(''), id, label = 'Password', secret = false }: {
		value: string; id: string; label?: string; secret?: boolean;
	} = $props();

	let shown = $state(false);
	const min = $derived(app.session?.minPassword ?? 10);

	function generate() {
		value = randomPassword();
		shown = true;
	}

	async function copy() {
		try {
			await navigator.clipboard.writeText(value);
			notify('ok', 'Password copied.');
		} catch {
			notify('fail', 'Could not copy the password. Copy it directly from the field.');
		}
	}
</script>

<div class="field">
	<label for={id}>{label}</label>
	<div class="joined">
		{#if secret}
			<input {id} bind:value type={shown ? 'text' : 'password'} autocomplete="new-password" spellcheck="false" autocapitalize="off" minlength={min} maxlength={MAX_PASSWORD} required />
			<button type="button" aria-pressed={shown} aria-controls={id} onclick={() => (shown = !shown)}>{shown ? 'Hide' : 'Show'}</button>
		{:else}
			<!-- Shown in clear on purpose: the admin has to pass it on to its owner. -->
			<input {id} bind:value type="text" autocomplete="off" spellcheck="false" autocapitalize="off" minlength={min} maxlength={MAX_PASSWORD} required />
		{/if}
		<button type="button" onclick={generate}>Generate</button>
		<button type="button" onclick={copy} disabled={!value}>Copy</button>
	</div>
	<small>
		Use at least {min} characters.
		{#if !secret}You can only view the password before saving it.{/if}
	</small>
</div>

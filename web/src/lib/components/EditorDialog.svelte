<script lang="ts">
	import type { Snippet } from 'svelte';
	import { notify } from '#lib/session.svelte.ts';

	// error: the form's current error. If it arrives after the dialog closed (Chrome lets a
	// second Escape close a dialog even while it is busy), it is shown as a notice instead.
	// onclose runs however the dialog closes, so the page can drop what the form was about.
	let { label, busy, error = '', onclose, children }: {
		label: string; busy: boolean; error?: string; onclose?: () => void; children: Snippet;
	} = $props();
	let dialog: HTMLDialogElement;

	export function show() {
		if (!dialog.open) dialog.showModal();
	}

	export function close() {
		dialog.close();
	}

	$effect(() => {
		if (error && dialog && !dialog.open) notify('fail', error);
	});
</script>

<dialog bind:this={dialog} class="panel" aria-label={label} oncancel={(event) => { if (busy) event.preventDefault(); }} onclose={() => onclose?.()}>
	{@render children()}
	<button class="dismiss" disabled={busy} onclick={close}>Close</button>
</dialog>

<style>
	dialog { color: var(--ink); width: min(32rem, calc(100% - 2rem)); max-height: calc(100svh - 2rem); overflow: auto; overscroll-behavior: contain; }
	dialog::backdrop { background: rgb(21 36 29 / 38%); }
	.dismiss { margin-top: 1rem; }
</style>

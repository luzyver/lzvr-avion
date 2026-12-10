<script lang="ts">
	import { page } from '$app/state';
	import { app } from '#lib/session.svelte.ts';

	const missing = $derived(page.status === 404);
	// A mailbox owner without admin rights has only the mail pages to go back to.
	const home = $derived(app.session?.user ? '/' : '/mail');
</script>

<svelte:head><title>{missing ? 'Page not found' : 'Error'} · Avion</title></svelte:head>

<main class="page">
	<div class="head">
		<div>
			<h1>{missing ? 'Page not found' : 'Something went wrong'}</h1>
			<p>
				{missing
					? 'This address does not match any page in Avion. Check the link, or go back to the start.'
					: page.error?.message || `The page could not be shown (${page.status}).`}
			</p>
		</div>
	</div>
	<p class="wide"><a class="button" href={home}>{app.session?.user ? 'Go to mailboxes' : 'Go to mail'}</a></p>
</main>

<style>
	.button {
		display: inline-flex;
		align-items: center;
		min-height: 40px;
		padding: 0 16px;
		border: 1px solid var(--line);
		border-radius: 8px;
		background: var(--surface);
		color: var(--ink);
		font-weight: 600;
		text-decoration: none;
	}
	.button:hover { background: var(--ground); }
</style>

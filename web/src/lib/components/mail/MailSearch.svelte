<script lang="ts">
	import { Search } from '@lucide/svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';

	let input = $state<HTMLInputElement>();
	const folder = $derived(page.url.searchParams.get('f'));
	const query = $derived(page.url.searchParams.get('q') ?? '');

	// The field stays mounted (and focused) across searches; it follows the address
	// when that changes from elsewhere: Back, a folder switch, "Clear search".
	$effect(() => {
		const q = query;
		void folder;
		if (input && input.value.trim() !== q) input.value = q;
	});

	// The field's own clear button (×) fires "search" with an empty value.
	$effect(() => {
		const el = input;
		if (!el) return;
		const cleared = () => {
			if (!el.value && query) run();
		};
		el.addEventListener('search', cleared);
		return () => el.removeEventListener('search', cleared);
	});

	function submit(event: SubmitEvent) {
		event.preventDefault();
		run();
	}

	function run() {
		const params = new URLSearchParams();
		if (folder) params.set('f', folder);
		const filter = page.url.searchParams.get('filter');
		if (filter) params.set('filter', filter);
		const text = input?.value.trim() ?? '';
		if (text) params.set('q', text);
		goto('/mail' + (params.size ? '?' + params : ''));
	}

	function shortcut(event: KeyboardEvent) {
		if (event.defaultPrevented || event.altKey || document.querySelector('dialog[open]')) return;
		const typing = event.target instanceof Element && event.target.closest('input,textarea,select,[contenteditable=true]');
		if ((event.key === '/' && !typing && !event.ctrlKey && !event.metaKey) ||
			(event.key.toLowerCase() === 'k' && (event.ctrlKey || event.metaKey))) {
			event.preventDefault();
			input?.focus();
			input?.select();
		}
	}
</script>

<svelte:window onkeydown={shortcut} />
<form role="search" onsubmit={submit}>
	<Search size={20} aria-hidden="true" />
	<input bind:this={input} type="search" placeholder="Search this folder" aria-label="Search messages in this folder" />
	<kbd aria-hidden="true">/</kbd>
</form>

<style>
	form { display: flex; align-items: center; gap: 12px; background: var(--rail); border-radius: 24px; padding: 0 16px; min-width: 0; }
	form:focus-within { outline: 2px solid var(--accent); }
	input { background: transparent; border: 0; flex: 1; min-width: 0; padding: 10px 0; min-height: 44px; }
	input:focus-visible { outline: none; }
	/* A keyboard shortcut means nothing on a touch screen. */
	@media (hover: none), (pointer: coarse), (max-width: 960px) { kbd { display: none; } }
	kbd { color: var(--ink-2); border: 1px solid var(--line); border-radius: 4px; padding: 0 5px; }
</style>

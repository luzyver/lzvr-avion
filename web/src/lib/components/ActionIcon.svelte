<script lang="ts">
	import { Forward, KeyRound, Mail, Paperclip, Plus, Power, Reply, SquarePen, Star, Trash2 } from '@lucide/svelte';

	const icons = {
		add: Plus, edit: SquarePen, delete: Trash2, key: KeyRound, mail: Mail,
		power: Power, reply: Reply, forward: Forward, attach: Paperclip, star: Star
	};
	// caption 'auto' hides the label on small screens (it stays for screen readers);
	// 'always' keeps it visible where an icon alone would not say what the button does.
	let { name, label, filled = false, caption = 'auto' }: {
		name: keyof typeof icons; label?: string; filled?: boolean; caption?: 'auto' | 'always';
	} = $props();
	const Icon = $derived(icons[name]);
</script>

<Icon class="action-icon" aria-hidden="true" focusable="false" strokeWidth={1.75} fill={filled ? 'currentColor' : 'none'} />
{#if label} <span class="action-caption" class:keep={caption === 'always'}>{label}</span>{/if}

<style>
	:global(.action-icon) { display: inline-block; width: 1.05em; height: 1.05em; vertical-align: -.15em; flex: none; }
	@media (max-width: 600px) {
		.action-caption:not(.keep) { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
		:global(.action-icon) { width: 18px; height: 18px; }
	}
</style>

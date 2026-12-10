<script lang="ts" module>
	export type MenuItem = { label: string; run?: () => void; href?: string; download?: boolean; danger?: boolean; disabled?: boolean };
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import { ChevronDown } from '@lucide/svelte';

	// A button that opens a short list of actions. Escape and a click outside close it;
	// the arrow keys move between the items.
	let {
		label,
		items,
		disabled = false,
		align = 'start',
		caption = 'auto',
		trigger,
		head,
		class: cls = ''
	}: {
		label: string;
		items: MenuItem[];
		disabled?: boolean;
		align?: 'start' | 'end';
		caption?: 'auto' | 'always' | 'never';
		trigger?: Snippet;
		head?: Snippet;
		class?: string;
	} = $props();

	const id = $props.id();
	let open = $state(false);
	let root = $state<HTMLElement>();
	let button = $state<HTMLButtonElement>();

	function entries() {
		return [...(root?.querySelectorAll<HTMLElement>('[role=menuitem]:not([aria-disabled=true])') ?? [])];
	}

	function toggle() {
		open = !open;
		if (open) queueMicrotask(() => entries()[0]?.focus());
	}

	function close(focus = false) {
		open = false;
		if (focus) button?.focus();
	}

	$effect(() => {
		if (!open) return;
		const outside = (e: PointerEvent) => {
			if (root && !root.contains(e.target as Node)) close();
		};
		document.addEventListener('pointerdown', outside);
		return () => document.removeEventListener('pointerdown', outside);
	});

	function key(e: KeyboardEvent) {
		if (!open) return;
		if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			close(true);
		} else if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Home' || e.key === 'End') {
			const all = entries();
			if (!all.length) return;
			e.preventDefault();
			const at = all.indexOf(document.activeElement as HTMLElement);
			const next = e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1
				: (at + (e.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length;
			all[next].focus();
		} else if (e.key === 'Tab') close();
	}

	function pick(item: MenuItem) {
		if (item.disabled) return;
		close(!item.href);
		item.run?.();
	}
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="menu {cls}" bind:this={root} onkeydown={key}>
	<button
		type="button"
		class="trigger"
		bind:this={button}
		aria-haspopup="menu"
		aria-expanded={open}
		aria-controls={id}
		aria-label={trigger || caption === 'never' ? label : undefined}
		title={caption === 'always' ? undefined : label}
		{disabled}
		onclick={toggle}
	>
		{#if trigger}{@render trigger()}{:else}
			{#if caption !== 'never'}<span class="cap" class:keep={caption === 'always'}>{label}</span>{/if}
			<ChevronDown size={16} aria-hidden="true" />
		{/if}
	</button>
	{#if open}
		<div class="panel" class:end={align === 'end'} id={id}>
			{#if head}{@render head()}{/if}
			<div role="menu" aria-label={label}>
				{#each items as item, i (i)}
					{#if item.href}
						<a role="menuitem" href={item.href} download={item.download || undefined} class:danger={item.danger} onclick={() => pick(item)}>{item.label}</a>
					{:else}
						<button type="button" role="menuitem" class:danger={item.danger} aria-disabled={item.disabled || undefined} onclick={() => pick(item)}>{item.label}</button>
					{/if}
				{/each}
			</div>
		</div>
	{/if}
</div>

<style>
	.menu { position: relative; display: inline-flex; }
	.trigger { display: inline-flex; align-items: center; gap: 6px; }
	.panel {
		position: absolute; top: calc(100% + 4px); left: 0; z-index: 30;
		min-width: 200px; max-width: min(320px, calc(100vw - 24px)); max-height: min(420px, 70dvh); overflow: auto;
		padding: 6px; border: 1px solid var(--line); border-radius: 10px; background: var(--surface);
		box-shadow: 0 10px 28px rgb(31 48 41 / 16%);
	}
	.panel.end { left: auto; right: 0; }
	[role=menu] { display: grid; }
	[role=menuitem] {
		display: block; width: 100%; padding: 9px 12px; border: 0; border-radius: 6px; background: transparent;
		color: var(--ink); font: inherit; font-size: 14px; font-weight: 450; text-align: left; text-decoration: none;
		overflow-wrap: anywhere; min-height: 40px;
	}
	[role=menuitem]:hover, [role=menuitem]:focus-visible { background: var(--selected); outline: none; }
	[role=menuitem].danger { color: var(--red); }
	[role=menuitem][aria-disabled] { color: var(--off); cursor: default; background: transparent; }
	@media (max-width: 600px) {
		.cap:not(.keep) { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
	}
</style>

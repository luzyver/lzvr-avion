<script lang="ts">
	import type { Contact } from '#lib/types.ts';

	let {
		value = $bindable(''),
		id,
		label,
		contacts,
		required = false,
		invalid = false,
		onenter
	}: {
		value: string;
		id: string;
		label: string;
		contacts: Contact[];
		required?: boolean;
		invalid?: boolean;
		onenter?: () => void; // Enter with no suggestion open: the field is done, move on
	} = $props();

	let open = $state(false);
	let active = $state(0);

	// The address being typed is whatever follows the last comma.
	const typed = $derived(value.slice(value.lastIndexOf(',') + 1).trim().toLowerCase());
	const matches = $derived(
		typed.length < 1
			? []
			: contacts
					.filter((c) => c.email.includes(typed) || c.name.toLowerCase().includes(typed))
					.filter((c) => !value.toLowerCase().includes(c.email))
					.slice(0, 6)
	);
	const shown = $derived(open && matches.length > 0);
	// The list can shrink under the highlight while typing.
	const current = $derived(Math.max(0, Math.min(active, matches.length - 1)));

	function pick(c: Contact) {
		const done = value.slice(0, value.lastIndexOf(',') + 1).trim();
		const name = /[,;<>@"()]/.test(c.name) ? `"${c.name.replace(/["\\]/g, '')}"` : c.name;
		value = `${done ? done + ' ' : ''}${name ? `${name} <${c.email}>` : c.email}, `;
		open = false;
	}

	function key(e: KeyboardEvent) {
		if (e.isComposing) return;
		if (e.key === 'Enter') {
			// Enter never sends the form from an address field.
			e.preventDefault();
			if (shown) pick(matches[current]);
			else onenter?.();
			return;
		}
		// Tab is left alone: it moves on to the next field like everywhere else.
		if (!shown) return;
		if (e.key === 'ArrowDown') active = (current + 1) % matches.length;
		else if (e.key === 'ArrowUp') active = (current + matches.length - 1) % matches.length;
		else if (e.key === 'Escape') open = false;
		else return;
		e.preventDefault();
	}
</script>

<div class="addr">
	<label for={id}>{label}</label>
	<div class="box">
		<input
			{id}
			bind:value
			{required}
			autocomplete="off"
			autocapitalize="off"
			spellcheck="false"
			role="combobox"
			aria-expanded={shown}
			aria-controls="{id}-list"
			aria-autocomplete="list"
			aria-activedescendant={shown ? `${id}-opt-${current}` : undefined}
			aria-invalid={invalid || undefined}
			oninput={() => ((open = true), (active = 0))}
			onkeydown={key}
			onblur={() => (open = false)}
		/>
		{#if shown}
			<ul id="{id}-list" role="listbox" aria-label="Matching contacts">
				{#each matches as c, i (c.id)}
					<!-- mousedown, not click: the field's blur would close the list first -->
					<li
						id="{id}-opt-{i}"
						role="option"
						aria-selected={i === current}
						class:on={i === current}
						onmousedown={(e) => (e.preventDefault(), pick(c))}
					>
						{c.name || c.email}{#if c.name}<span>{c.email}</span>{/if}
					</li>
				{/each}
			</ul>
		{/if}
	</div>
</div>

<style>
	.addr {
		display: grid;
		grid-template-columns: 64px minmax(0, 1fr);
		align-items: center;
		gap: 10px;
	}

	label {
		font-size: 13px;
		font-weight: 600;
	}

	.box {
		position: relative;
	}

	input {
		width: 100%;
	}

	ul {
		position: absolute;
		z-index: 2;
		left: 0;
		right: 0;
		top: 100%;
		margin: 2px 0 0;
		padding: 0;
		list-style: none;
		background: var(--surface);
		border: 1px solid var(--off);
	}

	li {
		padding: 8px 12px;
		cursor: pointer;
		overflow-wrap: anywhere;
	}

	li.on {
		background: var(--selected);
	}

	li span {
		color: var(--ink-2);
		margin-left: 8px;
		font-size: 13px;
	}
</style>

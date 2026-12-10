<script lang="ts">
	import ActionIcon from '#lib/components/ActionIcon.svelte';
	import StatusBand from '#lib/components/StatusBand.svelte';
	import { X } from '@lucide/svelte';
	import { onMount, tick, untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { get, post, put, del, errText } from '#lib/api.ts';
	import { app, notify } from '#lib/session.svelte.ts';
	import { bytes, onDay, actionText } from '#lib/format.ts';
	import type { Domain, Mailbox, MailboxDetail } from '#lib/types.ts';

	type Mode = 'detail' | 'create' | 'password' | 'alias' | 'disable' | 'delete';

	let mailboxes = $state<Mailbox[]>([]);
	let domains = $state<Domain[]>([]);
	let loading = $state(true);
	let loadErr = $state('');
	let retrying = $state(false);

	let domainId = $state(0); // 0 = every domain
	let query = $state('');
	let selectedId = $state<number | null>(null);
	let detail = $state<MailboxDetail | null>(null);
	let detailFailed = $state(false);

	let mode = $state<Mode>('detail');
	let panelOpen = $state(false);
	let err = $state('');
	let busy = $state(false);

	// Form fields, reset each time a form opens.
	let local = $state('');
	let formDomain = $state(0);
	let aliasSource = $state('');
	let purge = $state(false);
	let confirmText = $state('');

	// The open panel lives in the URL (?id=12, or ?new for the create form), so a link opens
	// it and, on a phone where the panel replaces the list, Back returns to the list.
	const urlId = $derived.by(() => {
		const n = Number(page.url.searchParams.get('id'));
		return Number.isInteger(n) && n > 0 ? n : null;
	});
	const urlNew = $derived(page.url.searchParams.has('new'));
	// Whether this page pushed the history entry the panel is on, so closing can go Back.
	let pushed = false;
	// Where the list was when a row was opened on a phone, to come back to it.
	let listScroll = 0;
	let lastRow: number | null = null;

	const visible = $derived(
		mailboxes.filter(
			(b) => (!domainId || b.domainId === domainId) && b.email.includes(query.trim().toLowerCase())
		)
	);
	const selected = $derived(mailboxes.find((b) => b.id === selectedId) ?? null);
	const inactive = $derived(mailboxes.filter((b) => !b.active).length);
	// Mailboxes have no quota, so each usage bar is measured against the largest mailbox.
	const largest = $derived(Math.max(0, ...mailboxes.map((b) => b.usage ?? 0)));
	const total = $derived(mailboxes.reduce((sum, b) => sum + (b.usage ?? 0), 0));
	const share = (n: number | null) => (n && largest ? Math.max(2, (n / largest) * 100) : 0);
	const domainName = (id: number) => domains.find((d) => d.id === id)?.name ?? '';
	// The mailbox this admin is signed in with, if any: switching it off locks them out of it.
	const ownMailbox = $derived(
		!!selected && [app.session?.mailbox?.email, app.session?.user?.username].includes(selected.email)
	);

	const narrow = () => matchMedia('(max-width: 960px)').matches;

	function navigate(params: string, push: boolean) {
		if (push) pushed = true;
		return goto(params ? `?${params}` : page.url.pathname, { replace: !push, reset: false });
	}

	// Rows and the create button open the panel; on a phone that is a new history entry.
	function openPanel(params: string) {
		const push = narrow() && !panelOpen;
		if (push) listScroll = scrollY;
		return navigate(params, push);
	}

	function closePanel() {
		if (pushed) history.back();
		else navigate('', false);
	}

	$effect(() => {
		const id = urlId;
		const isNew = urlNew;
		untrack(() => follow(id, isNew));
	});

	// follow brings the panel in line with the URL.
	async function follow(id: number | null, isNew: boolean) {
		if (isNew) {
			if (mode !== 'create' || !panelOpen) {
				panelOpen = true;
				open('create');
				await revealPanel();
			}
		} else if (id !== null) {
			if (id === selectedId && panelOpen && mode !== 'create') return;
			if (id !== selectedId) {
				detail = null;
				detailFailed = false;
			}
			selectedId = id;
			lastRow = id;
			panelOpen = true;
			open('detail');
			revealPanel();
			await loadDetail();
		} else if (panelOpen) {
			pushed = false;
			panelOpen = false;
			open('detail');
			await tick();
			if (narrow()) scrollTo(0, listScroll);
			document.querySelector<HTMLElement>(`[data-row="${lastRow}"]`)?.focus({ preventScroll: true });
		}
	}

	// On a phone the panel takes the list's place: start it at the top, focus on its title.
	async function revealPanel() {
		if (!narrow()) return;
		await tick();
		scrollTo(0, 0);
		document.getElementById('panel-title')?.focus({ preventScroll: true });
	}

	// follow: whether a URL pointing at a missing mailbox (or at ?new without a domain)
	// should fall back to the list. A delete closes the panel itself instead.
	async function load(follow = true) {
		try {
			const [m, d] = await Promise.all([
				get<{ mailboxes: Mailbox[] }>('/mailboxes'),
				get<{ domains: Domain[] }>('/domains')
			]);
			mailboxes = m.mailboxes;
			domains = d.domains;
			loadErr = '';
			if (mode === 'create' && !domains.some((d) => d.id === formDomain)) formDomain = domainId || domains[0]?.id || 0;
			const missing = urlId !== null && !mailboxes.some((b) => b.id === urlId);
			if (follow && (missing || (urlNew && !domains.length))) await navigate('', false);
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

	async function loadDetail() {
		if (selectedId === null) return;
		const id = selectedId;
		try {
			const d = await get<MailboxDetail>(`/mailboxes/${id}`);
			// A slow answer for a row the admin already left is dropped.
			if (id === selectedId) {
				detail = d;
				detailFailed = false;
			}
		} catch (e) {
			if (id === selectedId) {
				detail = null;
				detailFailed = true;
				err = errText(e);
			}
		}
	}

	function open(next: Mode) {
		mode = next;
		err = '';
		if (next === 'create') {
			local = '';
			formDomain = domainId || domains[0]?.id || 0;
		}
		if (next === 'alias') aliasSource = '';
		if (next === 'delete') {
			purge = false;
			confirmText = '';
		}
	}

	// run wraps a write: one at a time, errors shown in the panel.
	async function run(e: Event | null, work: () => Promise<void>) {
		e?.preventDefault();
		busy = true;
		err = '';
		try {
			await work();
		} catch (e) {
			err = errText(e);
		} finally {
			busy = false;
		}
	}

	const create = (e: Event) =>
		run(e, async () => {
			const name = local.trim().toLowerCase();
			if (name.includes('@')) {
				err = 'Enter only the part before the @. Choose the domain next to it.';
				return;
			}
			const email = `${name}@${domainName(formDomain)}`;
			const { id } = await post<{ id: number }>('/mailboxes', { email });
			notify('ok', `Mailbox ${email} created. Ask the server operator to give the activation code to the owner.`);
			await load();
			// The create form's history entry becomes the new mailbox's.
			await navigate(`id=${id}`, false);
		});

	const requestRecovery = (e: Event) =>
		run(e, async () => {
			await post(`/mailboxes/${selectedId}/recovery`, {});
			notify('ok', `Recovery request recorded for ${selected?.email}.`);
			open('detail');
			await loadDetail();
		});

	const addAlias = (e: Event) =>
		run(e, async () => {
			const source = aliasSource.trim().toLowerCase();
			await post('/aliases', { source, destination: selected?.email });
			notify('ok', `${source} now forwards to ${selected?.email}.`);
			open('detail');
			await loadDetail();
		});

	const setActive = (active: boolean) =>
		run(null, async () => {
			await put(`/mailboxes/${selectedId}/active`, { active });
			notify('ok', `${selected?.email} ${active ? 'enabled' : 'disabled'}.`);
			open('detail');
			await load();
			await loadDetail();
		});

	// Disabling the admin's own mailbox asks first; any other one switches straight away.
	function toggleActive() {
		if (!selected) return;
		if (selected.active && ownMailbox) open('disable');
		else setActive(!selected.active);
	}

	async function remove(e: Event) {
		e.preventDefault();
		const id = selectedId;
		const email = selected?.email;
		busy = true;
		err = '';
		let failure = '';
		try {
			await del(`/mailboxes/${id}${purge ? '?purge=1' : ''}`);
		} catch (x) {
			failure = errText(x);
		}
		try {
			// Always reload: a delete that failed half-way may already have removed the row.
			await load(false);
			const gone = !mailboxes.some((b) => b.id === id);
			if (loadErr || gone) {
				// With the list unavailable it is unknown whether the row went; say what failed.
				if (!failure) notify('ok', `Mailbox ${email} deleted.`);
				else if (gone && !loadErr) notify('fail', `Mailbox ${email} was deleted, but cleaning up failed: ${failure}`);
				else notify('fail', failure);
				selectedId = null;
				detail = null;
				closePanel();
			} else {
				err = failure;
				await loadDetail();
			}
		} finally {
			busy = false;
		}
	}

	// Escape steps back: from a form to the details, from the details to the full list.
	function onKey(e: KeyboardEvent) {
		if (e.key !== 'Escape' || e.defaultPrevented || !panelOpen || busy) return;
		const t = e.target as HTMLElement | null;
		if (t?.closest('dialog')) return;
		if (t?.matches('input, select, textarea') && !t.closest('.panel')) return;
		e.preventDefault();
		if (mode !== 'detail' && mode !== 'create') open('detail');
		else closePanel();
	}

	onMount(load);
</script>

<svelte:window onkeydown={onKey} />

<svelte:head><title>Mailboxes · Avion</title></svelte:head>

<main class="page" class:panel-open={panelOpen}>
	<div class="head mailbox-head">
		<div class="title">
			<h1>Mailboxes</h1>
			{#if !loading && !loadErr}
				<p class="count">{mailboxes.length} {mailboxes.length === 1 ? 'mailbox' : 'mailboxes'}{inactive ? ` · ${inactive} inactive` : ''}{total ? ` · ${bytes(total)} stored` : ''}</p>
			{/if}
		</div>
		<span class="sp"></span>
		<button class="primary create" onclick={() => openPanel('new')} disabled={busy || !!loadErr || !domains.length}><ActionIcon name="add" label="Create mailbox" /></button>
	</div>
	<div class="status-row"><StatusBand /></div>
	{#if mailboxes.length}
		<div class="toolbar mailbox-filters">
			<input type="search" placeholder="Search addresses" aria-label="Search addresses" bind:value={query} />
			{#if domains.length > 1}
				<select aria-label="Domain" bind:value={domainId}>
					<option value={0}>All domains</option>
					{#each domains as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
				</select>
			{/if}
		</div>
	{/if}
	<div class="mailbox-list">
		{#if loading}
			<p class="empty wide">Loading mailboxes…</p>
		{:else if loadErr}
			<div class="empty wide" role="alert">
				<strong>Could not load mailboxes</strong>
				{loadErr} <button class="link" onclick={retry} disabled={retrying}>{retrying ? 'Trying again…' : 'Try again'}</button>
			</div>
		{:else if !domains.length}
			<p class="empty">
				<strong>No domains yet</strong>
				<a href="/domain">Add a domain</a> before creating a mailbox.
			</p>
		{:else if !mailboxes.length}
			<p class="empty">
				<strong>No mailboxes yet</strong>
				Select Create mailbox to add your first one.
			</p>
		{:else if !visible.length}
			<p class="empty">No addresses match your search.</p>
		{:else}
			<div class="table-wrap">
				<table>
					<thead>
						<tr><th>Address</th><th>Status</th><th class="r">Usage</th></tr>
					</thead>
					<tbody>
						{#each visible as b (b.id)}
							<tr class:sel={panelOpen && b.id === selectedId && mode !== 'create'}>
								<td>
									<button class="row" data-row={b.id} disabled={busy} onclick={() => openPanel(`id=${b.id}`)} aria-pressed={panelOpen && b.id === selectedId && mode !== 'create'}>
										{b.email}
									</button>
								</td>
								<td class="st {b.active ? 'ok' : 'off'}">{b.active ? 'Active' : 'Inactive'}</td>
								<td class="r usage">
									<span class="usage-cell">
										{#if largest}<span class="bar" aria-hidden="true"><span style:width="{share(b.usage)}%"></span></span>{/if}
										<span class="num">{bytes(b.usage)}</span>
									</span>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</div>
	{#if !loading && !loadErr}
		{#if panelOpen}
			<button class="back-list" disabled={busy} onclick={closePanel}>Back to mailboxes</button>
		{/if}
		{#if mode === 'create'}
			<section class="panel" aria-labelledby="panel-title">
				<div class="panel-head">
					<h2 id="panel-title" tabindex="-1">Create mailbox</h2>
					<button class="close" aria-label="Close" title="Close (Esc)" disabled={busy} onclick={closePanel}><X size={18} aria-hidden="true" /></button>
				</div>
				<p>The address can receive email as soon as you save it.</p>
				<form onsubmit={create}>
					<div class="field">
						<label for="new-local">Address</label>
						<div class="joined">
							<input id="new-local" bind:value={local} placeholder="name" autocomplete="off" autocapitalize="off" spellcheck="false" required
								pattern="[^@]+" title="Enter only the part before the @" aria-invalid={local.includes('@') || undefined} aria-describedby="new-local-hint" />
							{#if domains.length > 1}
								<select aria-label="Email domain" bind:value={formDomain}>
									{#each domains as d (d.id)}<option value={d.id}>@{d.name}</option>{/each}
								</select>
							{:else}
								<span>@{domainName(formDomain)}</span>
							{/if}
						</div>
						<small id="new-local-hint">{local.includes('@') ? 'Enter only the part before the @. Choose the domain next to it.' : 'Letters, digits, periods, hyphens, plus signs, or underscores.'}</small>
					</div>
					{#if err}<p class="error" role="alert">{err}</p>{/if}
					<div class="row-btns">
						<button class="primary" disabled={busy}>{busy ? 'Saving…' : 'Create mailbox'}</button>
						<button type="button" onclick={closePanel}>Cancel</button>
					</div>
				</form>
			</section>
		{:else if selected && panelOpen}
			{#key selected.id}
				<section class="panel" aria-labelledby="panel-title">
					<div class="panel-head">
						<h2 id="panel-title" tabindex="-1">{selected.email}</h2>
						<button class="close" aria-label="Close details" title="Close (Esc)" disabled={busy} onclick={closePanel}><X size={18} aria-hidden="true" /></button>
					</div>
					{#if mode === 'detail'}
						<p>Domain {domainName(selected.domainId)}</p>
						<dl>
							<dt>Status</dt>
							<dd class="st {selected.active ? 'ok' : 'off'}">
								{selected.active ? 'Active' : 'Inactive. Sign-in and incoming mail are disabled.'}
							</dd>
							<dt>Usage</dt>
							<dd class="num">{bytes(selected.usage)}</dd>
							<dt>Alias</dt>
							<dd>
								{#if detail}{detail.aliases.length ? detail.aliases.map((a) => a.source).join(', ') : 'None'}
								{:else if detailFailed}<span class="hint">Unavailable</span>
								{:else}<span class="hint">Loading…</span>{/if}
							</dd>
						</dl>
						{#if err}<p class="error" role="alert">{err}</p>{/if}
						<div class="acts">
							<button onclick={() => open('password')}><ActionIcon name="key" label="Request recovery" caption="always" /></button>
							<button onclick={() => open('alias')}><ActionIcon name="mail" label="Add alias" caption="always" /></button>
							<button onclick={toggleActive} disabled={busy}>
								<ActionIcon name="power" label={selected.active ? 'Disable' : 'Re-enable'} caption="always" />
							</button>
							<button class="danger" onclick={() => open('delete')}><ActionIcon name="delete" label="Delete" caption="always" /></button>
						</div>
						<h3>Change history</h3>
						{#if !detail}
							<p class="hint">{detailFailed ? 'The change history could not be loaded.' : 'Loading change history…'}</p>
						{:else if detail.history.length}
							<ul>
								{#each detail.history as h (h.id)}
									<li>{actionText(h.action)} <span>{onDay(h.at)}, by {h.actor}</span></li>
								{/each}
							</ul>
						{:else}
							<p class="hint">Avion has no recorded changes yet.</p>
						{/if}
					{:else if mode === 'password'}
						<p>The server operator must verify the owner’s identity before sharing the recovery code.</p>
						<form onsubmit={requestRecovery}>
							{#if err}<p class="error" role="alert">{err}</p>{/if}
							<div class="row-btns">
								<button class="primary" disabled={busy}>{busy ? 'Saving…' : 'Request recovery'}</button>
								<button type="button" onclick={() => open('detail')}>Cancel</button>
							</div>
						</form>
					{:else if mode === 'alias'}
						<p>Messages sent to the alias will arrive in this mailbox.</p>
						<form onsubmit={addAlias}>
							<div class="field">
								<label for="alias-source">Alias address</label>
								<input id="alias-source" bind:value={aliasSource} placeholder="info@{domainName(selected.domainId)}" autocomplete="off" autocapitalize="off" spellcheck="false" required />
								<small>Use a domain managed here.</small>
							</div>
							{#if err}<p class="error" role="alert">{err}</p>{/if}
							<div class="row-btns">
								<button class="primary" disabled={busy}>{busy ? 'Saving…' : 'Add alias'}</button>
								<button type="button" onclick={() => open('detail')}>Cancel</button>
							</div>
						</form>
					{:else if mode === 'disable'}
						<p class="warn" role="alert"><strong>This is the mailbox you are signed in with.</strong> Disabling it stops its sign-in and incoming mail, including for you.</p>
						{#if err}<p class="error" role="alert">{err}</p>{/if}
						<div class="row-btns">
							<button class="danger confirm-danger" disabled={busy} onclick={() => setActive(false)}>{busy ? 'Saving…' : 'Disable my mailbox'}</button>
							<button type="button" onclick={() => open('detail')}>Cancel</button>
						</div>
					{:else}
						{#if ownMailbox}
							<p class="warn" role="alert"><strong>This is the mailbox you are signed in with.</strong> Deleting it ends your access to it and signs you out of webmail.</p>
						{/if}
						<p>
							Deleting the account stops mail delivery to this address.
							{#if !detail}
								Any aliases that forward to this mailbox are deleted too.
							{:else if detail.aliases.length}
								This also deletes all aliases that forward to this mailbox ({detail.aliases.length}).
							{/if}
							This cannot be undone.
						</p>
						<form onsubmit={remove}>
							<label class="check">
								<input type="checkbox" bind:checked={purge} />
								<span>Also delete the stored messages from the server ({bytes(selected.usage)}). Leave this unchecked to keep the messages on disk.</span>
							</label>
							<div class="field">
								<label for="delete-confirm">Type {selected.email} to confirm</label>
								<input id="delete-confirm" bind:value={confirmText} autocomplete="off" autocapitalize="off" spellcheck="false" />
							</div>
							{#if err}<p class="error" role="alert">{err}</p>{/if}
							<div class="row-btns">
								<button class="danger confirm-danger" disabled={busy || confirmText.trim() !== selected.email}>
									{busy ? 'Deleting…' : 'Delete mailbox'}
								</button>
								<button type="button" onclick={() => open('detail')}>Cancel</button>
							</div>
						</form>
					{/if}
				</section>
			{/key}
		{/if}
	{/if}
</main>

<style>
	.mailbox-list { display: grid; align-content: start; min-width: 0; }
	.status-row { grid-column: 1 / -1; display: grid; }
	.back-list { display: none; }
	@media (min-width: 961px) {
		.page.panel-open { grid-template-columns: minmax(0, 1fr) clamp(380px, 30vw, 440px); }
		.panel { min-width: 0; position: sticky; top: 12px; max-height: calc(100dvh - 24px); overflow: auto; overscroll-behavior: contain; }
	}
	.panel-head { display: flex; align-items: flex-start; gap: 8px; margin-bottom: 4px; }
	.panel-head h2 { flex: 1; min-width: 0; margin: 0; padding-top: 5px; }
	.close { display: grid; place-items: center; flex: none; width: 34px; height: 34px; padding: 0; margin: -2px -8px 0 0; background: transparent; border-color: transparent; color: var(--ink-2); }
	.close:enabled:hover { color: var(--ink); }
	@media (max-width: 960px) {
		.page.panel-open > :is(.mailbox-head, .status-row, .mailbox-filters, .mailbox-list) { display: none; }
		.panel-open .back-list { display: block; justify-self: start; }
		.panel-head .close { display: none; }
	}
	td { vertical-align: middle; }
	td.usage { width: 1%; white-space: nowrap; }
	.usage-cell { display: inline-flex; align-items: center; gap: 12px; }
	.usage-cell .num { min-width: 7ch; }
	.bar { display: block; width: 96px; height: 4px; border-radius: 2px; background: var(--line-soft); overflow: hidden; }
	.bar span { display: block; height: 100%; background: var(--blue); border-radius: inherit; }
	.sel .bar span { background: var(--accent); }
	.panel-open td.usage .bar { width: 56px; }
	@media (max-width: 600px) { .bar { display: none; } }
	#panel-title:focus { outline: none; }
	#panel-title:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
	.warn { margin: 0 0 12px; padding: 10px 12px; border: 1px solid var(--danger-line); border-radius: 8px; background: #fff8f6; }
</style>

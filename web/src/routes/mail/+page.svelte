<script lang="ts">
	import {
		Archive, Check, Ellipsis, FilePenLine, FolderInput, Folder as FolderIcon, FolderPlus, Inbox, Mail, MailOpen,
		OctagonAlert, Paperclip, Reply, Send, ShieldAlert, ShieldCheck, SquarePen, Trash2, X
	} from '@lucide/svelte';
	import ActionIcon from '#lib/components/ActionIcon.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import Brand from '#lib/components/Brand.svelte';
	import { mailUI, setFolded } from '#lib/mailui.svelte.ts';
	import { onMount, untrack } from 'svelte';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { get, post, put, del, errText } from '#lib/api.ts';
	import { app, notify } from '#lib/session.svelte.ts';
	import { mailDate } from '#lib/format.ts';
	import { blank, dropBackup, edit, folderName, forward, htmlURL, readBackup, refQuery, reply, who, type Backup } from '#lib/mail.ts';
	import type { Contact, Draft, Folder, MailPrefs, Message, MessagePage, MsgRef, Summary } from '#lib/types.ts';
	import Reader from '#lib/components/mail/Reader.svelte';
	import Compose from '#lib/components/mail/Compose.svelte';

	const folderIcons = {
		inbox: Inbox, drafts: FilePenLine, sent: Send, junk: OctagonAlert,
		trash: Trash2, archive: Archive, '': FolderIcon
	} satisfies Record<Folder['role'], typeof Inbox>;

	let folders = $state<Folder[]>([]);
	let foldersReady = $state(false);
	let list = $state<MessagePage | null>(null);
	let prefs = $state<MailPrefs>({ name: '', signature: '', remoteImages: false });
	let contacts = $state<Contact[]>([]);
	let loadErr = $state('');
	let listErr = $state('');
	let busy = $state(false);
	let starring = $state(false);
	let openMessage = $state<Message | null>(null);

	let picked = $state<number[]>([]); // ticked rows
	let composing = $state<Draft | null>(null);
	let composeKey = $state(0);
	let composeDirty = $state(false);
	let composeSending = $state(false);
	let composeRestored = $state(false);
	// A letter kept in this browser when the session ended while it was being written.
	let backup = $state<Backup | null>(null);

	let folderForm = $state<'' | 'new' | 'rename' | 'delete' | 'empty'>('');
	let folderInput = $state('');
	let folderErr = $state('');

	// The place in the mailbox lives in the address, so Back and reload work.
	const params = $derived(page.url.searchParams);
	const folder = $derived(params.get('f') || 'INBOX');
	const filter = $derived(params.get('filter') ?? '');
	const query = $derived(params.get('q') ?? '');
	const openUID = $derived(Number(params.get('m')) || 0);
	const openRef = $derived<MsgRef | null>(openUID ? { folder, uid: openUID } : null);

	const current = $derived(folders.find((f) => f.name === folder));
	const role = $derived(current?.role ?? '');
	const junk = $derived(folders.find((f) => f.role === 'junk'));
	const targets = $derived(folders.filter((f) => f.name !== folder && f.role !== 'drafts'));
	const messages = $derived(list?.messages ?? []);
	// The list grows a page at a time as it is scrolled; shown is how many pages it holds.
	let shown = $state(1);
	let more = $state(false);
	const hasMore = $derived(!!list && shown * list.pageSize < list.total);
	const allPicked = $derived(messages.length > 0 && picked.length === messages.length);
	// In Sent and Drafts the interesting party is who the letter goes to.
	const outgoing = $derived(role === 'sent' || role === 'drafts');
	// Until the folders are known a draft cannot be told from a letter to read.
	const reading = $derived(openRef && foldersReady && role !== 'drafts');
	const me = $derived(app.session?.mailbox?.email ?? '');

	function go(next: { f?: string; q?: string; filter?: string; m?: number }, replace = false) {
		const f = next.f ?? folder;
		const sp = new URLSearchParams();
		if (f !== 'INBOX') sp.set('f', f);
		const view = next.filter ?? (next.f === undefined ? filter : '');
		if (view) sp.set('filter', view);
		const q = next.q ?? (next.f === undefined ? query : '');
		if (q) sp.set('q', q);
		if (next.m) sp.set('m', String(next.m));
		const qs = sp.toString();
		return goto('/mail' + (qs ? '?' + qs : ''), { reset: false, replace });
	}

	let folderSeq = 0;
	async function loadFolders() {
		const seq = ++folderSeq;
		const result = await get<{ folders: Folder[] }>('/mail/folders');
		if (seq === folderSeq) {
			folders = result.folders;
			foldersReady = true;
		}
	}

	const BULK_MAX = 1000; // the server's limit for one bulk request
	let listSeq = 0;
	let listing = false; // a whole-list read is on its way; loadMore waits for it
	function fetchPage(n: number) {
		const sp = new URLSearchParams({ folder, page: String(n) });
		if (query) sp.set('q', query);
		if (filter) sp.set('filter', filter);
		return get<MessagePage>('/mail/messages?' + sp);
	}

	// Pages fetched one after another can overlap when mail arrives in between.
	function append(into: Summary[], from: Summary[]) {
		const have = new Set(into.map((m) => m.uid));
		for (const m of from) if (!have.has(m.uid)) into.push(m);
		return into;
	}

	async function loadList(quiet = false) {
		const seq = ++listSeq;
		if (!quiet) {
			list = null;
			shown = 1;
		}
		listErr = '';
		listing = true;
		try {
			const outs = await Promise.all(Array.from({ length: shown }, (_, i) => fetchPage(i + 1)));
			if (seq !== listSeq) return; // a newer request is on its way
			const out = { ...outs[outs.length - 1], messages: outs.reduce<Summary[]>((all, o) => append(all, o.messages), []) };
			// With the Unread filter the open message is read now, and would drop out of
			// the list under the reader: it stays where it was until another is opened.
			if (filter === 'unread' && openUID && list && !out.messages.some((m) => m.uid === openUID)) {
				const at = list.messages.findIndex((m) => m.uid === openUID);
				if (at >= 0) out.messages.splice(Math.min(at, out.messages.length), 0, { ...list.messages[at], seen: true });
			}
			list = out;
			const selected = out.messages.find((item) => item.uid === openUID);
			if (selected && openMessage?.uid === selected.uid) openMessage.flagged = selected.flagged;
			picked = picked.filter((uid) => out.messages.some((x) => x.uid === uid));
		} catch (e) {
			if (seq === listSeq) listErr = errText(e);
		} finally {
			if (seq === listSeq) listing = false;
		}
	}

	async function loadMore() {
		// While the list is read again, a page added now would be overwritten by that
		// read while still counted in shown; the observer asks again once it lands.
		if (!list || more || listing || !hasMore || listErr) return;
		const seq = listSeq;
		const next = shown + 1;
		more = true;
		try {
			const out = await fetchPage(next);
			if (seq !== listSeq || !list) return; // the list was read again meanwhile
			append(list.messages, out.messages);
			list.total = out.total;
			shown = next;
		} catch (e) {
			if (seq === listSeq) notify('fail', errText(e));
		} finally {
			more = false;
		}
	}

	// The next page is fetched when the end of the list scrolls into view. The observer
	// is made again after each page, so a list still too short to scroll keeps growing.
	let sentinel = $state<HTMLElement>();
	$effect(() => {
		const el = sentinel;
		void [list, messages.length];
		if (!el) return;
		const io = new IntersectionObserver((seen) => {
			if (seen.some((x) => x.isIntersecting)) loadMore();
		}, { rootMargin: '240px' });
		io.observe(el);
		return () => io.disconnect();
	});

	// refresh re-reads what is on screen after something changed.
	async function refresh() {
		await Promise.all([loadList(true), loadFolders().catch(() => {})]);
	}

	$effect(() => {
		void [folder, query, filter];
		// Only these start a fresh list; what loadList reads on its way (how many pages
		// are shown, the list itself) must not.
		untrack(() => {
			picked = [];
			folderForm = '';
			loadList();
		});
	});

	// A draft is not read, it is written on: opening one opens the form.
	$effect(() => {
		if (openRef && role === 'drafts' && !composing) openDraft(openRef);
	});

	async function openDraft(ref: MsgRef) {
		try {
			const { message } = await get<{ message: Message }>(`/mail/message?${refQuery(ref)}`);
			let html = '';
			if (message.hasHtml) {
				const res = await fetch(htmlURL(ref, false), { credentials: 'same-origin' });
				if (res.ok) html = new DOMParser().parseFromString(await res.text(), 'text/html').body.innerHTML;
			}
			write(edit(message, ref, html));
		} catch (e) {
			notify('fail', errText(e));
		}
		go({}, true); // the form holds the draft now; drop it from the address
	}

	// The page stays usable while writing, so a second letter could replace the first.
	// Returns whether the new letter replaced the old one.
	function write(d: Draft, restored = false): boolean {
		if (composing && composeSending) {
			notify('fail', 'Wait until the message being sent has gone.');
			return false;
		}
		if (composing && composeDirty && !confirm('Discard the message you are writing and start this one instead?')) return false;
		composing = d;
		composeDirty = false;
		composeSending = false;
		composeRestored = restored;
		composeKey++;
		return true;
	}

	function restoreBackup() {
		if (!backup) return;
		const { savedAt: _, ...d } = backup;
		if (!write(d, true)) return;
		dropBackup(me);
		backup = null;
	}

	function discardBackup() {
		dropBackup(me);
		backup = null;
	}

	function onwrite(kind: 'reply' | 'all' | 'forward', msg: Message) {
		if (!openRef) return;
		write(kind === 'forward' ? forward(msg, openRef, prefs) : reply(msg, openRef, me, prefs, kind === 'all'));
	}

	async function composeDone(sent: boolean, from: Draft) {
		if (from !== composing) return; // a form that was already replaced
		composing = null;
		composeSending = false;
		composeDirty = false;
		await refresh();
		if (sent) contacts = (await get<{ contacts: Contact[] }>('/mail/contacts').catch(() => ({ contacts }))).contacts;
	}

	// ---- actions on ticked rows ----

	async function bulk(path: string, body: object, done: string) {
		if (!picked.length) return;
		busy = true;
		// Fixed before the first request: the reader may switch folders while a long
		// selection is still going out, and every part must reach the folder it came from.
		const from = folder;
		const uids = [...picked];
		let sent = 0;
		// Once another folder is open, its list and selection are not this action's to touch.
		const here = () => folder === from;
		try {
			// The server takes at most BULK_MAX messages a request; a long selection
			// goes in parts.
			for (; sent < uids.length; sent += BULK_MAX) {
				await post('/mail/messages/' + path, { folder: from, uids: uids.slice(sent, sent + BULK_MAX), ...body });
			}
			if (done) notify('ok', done);
			if (!here()) {
				await loadFolders().catch(() => {});
				return;
			}
			// Replaced, not pushed: Back must not reopen a message that left the list.
			if (path !== 'flags' && openUID && picked.includes(openUID)) await go({}, true);
			if (path !== 'flags') picked = [];
			await refresh();
		} catch (e) {
			if (sent > 0) {
				notify('fail', `${sent} of ${uids.length} messages done. ${errText(e)}`);
				if (!here()) {
					await loadFolders().catch(() => {});
					return;
				}
				// Part of the selection was handled: show what is true now and keep only
				// the messages that were not reached ticked.
				const left = new Set(uids.slice(sent));
				picked = picked.filter((uid) => left.has(uid));
				await refresh();
			} else notify('fail', errText(e));
		} finally {
			busy = false;
		}
	}

	async function star(msg: Summary) {
		if (starring) return;
		const targetFolder = folder;
		const uid = msg.uid;
		const flagged = !msg.flagged;
		starring = true;
		try {
			await post('/mail/messages/flags', { folder: targetFolder, uids: [uid], flag: 'flagged', on: flagged });
			if (folder !== targetFolder) return;
			const row = messages.find((item) => item.uid === uid);
			if (row) row.flagged = flagged;
			if (openUID === uid && openMessage?.uid === uid) openMessage.flagged = flagged;
			await loadList(true);
		} catch (e) {
			notify('fail', errText(e));
		} finally {
			starring = false;
		}
	}

	function tick(uid: number, on: boolean) {
		picked = on ? (picked.includes(uid) ? picked : [...picked, uid]) : picked.filter((x) => x !== uid);
	}

	const narrow = () => matchMedia('(max-width: 960px)').matches;

	// On a phone, once something is selected a tap selects too, as in other mail apps.
	function openRow(uid: number) {
		if (picked.length && narrow()) tick(uid, !picked.includes(uid));
		else go({ m: uid });
	}

	// A long press on a row selects it on a touch screen; the tap that ends it does not open it.
	function longpress(node: HTMLElement, run: () => void) {
		let timer: ReturnType<typeof setTimeout> | undefined;
		let x = 0, y = 0, fired = false;
		const stop = () => clearTimeout(timer);
		const down = (e: PointerEvent) => {
			if (e.pointerType === 'mouse') return;
			fired = false;
			x = e.clientX; y = e.clientY;
			stop();
			timer = setTimeout(() => { fired = true; navigator.vibrate?.(15); run(); }, 480);
		};
		const move = (e: PointerEvent) => { if (Math.hypot(e.clientX - x, e.clientY - y) > 10) stop(); };
		const click = (e: MouseEvent) => {
			if (!fired) return;
			fired = false;
			e.preventDefault();
			e.stopImmediatePropagation();
		};
		const menu = (e: Event) => { if (fired) e.preventDefault(); };
		node.addEventListener('pointerdown', down);
		node.addEventListener('pointermove', move);
		node.addEventListener('pointerup', stop);
		node.addEventListener('pointercancel', stop);
		node.addEventListener('click', click, true);
		node.addEventListener('contextmenu', menu);
		return {
			destroy() {
				stop();
				node.removeEventListener('pointerdown', down);
				node.removeEventListener('pointermove', move);
				node.removeEventListener('pointerup', stop);
				node.removeEventListener('pointercancel', stop);
				node.removeEventListener('click', click, true);
				node.removeEventListener('contextmenu', menu);
			}
		};
	}

	function compose() {
		mailUI.drawer = false;
		write(blank(prefs));
	}

	// ---- folder drawer (phone) ----

	let drawer = $state<HTMLElement>();
	$effect(() => {
		if (!mailUI.drawer) return;
		queueMicrotask(() => drawer?.querySelector<HTMLElement>('a[aria-current], a')?.focus());
	});

	function closeDrawer() {
		mailUI.drawer = false;
		document.querySelector<HTMLElement>('.folders-toggle')?.focus();
	}

	const folderActions = $derived(
		(role === 'trash' || role === 'junk') && current?.total
			? [{ label: 'Empty folder', danger: true, run: () => folderAsk('empty') }]
			: current && role === ''
				? [
						{ label: 'Rename folder', run: () => folderAsk('rename') },
						{ label: 'Delete folder', danger: true, run: () => folderAsk('delete') }
					]
				: []
	);

	// ---- folders ----

	function folderAsk(kind: typeof folderForm) {
		folderForm = kind;
		if (kind === 'new' && mailUI.folded && !narrow()) setFolded(false);
		if (kind === 'new') queueMicrotask(() => document.getElementById('folder-new')?.focus());
		folderInput = kind === 'rename' ? folder : '';
		folderErr = '';
	}

	async function folderSubmit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		folderErr = '';
		const name = folderInput.trim();
		try {
			if (folderForm === 'new') {
				await post('/mail/folders', { name });
				notify('ok', `Folder ${name} created.`);
				await loadFolders();
			} else if (folderForm === 'rename') {
				await put('/mail/folders', { name: folder, to: name });
				notify('ok', `Folder renamed to ${name}.`);
				await loadFolders();
				await go({ f: name }, true);
			} else if (folderForm === 'delete') {
				await del('/mail/folders?name=' + encodeURIComponent(folder));
				notify('ok', `Folder ${folder} deleted.`);
				await loadFolders();
				await go({ f: 'INBOX' }, true);
			} else if (folderForm === 'empty') {
				await post('/mail/folders/empty', { name: folder });
				notify('ok', `${current ? folderName(current) : folder} emptied.`);
				await go({}, true);
				await refresh();
			}
			folderForm = '';
		} catch (e) {
			folderErr = errText(e);
		} finally {
			busy = false;
		}
	}

	function readerChanged(gone: boolean) {
		if (gone) go({}, true);
		refresh();
	}

	onMount(() => {
		(async () => {
			try {
				// Only the folders are needed to open the mailbox: without prefs the defaults
				// do, without contacts there are no suggestions.
				const [, p, c] = await Promise.all([
					loadFolders(),
					get<{ prefs: MailPrefs }>('/mail/prefs').catch(() => ({ prefs })),
					get<{ contacts: Contact[] }>('/mail/contacts').catch(() => ({ contacts }))
				]);
				prefs = p.prefs;
				contacts = c.contacts;
				backup = readBackup(me);
				// The address book links here to start a letter.
				const to = params.get('to');
				if (to) {
					write(blank(prefs, to));
					go({}, true);
				}
			} catch (e) {
				loadErr = errText(e);
			}
		})();
		// New mail shows up without a reload.
		const timer = setInterval(async () => {
			if (document.hidden || busy) return;
			const before = current?.total;
			try {
				await loadFolders();
				if (current?.total !== before) loadList(true);
			} catch {
				// the next round tries again
			}
		}, 60000);
		return () => clearInterval(timer);
	});
</script>

<svelte:head>
	<title>{current?.unseen ? `(${current.unseen}) ` : ''}{current ? folderName(current) : 'Mail'} · Avion</title>
</svelte:head>

<main class="mail" class:reading={!!reading} class:picking={picked.length > 0}>
	{#if loadErr}
		<div class="empty wide" role="alert">
			<strong>Could not open mailbox</strong>
			{loadErr} <button class="link" onclick={() => location.reload()}>Try again</button>
		</div>
	{:else}
		{#if mailUI.drawer}<button class="scrim" tabindex="-1" aria-label="Close folders" onclick={closeDrawer}></button>{/if}
		<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
		<nav class="folders" id="mail-folders" aria-label="Folders" class:open={mailUI.drawer} bind:this={drawer}
			onkeydown={(e) => { if (e.key === 'Escape' && mailUI.drawer) { e.preventDefault(); closeDrawer(); } }}>
			<div class="drawer-head"><Brand workspace="Webmail" /></div>
			<button class="primary compose" onclick={compose} title={mailUI.folded ? 'Compose' : undefined}>
				<SquarePen size={18} strokeWidth={1.75} aria-hidden="true" />
				<span class="label">Compose</span>
			</button>
			<ul>
				{#each folders as f (f.name)}
					{@const Icon = folderIcons[f.role]}
					{@const count = f.role === 'drafts' ? f.total : f.unseen}
					<li>
						<a
							href={f.name === 'INBOX' ? '/mail' : '/mail?f=' + encodeURIComponent(f.name)}
							aria-current={f.name === folder ? 'page' : undefined}
							title={mailUI.folded ? folderName(f) + (count ? ` (${count})` : '') : undefined}
						>
							<Icon size={18} strokeWidth={1.75} aria-hidden="true" />
							<span class="label">{folderName(f)}</span>
							{#if count}
								<span class="num count">{count}</span>
							{/if}
						</a>
					</li>
				{/each}
			</ul>
			{#if folderForm === 'new'}
				<form onsubmit={folderSubmit}>
					<div class="field">
						<label for="folder-new">New folder name</label>
						<input id="folder-new" bind:value={folderInput} maxlength="60" required />
					</div>
					{#if folderErr}<p class="error" role="alert">{folderErr}</p>{/if}
					<div class="row-btns">
						<button disabled={busy}>Create</button>
						<button type="button" onclick={() => (folderForm = '')}>Cancel</button>
					</div>
				</form>
			{:else}
				<button class="add-folder" onclick={() => folderAsk('new')} title={mailUI.folded ? 'New folder' : undefined}>
					<FolderPlus size={18} strokeWidth={1.75} aria-hidden="true" />
					<span class="label">New folder</span>
				</button>
			{/if}
		</nav>

		<section class="list" aria-label="Message list">
			<div class="list-controls">
				{#if backup}
					<div class="restore" role="status">
						<p>
							<strong>You have an unsent message</strong>
							“{backup.subject || '(no subject)'}” was kept in this browser when your session ended.
						</p>
						<div class="row-btns">
							<button class="primary" onclick={restoreBackup}>Open it</button>
							<button onclick={discardBackup}>Discard</button>
						</div>
					</div>
				{/if}
				{#if picked.length}
					<div class="tools" role="toolbar" aria-label="Selected messages">
						<button class="icon" onclick={() => (picked = [])} aria-label="Clear selection" title="Clear selection"><X size={18} /></button>
						<span class="num picked-count" role="status">{picked.length} selected</span>
						{#if !allPicked}
							<button class="link" onclick={() => (picked = messages.map((x) => x.uid))}>Select all {messages.length}</button>
						{/if}
						<span class="sp"></span>
						<button class="icon" onclick={() => bulk('flags', { flag: 'seen', on: true }, '')} disabled={busy} aria-label="Mark as read" title="Mark as read"><MailOpen size={18} /></button>
						<button class="icon" onclick={() => bulk('flags', { flag: 'seen', on: false }, '')} disabled={busy} aria-label="Mark as unread" title="Mark as unread"><Mail size={18} /></button>
						{#if role === 'junk'}
							<button class="icon" onclick={() => bulk('move', { to: 'INBOX' }, 'Moved to Inbox.')} disabled={busy} aria-label="Not spam" title="Not spam"><ShieldCheck size={18} /></button>
						{:else if junk && !outgoing}
							<button class="icon" onclick={() => junk && bulk('move', { to: junk.name }, 'Moved to Spam.')} disabled={busy} aria-label="Spam" title="Spam"><ShieldAlert size={18} /></button>
						{/if}
						<Menu class="icon-menu" label="Move to" align="end" disabled={busy}
							items={targets.map((f) => ({ label: folderName(f), run: () => bulk('move', { to: f.name }, `Moved to ${folderName(f)}.`) }))}>
							{#snippet trigger()}<FolderInput size={18} aria-hidden="true" />{/snippet}
						</Menu>
						<button class="icon danger" onclick={() => bulk('delete', {}, role === 'trash' ? 'Permanently deleted.' : 'Moved to Trash.')}
							disabled={busy} aria-label={role === 'trash' ? 'Delete permanently' : 'Delete'} title={role === 'trash' ? 'Delete permanently' : 'Delete'}><Trash2 size={18} /></button>
					</div>
				{/if}
				<div class="list-head">
					<h1>{current ? folderName(current) : folder}</h1>
					{#if list}<span class="num total">{list.total} {list.total === 1 ? 'message' : 'messages'}</span>{/if}
					<span class="sp"></span>
					{#if folderActions.length}
						<Menu class="icon-menu" label="Folder actions" align="end" items={folderActions}>
							{#snippet trigger()}<Ellipsis size={18} aria-hidden="true" />{/snippet}
						</Menu>
					{/if}
				</div>
				<div class="filters" role="group" aria-label="Show">
					{#each [['', 'All'], ['unread', 'Unread'], ['starred', 'Starred']] as [value, label] (value)}
						<button aria-pressed={filter === value} onclick={() => go({ filter: value })}>{label}</button>
					{/each}
				</div>

				{#if folderForm === 'rename'}
					<form class="inline" onsubmit={folderSubmit}>
						<div class="field">
							<label for="folder-rename">New name for folder {folder}</label>
							<input id="folder-rename" bind:value={folderInput} maxlength="60" required />
						</div>
						{#if folderErr}<p class="error" role="alert">{folderErr}</p>{/if}
						<div class="row-btns">
							<button disabled={busy}>Rename</button>
							<button type="button" onclick={() => (folderForm = '')}>Cancel</button>
						</div>
					</form>
				{:else if folderForm === 'delete' || folderForm === 'empty'}
					<form class="inline" onsubmit={folderSubmit}>
						<p>
							{#if folderForm === 'delete'}
								Delete <strong>{folder}</strong> and all its messages ({current?.total ?? 0})? This cannot be undone.
							{:else}
								Permanently delete all messages in {current ? folderName(current) : folder} ({current?.total ?? 0})? This cannot be undone.
							{/if}
						</p>
						{#if folderErr}<p class="error" role="alert">{folderErr}</p>{/if}
						<div class="row-btns">
							<button class="danger" disabled={busy}>{folderForm === 'delete' ? 'Yes, delete folder' : 'Yes, empty folder'}</button>
							<button type="button" onclick={() => (folderForm = '')}>Cancel</button>
						</div>
					</form>
				{/if}
			</div>

			{#if listErr}
				<div class="state" role="alert">
					<strong>Could not load messages</strong>
					{listErr} <button class="link" onclick={() => loadList()}>Try again</button>
				</div>
			{:else if !list}
				<p class="state">Loading messages…</p>
			{:else if !messages.length}
				<p class="state">
					{#if query}
						<strong>No messages match “{query}”</strong>
						<button class="link" onclick={() => go({ q: '' })}>Clear search</button>
					{:else if filter}
						<strong>No {filter} messages in this folder</strong>
						<button class="link" onclick={() => go({ filter: '' })}>Show all messages</button>
					{:else}
						<strong>This folder is empty</strong>
						{role === 'inbox' ? 'Incoming messages will appear here.' : 'This folder has no messages yet.'}
					{/if}
				</p>
			{:else}
				<ul class="rows">
					{#each messages as msg (msg.uid)}
						{@const correspondent = who(outgoing ? msg.to : msg.from)}
						{@const on = picked.includes(msg.uid)}
						<li class:unread={!msg.seen} class:sel={msg.uid === openUID} class:on>
							<button class="pick" role="checkbox" aria-checked={on}
								aria-label="Select message: {msg.subject || 'no subject'}" onclick={() => tick(msg.uid, !on)}>
								<span class="avatar" aria-hidden="true">{correspondent.slice(0, 1).toUpperCase()}</span>
								<span class="tick" aria-hidden="true"><Check size={16} strokeWidth={2.5} /></span>
							</button>
							<button class="row" onclick={() => openRow(msg.uid)} use:longpress={() => tick(msg.uid, true)}
								aria-current={msg.uid === openUID ? 'true' : undefined}>
								<span class="from">{outgoing ? 'To: ' : ''}{correspondent}</span>
								<span class="num date">{mailDate(msg.date)}</span>
								<span class="subject">
									{#if !msg.seen}<span class="mark" title="Unread"></span><span class="sr">Unread:</span>{/if}
									{msg.subject || '(no subject)'}
								</span>
								{#if msg.answered || msg.hasAttachment}
									<span class="notes">
										{#if msg.answered}<Reply size={14} aria-hidden="true" /><span class="sr">Replied</span>{/if}
										{#if msg.hasAttachment}<Paperclip size={14} aria-hidden="true" /><span class="sr">Has attachments</span>{/if}
									</span>
								{/if}
							</button>
							<button
								class="star"
								class:on={msg.flagged}
								disabled={starring}
								aria-pressed={msg.flagged}
								aria-label="Star message: {msg.subject || 'no subject'}"
								onclick={() => star(msg)}><ActionIcon name="star" filled={msg.flagged} /></button
							>
						</li>
					{/each}
				</ul>
				{#if hasMore}
					<div class="more" bind:this={sentinel}>
						<button onclick={loadMore} disabled={more}>{more ? 'Loading…' : 'Load more messages'}</button>
					</div>
				{:else if list.total > list.pageSize}
					<p class="end num">All {list.total} messages shown</p>
				{/if}
			{/if}
		</section>

		{#if reading && openRef}
			<div class="reader-pane">
				<Reader at={openRef} bind:msg={openMessage} {starring} onstar={star} {folders} {prefs} {onwrite} onchanged={readerChanged} onback={() => go({}, true)} />
			</div>
		{:else}
			<div class="reader-placeholder">
				<MailOpen size={36} strokeWidth={1.4} aria-hidden="true" />
				<p>Select a message to read</p>
			</div>
		{/if}
		{#if !reading}
			<button class="primary fab" onclick={compose} aria-label="Compose"><SquarePen size={22} aria-hidden="true" /></button>
		{/if}
		{#if composing}
			{#key composeKey}
				<Compose start={composing} restored={composeRestored} bind:dirty={composeDirty} bind:sending={composeSending} {contacts} onclose={composeDone} onsaved={refresh} />
			{/key}
		{/if}
	{/if}
</main>

<style>
	.mail {
		display: grid;
		grid-template-columns: var(--folder-width) minmax(300px, .8fr) minmax(0, 1.25fr);
		width: 100%;
		height: 100%;
		min-height: 0;
	}

	.wide { grid-column: 1 / -1; }
	.sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
	.sp { flex: 1; }

	/* ---- folders ---- */

	.folders {
		align-content: start;
		overflow: auto;
		padding: 10px 12px;
		display: grid;
		gap: 12px;
	}
	.folders ul { margin: 0; padding: 0 0 12px; list-style: none; border-bottom: 1px solid var(--line); }
	.folders li + li { margin-top: 2px; }
	.folders a {
		position: relative;
		border-radius: 8px;
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 9px 12px;
		min-height: 40px;
		color: var(--ink);
		text-decoration: none;
		overflow-wrap: anywhere;
	}
	.folders a:hover { background: var(--rail); }
	.folders a[aria-current] { background: var(--selected); color: var(--accent); font-weight: 650; }
	.count { margin-left: auto; flex-shrink: 0; white-space: nowrap; min-width: 22px; padding: 1px 6px; text-align: center; border-radius: 10px; color: var(--accent); font-weight: 700; font-size: 12px; }
	.folders :global(svg) { flex: none; }
	.folders > button { display: flex; align-items: center; gap: 12px; min-height: 42px; }
	.folders .compose { justify-self: start; padding: 12px 22px 12px 18px; border-radius: 16px; margin-bottom: 4px; box-shadow: 0 1px 2px rgb(31 48 41 / 18%); }
	.add-folder { background: transparent; border-color: transparent; padding-inline: 12px; color: var(--ink-2); font-weight: 500; }
	.add-folder:hover { background: var(--rail); }
	.drawer-head { display: none; }
	.scrim { display: none; }

	/* ---- list ---- */

	.list { background: var(--surface); min-width: 0; }
	.list-controls { background: var(--surface); }
	.list-head { display: flex; align-items: baseline; gap: 10px; padding: 14px 14px 6px; }
	.list-head h1 { font-size: 18px; overflow-wrap: anywhere; min-width: 0; }
	.total { color: var(--ink-2); font-size: 12px; white-space: nowrap; }
	.list-head :global(.icon-menu) { align-self: center; }
	:global(.icon-menu > .trigger), .icon {
		display: grid; place-items: center; width: 36px; height: 36px; min-height: 36px; padding: 0;
		border: 0; border-radius: 50%; background: transparent; color: var(--ink-2);
	}
	:global(.icon-menu > .trigger:hover), .icon:enabled:hover { background: var(--rail); color: var(--ink); }
	.icon.danger { color: var(--red); }

	.filters { display: flex; gap: 6px; padding: 4px 14px 10px; border-bottom: 1px solid var(--line-soft); }
	.filters button { min-height: 30px; padding: 3px 12px; border-radius: 16px; font-size: 13px; font-weight: 550; color: var(--ink-2); background: var(--surface); }
	.filters button[aria-pressed="true"] { color: var(--accent); background: var(--selected); border-color: var(--selected); }

	.tools {
		display: flex; align-items: center; gap: 4px;
		padding: 6px 10px; min-height: 52px;
		background: var(--selected); border-bottom: 1px solid var(--line);
		font-size: 13px;
	}
	.picked-count { font-weight: 650; color: var(--ink); margin: 0 8px 0 2px; }
	.tools .link { font-size: 13px; }

	.inline { padding: 12px 14px; border-bottom: 1px solid var(--line-soft); gap: 10px; }
	.inline p { margin: 0; font-size: 14px; }

	.restore { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; margin: 10px 12px 0; padding: 10px 12px; border: 1px solid var(--line); border-radius: 8px; background: var(--ground); font-size: 14px; }
	.restore p { margin: 0; flex: 1 1 240px; }
	.restore strong { display: block; }

	.rows { margin: 0; padding: 0; list-style: none; }
	.rows li {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		padding: 0 4px 0 8px;
		border-bottom: 1px solid var(--line-soft);
	}
	.rows li:hover { background: var(--ground); }
	.rows li.sel { background: var(--selected); }
	.rows li.on { background: var(--selected); }

	/* The avatar is the row's checkbox: a tap or click on it selects the message. */
	.pick { position: relative; display: grid; place-items: center; width: 44px; height: 44px; min-height: 0; padding: 0; border: 0; border-radius: 50%; background: transparent; }
	.pick:enabled:hover { background: transparent; }
	.avatar, .tick { grid-area: 1 / 1; width: 34px; height: 34px; border-radius: 50%; display: grid; place-items: center; }
	.avatar { font-size: 13px; font-weight: 650; color: var(--accent); background: var(--rail); }
	.tick { color: #fff; background: var(--accent); opacity: 0; transform: scale(.7); transition: opacity .12s ease-out, transform .12s ease-out; }
	.on .tick { opacity: 1; transform: none; }
	.on .avatar { visibility: hidden; }
	@media (hover: hover) {
		.pick:hover .avatar { visibility: hidden; }
		.pick:hover .tick { opacity: 1; transform: none; background: var(--surface); color: var(--off); box-shadow: inset 0 0 0 1.5px var(--off); }
		.on .pick:hover .tick { background: var(--accent); color: #fff; box-shadow: none; }
	}

	.row {
		font-weight: 400;
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		grid-template-areas: "sender date" "subject notes";
		align-items: center;
		gap: 3px 10px;
		min-height: 68px;
		padding: 10px 2px 10px 6px;
		border: 0;
		border-radius: 0;
		background: transparent;
		text-align: left;
		min-width: 0;
		-webkit-touch-callout: none;
		user-select: none;
	}
	.row:enabled:hover { background: transparent; }
	.from, .subject { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
	.from { grid-area: sender; font-size: 14px; }
	.subject { grid-area: subject; color: var(--ink-2); font-size: 13px; }
	.date { grid-area: date; font-size: 12px; color: var(--ink-2); white-space: nowrap; }
	.unread .from, .unread .subject { font-weight: 650; color: var(--ink); }
	.unread .date { color: var(--accent); font-weight: 650; }
	.mark { display: inline-block; width: 7px; height: 7px; margin: 0 4px 1px 0; border-radius: 50%; background: var(--accent); }
	.notes { grid-area: notes; display: flex; gap: 4px; justify-self: end; color: var(--ink-2); }
	.star { margin: 0; padding: 8px; border: 0; background: none; font-size: 17px; line-height: 1.2; color: var(--off); }
	.star.on { color: var(--accent); }

	.more { display: grid; place-items: center; padding: 14px; }
	.more button { font-size: 13px; }
	.end { margin: 0; padding: 16px; text-align: center; color: var(--ink-2); font-size: 12px; }

	.state { margin: 0; padding: 28px 16px; color: var(--ink-2); }
	.state strong { display: block; color: var(--ink); margin-bottom: 4px; }

	.reader-placeholder { display: grid; align-content: center; justify-items: center; color: var(--ink-2); background: var(--surface); border-left: 1px solid var(--line-soft); }
	.reader-placeholder p { margin: 12px 0; }
	.reader-pane { min-width: 0; background: var(--surface); overflow: auto; border-left: 1px solid var(--line-soft); }
	.fab { display: none; }

	@media (min-width: 961px) {
		.list-controls { position: sticky; top: 0; z-index: 1; }
		.list { overflow: auto; border-radius: 14px 0 0 0; }
		.reader-pane :global(.reader) { border: 0; border-radius: 0; }

		/* Folded, the sidebar is a rail of folder icons; the names show as tooltips. */
		:global(.folded) .folders { padding: 10px 10px; justify-items: center; }
		:global(.folded) .folders .label { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
		:global(.folded) .folders .compose { justify-self: center; padding: 0; width: 48px; height: 48px; justify-content: center; }
		:global(.folded) .folders ul { width: 100%; }
		:global(.folded) .folders a { justify-content: center; padding: 10px 0; }
		:global(.folded) .count { position: absolute; top: 2px; right: 0; min-width: 18px; padding: 0 4px; font-size: 10px; line-height: 16px; color: #fff; background: var(--accent); }
		:global(.folded) .add-folder { justify-content: center; padding: 0; width: 40px; }
	}

	/* One thing at a time on a narrow screen: the list, or what was opened from it. */
	@media (max-width: 960px) {
		.mail { grid-template-columns: minmax(0, 1fr); height: auto; }

		.folders {
			position: fixed; z-index: 50; inset: 0 auto 0 0;
			width: min(300px, 84vw);
			padding: 12px 12px 20px;
			background: var(--ground);
			box-shadow: 0 0 40px rgb(31 48 41 / 22%);
			transform: translateX(-102%);
			visibility: hidden;
			transition: transform .2s ease-out, visibility 0s .2s;
		}
		.folders.open { transform: none; visibility: visible; transition: transform .22s ease-out; }
		.drawer-head { display: block; padding: 4px 6px 8px; }
		.drawer-head :global(.name) { font-size: 30px; }
		.folders .compose { display: none; }
		.scrim { display: block; position: fixed; z-index: 49; inset: 0; border: 0; border-radius: 0; background: rgb(20 32 26 / 38%); }

		.list-head { padding: 12px 14px 4px; }
		.list-head h1 { font-size: 22px; }
		.subject {
			white-space: normal;
			overflow-wrap: anywhere;
			display: -webkit-box;
			-webkit-line-clamp: 2;
			line-clamp: 2;
			-webkit-box-orient: vertical;
		}
		/* While messages are selected, their actions take the header's place. */
		.tools { position: fixed; z-index: 25; inset: 0 0 auto; min-height: 60px; padding: 8px 8px; box-shadow: 0 1px 0 var(--line); }
		.tools .link { display: none; }

		.fab {
			display: grid; place-items: center;
			position: fixed; z-index: 15; right: 18px; bottom: calc(20px + env(safe-area-inset-bottom));
			width: 56px; height: 56px; padding: 0; border-radius: 18px;
			box-shadow: 0 6px 18px rgb(33 86 67 / 35%);
		}
		.picking .fab { display: none; }
		.rows { padding-bottom: 88px; }
		.list { min-height: calc(100dvh - 60px); }
		.reader-pane :global(.reader) { border: 0; border-radius: 0; }

		.reader-placeholder, .reading .list, .reading .fab { display: none; }
		.reader-pane { min-height: 100dvh; border: 0; }
		:global(.shell:has(.mail.reading) > header) { display: none; }
	}

	@media (prefers-reduced-motion: reduce) {
		.folders, .folders.open, .tick { transition: none; }
	}
</style>

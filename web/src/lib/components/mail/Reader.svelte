<script lang="ts">
	import { ArrowLeft, Download, Ellipsis, File, FolderInput, Forward, Reply, ReplyAll, Star, Trash2 } from '@lucide/svelte';
	import Menu, { type MenuItem } from '#lib/components/Menu.svelte';
	import { untrack } from 'svelte';
	import { get, post, errText, ApiError } from '#lib/api.ts';
	import { notify } from '#lib/session.svelte.ts';
	import { when, fileSize } from '#lib/format.ts';
	import { addrLine, folderName, htmlURL, partURL, rawURL, refQuery } from '#lib/mail.ts';
	import type { Folder, MailPrefs, Message, MsgRef } from '#lib/types.ts';

	let {
		at,
		msg = $bindable(),
		starring,
		onstar,
		folders,
		prefs,
		onwrite,
		onchanged,
		onback
	}: {
		at: MsgRef;
		msg: Message | null;
		starring: boolean;
		onstar: (msg: Message) => Promise<void>;
		folders: Folder[];
		prefs: MailPrefs;
		onwrite: (kind: 'reply' | 'all' | 'forward', msg: Message) => void;
		onchanged: (gone: boolean) => void; // the lists are stale; gone: this message left the folder
		onback: () => void;
	} = $props();

	let err = $state('');
	let missing = $state(false);
	let images = $state(false);
	let plain = $state(false);
	let busy = $state(false);
	let frame = $state<HTMLIFrameElement>();
	let article: HTMLElement;
	let observer: ResizeObserver | undefined;

	const role = $derived(folders.find((f) => f.name === at.folder)?.role ?? '');
	const junk = $derived(folders.find((f) => f.role === 'junk'));
	const targets = $derived(folders.filter((f) => f.name !== at.folder && f.role !== 'drafts'));

	let loadSeq = 0;
	async function load(ref: MsgRef) {
		const seq = ++loadSeq;
		msg = null;
		err = '';
		missing = false;
		plain = false;
		observer?.disconnect();
		// Read once, not watched: a change of preference must not reload the message.
		images = untrack(() => prefs.remoteImages);
		try {
			const out = await get<{ message: Message }>(`/mail/message?${refQuery(ref)}`);
			if (seq !== loadSeq || ref.folder !== at.folder || ref.uid !== at.uid) return; // another one was opened meanwhile
			msg = out.message;
			onchanged(false); // Get marks the message read before returning its flags.
		} catch (e) {
			if (seq !== loadSeq) return;
			missing = e instanceof ApiError && e.status === 404;
			err = errText(e);
		}
	}

	$effect(() => {
		const ref = { folder: at.folder, uid: at.uid };
		untrack(() => {
			load(ref);
			// A newly opened message starts at its top, not where the last one was left.
			const pane = article?.closest('.reader-pane');
			if (pane) pane.scrollTop = 0;
			if (matchMedia('(max-width: 960px)').matches) window.scrollTo(0, 0);
		});
		return () => { loadSeq++; };
	});

	$effect(() => () => observer?.disconnect());

	// The frame is as tall as the letter, so the page scrolls instead of the frame. The
	// body is measured, not the document: the document is never shorter than the frame,
	// so it could only grow.
	function fit() {
		const doc = frame?.contentDocument;
		const el = frame;
		if (!el || !doc?.body) return;
		const body = doc.body;
		const grow = () => {
			el.style.height = Math.ceil(body.getBoundingClientRect().height) + 'px';
		};
		grow();
		observer?.disconnect();
		observer = new ResizeObserver(grow); // pictures arrive later; the width can change
		observer.observe(body);
	}

	async function act(path: string, body: object, done: string) {
		busy = true;
		try {
			await post('/mail/messages/' + path, { folder: at.folder, uids: [at.uid], ...body });
			if (done) notify('ok', done);
			return true;
		} catch (e) {
			notify('fail', errText(e));
			return false;
		} finally {
			busy = false;
		}
	}

	async function remove() {
		const forGood = role === 'trash';
		if (await act('delete', {}, forGood ? 'Message permanently deleted.' : 'Message moved to Trash.')) onchanged(true);
	}

	async function unread() {
		if (await act('flags', { flag: 'seen', on: false }, '')) onchanged(true);
	}

	async function move(to: string, done: string) {
		if (to && (await act('move', { to }, done))) onchanged(true);
	}

	const moveItems = $derived(targets.map((f) => ({ label: folderName(f), run: () => move(f.name, `Message moved to ${folderName(f)}.`) })));
	const moreItems = $derived.by(() => {
		const out: MenuItem[] = [{ label: 'Mark as unread', run: unread, disabled: busy }];
		if (role === 'junk') out.push({ label: 'Not spam', run: () => move('INBOX', 'Message moved to Inbox.'), disabled: busy });
		else if (junk && role !== 'drafts' && role !== 'sent') {
			const to = junk.name;
			out.push({ label: 'Report as spam', run: () => move(to, 'Message moved to Spam.'), disabled: busy });
		}
		if (msg?.hasHtml) out.push({ label: plain ? 'View original formatting' : 'View as plain text', run: () => (plain = !plain) });
		out.push({ label: 'Download message (.eml)', href: rawURL(at), download: true });
		return out;
	});
</script>

<article class="reader" aria-label="Message" bind:this={article}>
	<div class="bar" role="toolbar" aria-label="Message actions">
		<button class="icon" onclick={onback} aria-label="Back to messages" title="Back to messages"><ArrowLeft size={18} /></button>
		{#if msg}
			{#if role !== 'drafts'}
				<span class="group">
					<button onclick={() => msg && onwrite('reply', msg)}><Reply size={17} aria-hidden="true" /><span class="cap">Reply</span></button>
					<button onclick={() => msg && onwrite('all', msg)}><ReplyAll size={17} aria-hidden="true" /><span class="cap">Reply all</span></button>
					<button onclick={() => msg && onwrite('forward', msg)}><Forward size={17} aria-hidden="true" /><span class="cap">Forward</span></button>
				</span>
			{/if}
			<span class="sp"></span>
			<button class="icon" onclick={() => msg && onstar(msg)} disabled={busy || starring} aria-pressed={msg.flagged} aria-label="Star" title={msg.flagged ? 'Remove star' : 'Star'}><Star size={18} fill={msg.flagged ? 'currentColor' : 'none'} /></button>
			<Menu class="icon-menu" label="Move to" align="end" disabled={busy} items={moveItems}>
				{#snippet trigger()}<FolderInput size={18} aria-hidden="true" />{/snippet}
			</Menu>
			<button class="icon" onclick={remove} disabled={busy} aria-label={role === 'trash' ? 'Delete permanently' : 'Delete'} title={role === 'trash' ? 'Delete permanently' : 'Delete'}><Trash2 size={18} /></button>
			<Menu class="icon-menu" label="More actions" align="end" items={moreItems}>
				{#snippet trigger()}<Ellipsis size={18} aria-hidden="true" />{/snippet}
			</Menu>
		{/if}
	</div>

	{#if err}
		<div class="state" role="alert">
			<strong>{missing ? 'This message is no longer available' : 'Could not load message'}</strong>
			{err}
			{#if !missing}<button class="link" onclick={() => load(at)}>Try again</button>{/if}
		</div>
	{:else if !msg}
		<p class="state">Opening message…</p>
	{:else}
		<header>
			<h2>{msg.subject || '(no subject)'}</h2>
			<dl>
				<dt>From</dt>
				<dd>{addrLine(msg.from) || '(not listed)'}</dd>
				<dt>To</dt>
				<dd>{addrLine(msg.to) || '(not listed)'}</dd>
				{#if msg.cc.length}
					<dt>Cc</dt>
					<dd>{addrLine(msg.cc)}</dd>
				{/if}
				{#if msg.bcc.length}
					<dt>Bcc</dt>
					<dd>{addrLine(msg.bcc)}</dd>
				{/if}
				<dt>Date</dt>
				<dd>{when(msg.date)}</dd>
			</dl>
		</header>

		{#if msg.hasHtml && !plain && msg.remoteImages && !images}
			<p class="blocked">
				Remote images are blocked to help prevent senders from tracking when you open this message.
				<button class="link" onclick={() => (images = true)}>Load images</button>
			</p>
		{/if}

		{#if msg.hasHtml && !plain}
			{#key htmlURL(at, images)}
				<iframe
					bind:this={frame}
					title="Message body"
					src={htmlURL(at, images)}
					sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
					onload={fit}
				></iframe>
			{/key}
		{:else}
			<pre class="text">{msg.text || '(this message has no plain-text content)'}</pre>
		{/if}

		{#if msg.attachments.length}
			<section class="files" aria-label="Attachments ({msg.attachments.length})">
				<h3>{msg.attachments.length} {msg.attachments.length === 1 ? 'attachment' : 'attachments'}</h3>
				<ul>
					{#each msg.attachments as f (f.id)}
						<li>
							<a href={partURL(at, f.id)} download={f.name}>
								<File size={20} strokeWidth={1.6} aria-hidden="true" />
								<span class="fname">{f.name}</span>
								<small class="num">{fileSize(f.size)}</small>
								<Download class="dl" size={16} aria-hidden="true" />
							</a>
						</li>
					{/each}
				</ul>
			</section>
		{/if}
	{/if}
</article>

<style>
	.reader {
		container-type: inline-size;
		border-radius: 12px;
		background: var(--surface);
		border: 1px solid var(--line);
		min-width: 0;
	}

	.bar {
		position: sticky;
		top: 0;
		z-index: 2;
		background: var(--surface);
		border-radius: 12px 12px 0 0;
		display: flex;
		align-items: center;
		gap: 2px;
		padding: 8px 10px;
		border-bottom: 1px solid var(--line-soft);
	}
	.group { display: flex; gap: 4px; margin-left: 6px; }
	.group button { display: inline-flex; align-items: center; gap: 6px; min-height: 36px; padding: 5px 12px; border-radius: 18px; font-size: 13px; font-weight: 550; background: var(--surface); }
	.bar :global(.icon-menu > .trigger), .icon {
		display: grid; place-items: center; width: 36px; height: 36px; min-height: 36px; padding: 0;
		border: 0; border-radius: 50%; background: transparent; color: var(--ink-2);
	}
	.bar :global(.icon-menu > .trigger:hover), .icon:enabled:hover { background: var(--rail); color: var(--ink); }
	.icon[aria-pressed="true"] { color: var(--accent); background: transparent; }
	/* A narrow reading pane keeps the reply buttons as icons; the names stay for screen readers. */
	@container (max-width: 520px) {
		.group button { width: 38px; padding: 0; justify-content: center; border-color: transparent; background: transparent; color: var(--ink-2); }
		.cap { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
	}

	.sp {
		flex: 1;
	}

	header {
		padding: 18px 22px 14px;
		border-bottom: 1px solid var(--line-soft);
	}

	header h2 {
		font-size: 20px;
		margin-bottom: 10px;
	}

	dl {
		margin: 0;
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		gap: 3px 14px;
		font-size: 14px;
	}

	dt {
		color: var(--ink-2);
	}

	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.blocked {
		margin: 0;
		padding: 10px 22px;
		font-size: 14px;
		color: var(--ink-2);
		border-bottom: 1px solid var(--line-soft);
	}

	iframe {
		display: block;
		width: 100%;
		min-height: 200px;
		border: 0;
		padding: 0 22px;
		margin: 16px 0;
	}

	.text {
		margin: 0;
		padding: 18px 22px;
		font: inherit;
		line-height: 1.5;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}

	.files { padding: 14px 22px 18px; border-top: 1px solid var(--line-soft); }
	h3 { margin: 0 0 10px; font-size: 13px; color: var(--ink-2); font-weight: 600; }
	.files ul { margin: 0; padding: 0; list-style: none; display: flex; flex-wrap: wrap; gap: 8px; }
	.files a {
		display: grid; grid-template-columns: auto minmax(0, 1fr) auto; grid-template-areas: "icon name dl" "icon size dl";
		align-items: center; column-gap: 10px;
		width: 240px; max-width: 100%; padding: 8px 10px 8px 12px;
		border: 1px solid var(--line); border-radius: 10px; color: var(--ink); text-decoration: none;
	}
	.files li { min-width: 0; max-width: 100%; }
	.files a:hover { background: var(--ground); border-color: var(--off); }
	.files a > :global(svg:first-child) { grid-area: icon; color: var(--accent); }
	.fname { grid-area: name; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; font-size: 13px; font-weight: 550; }
	.files small { grid-area: size; color: var(--ink-2); font-size: 12px; }
	.files :global(.dl) { grid-area: dl; color: var(--ink-2); }

	.state {
		margin: 0;
		padding: 28px 22px;
		color: var(--ink-2);
	}

	.state strong {
		display: block;
		color: var(--ink);
		margin-bottom: 4px;
	}

	@media (max-width: 960px) {

		.bar { padding: 6px 6px; }
		.group { margin-left: 2px; gap: 2px; }
		.group button { width: 38px; padding: 0; justify-content: center; border-color: transparent; background: transparent; color: var(--ink-2); }
		.cap { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }

		header,
		.text,
		.files,
		.blocked {
			padding-left: 14px;
			padding-right: 14px;
		}

		iframe {
			padding: 0 14px;
		}

		.files a { width: 100%; }
		.files li { flex: 1 1 100%; }
	}
</style>

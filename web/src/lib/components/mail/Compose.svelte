<script lang="ts">
	import { Bold, Italic, Link, List, ListOrdered, Maximize2, Minimize2, RemoveFormatting, Underline } from '@lucide/svelte';
	import ActionIcon from '#lib/components/ActionIcon.svelte';
	import { onMount } from 'svelte';
	import { beforeNavigate } from '$app/navigation';
	import { api, post, errText, endSession, ApiError } from '#lib/api.ts';
	import { app, notify } from '#lib/session.svelte.ts';
	import { clock, fileSize } from '#lib/format.ts';
	import { badAddr, dropBackup, escapeHTML, keepBackup, refQuery, sendErrText, splitAddrs } from '#lib/mail.ts';
	import type { Attachment, Contact, Draft, Message, MsgRef } from '#lib/types.ts';
	import AddrField from './AddrField.svelte';

	let {
		start,
		contacts,
		onclose,
		onsaved,
		restored = false,
		dirty = $bindable(false),
		sending = $bindable(false)
	}: {
		start: Draft;
		contacts: Contact[];
		onclose: (sent: boolean, from: Draft) => void; // the form is done: sent, or closed; `from` is its start
		onsaved: () => void; // a draft was written: the folder counts changed
		restored?: boolean; // reopened from the browser backup: nothing on the server holds it
		dirty?: boolean; // there are changes no draft holds yet
		sending?: boolean; // a send is on its way: the form must not be replaced now
	} = $props();

	// The form copies start once: it is a new letter from then on.
	// svelte-ignore state_referenced_locally
	const first = start;
	// Whose letter this is: the backup below is kept under this mailbox.
	const mailbox = app.session?.mailbox?.email ?? '';
	let to = $state(first.to);
	let cc = $state(first.cc);
	let bcc = $state(first.bcc);
	let subject = $state(first.subject);
	let more = $state(!!(first.cc || first.bcc));
	let editor: HTMLDivElement;
	let dialog: HTMLDialogElement;
	let formatting = $state(false);
	let expanded = $state(false);

	let files = $state<File[]>([]); // picked here, not uploaded yet
	let kept = $state<Attachment[]>(first.keep?.files ?? []); // already on the server
	let keepRef = first.keep?.ref;
	// svelte-ignore state_referenced_locally
	const restoredUnsynced = !!first.keep?.sync;
	let draftRef = $state<MsgRef | undefined>(first.draft);
	// After a save the files live in the new draft; until its attachment list is read
	// back (stale), the next save or send reads it first.
	// While stale, removing a listed file is held back: the list is about to be replaced
	// by the draft's, which would bring the removed file back.
	let stale = $state(restoredUnsynced);
	let inDraft = $state<File[]>([]); // picked files the last save uploaded into the draft

	let busy = $state<'' | 'send' | 'save'>('');
	let err = $state('');
	let badField = $state<'' | 'to' | 'cc' | 'bcc'>('');
	let status = $state(''); // said by screen readers: saving, saved, sending
	let closing = $state(false);
	let expired = $state(false); // the session ended while writing
	let unkept = $state(false); // ...and only this tab holds the letter (storage failed)
	let finished = false; // sent, or closed on purpose: nothing to keep
	let gone = false;
	let edits = 0; // counts changes, so a save knows whether more came in meanwhile

	let linking = $state(false);
	let linkURL = $state('');
	let range: Range | null = null;

	const limit = $derived(app.session?.maxMessage ?? 10 << 20);
	const size = $derived(files.reduce((n, f) => n + f.size, 0) + kept.reduce((n, f) => n + f.size, 0));
	const tooBig = $derived(size > limit);

	function touch() {
		dirty = true;
		edits++;
		if (expired) backup();
	}

	function backup() {
		unkept = !keepBackup(mailbox, snapshot());
	}

	$effect(() => {
		sending = busy === 'send';
	});

	// The address fields and the subject change without an event of their own when a
	// contact is picked, so they are watched instead.
	let primed = false;
	$effect(() => {
		void [to, cc, bcc, subject];
		if (primed) touch();
		primed = true;
	});

	// What the form holds, as a Draft that can open the form again.
	function snapshot(): Draft {
		return {
			to,
			cc,
			bcc,
			subject,
			html: editor?.innerHTML ?? first.html,
			inReplyTo: first.inReplyTo,
			references: first.references,
			answered: first.answered,
			draft: draftRef,
			// A draft whose file list was not read back yet still holds files: keep the
			// reference and read the list after signing in again.
			keep: keepRef && (kept.length || stale) ? { ref: keepRef, files: kept, sync: stale || undefined } : undefined
		};
	}

	// Leaving the mailbox page drops the form: ask first. Moving around inside the
	// mailbox keeps it, and closing the tab is asked by the browser (beforeunload).
	beforeNavigate((nav) => {
		if (!dirty || finished || nav.willUnload || !app.session?.mailbox) return;
		if (nav.to && nav.from && nav.to.url.pathname === nav.from.url.pathname) return;
		if (confirm('You have an unsent message. Leave this page and discard it?')) finished = true;
		else nav.cancel();
	});

	onMount(() => {
		const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
		// Not modal: the message being answered stays readable and selectable behind it.
		dialog.show();
		if (restored) dirty = true;
		// A restored letter whose saved draft's files were never read back: read them now.
		if (restoredUnsynced) syncKept().catch((e) => (err = 'Could not read the attachments of the saved draft: ' + errText(e)));
		// Built from escaped text, or from a draft the server already cleaned.
		editor.innerHTML = first.html;
		if (to) {
			editor.focus();
		} else {
			document.getElementById('compose-to')?.focus();
		}
		const timer = setInterval(() => {
			if (dirty && !busy && !closing && !expired) save(true);
		}, 45000);
		const leaving = (e: BeforeUnloadEvent) => {
			if (dirty && !finished) e.preventDefault();
		};
		window.addEventListener('beforeunload', leaving);
		return () => {
			gone = true;
			clearInterval(timer);
			window.removeEventListener('beforeunload', leaving);
			// The session ended under the form (signed out elsewhere, server restarted):
			// keep the letter so it can be finished after signing in again.
			if (dirty && !finished && !app.session?.mailbox) keepBackup(mailbox, snapshot());
			const focus = document.activeElement;
			if (opener?.isConnected && (!focus || focus === document.body || dialog.contains(focus))) opener.focus();
		};
	});

	function form(): FormData {
		const fd = new FormData();
		fd.set(
			'data',
			JSON.stringify({
				to,
				cc,
				bcc,
				subject,
				text: editor.innerText,
				html: editor.innerHTML,
				inReplyTo: first.inReplyTo,
				references: first.references,
				answered: first.answered,
				draft: draftRef,
				keep: keepRef && kept.length ? { ...keepRef, ids: kept.map((f) => f.id) } : undefined
			})
		);
		for (const f of files) fd.append('file', f);
		return fd;
	}

	// A 401 leaves the form open: the letter is kept in the browser, and signing in
	// again is the owner's choice.
	function sessionGone(e: unknown) {
		if (!(e instanceof ApiError && e.status === 401)) return false;
		expired = true;
		err = '';
		backup();
		return true;
	}

	function signInAgain() {
		backup();
		finished = true;
		endSession('/mail');
	}

	// syncKept reads back which files the saved draft carries: the next save keeps them from it.
	// Callers share one read; an answer about a draft that was replaced meanwhile is dropped.
	let syncing: Promise<void> | null = null;
	function syncKept(): Promise<void> {
		if (!stale || !keepRef) return Promise.resolve();
		syncing ??= readKept(keepRef).finally(() => (syncing = null));
		return syncing;
	}

	async function readKept(ref: MsgRef) {
		const uploaded = inDraft;
		const { message } = await api<{ message: Message }>('GET', `/mail/message?${refQuery(ref)}`, undefined, {
			keepSession: true
		});
		if (gone || ref !== keepRef) return;
		kept = message.attachments;
		// Only the files that save sent: one picked while it ran is still to be uploaded.
		files = files.filter((f) => !uploaded.includes(f));
		inDraft = [];
		stale = false;
	}

	async function save(quiet = false) {
		if (tooBig || busy || expired) return;
		const at = edits;
		busy = 'save';
		err = '';
		status = 'Saving draft…';
		let posted = false;
		try {
			await syncKept();
			// The files go out with this form: those picked from now on are not in it.
			const sent = [...files];
			const out = await post<{ draft: MsgRef }>('/mail/draft', form(), { keepSession: true });
			posted = true;
			if (gone) return; // the form was taken down meanwhile: its state is not shared any more
			// The old draft is gone now: everything points at the new one straight away.
			draftRef = out.draft;
			keepRef = out.draft;
			stale = true;
			inDraft = sent;
			if (edits === at) dirty = false;
			onsaved();
			status = `Draft saved at ${clock.format(new Date())}`;
			await syncKept();
		} catch (e) {
			if (gone) return;
			if (sessionGone(e)) status = '';
			else if (posted) err = 'The draft was saved, but its attachment list could not be refreshed: ' + errText(e);
			else {
				status = '';
				err = 'Could not save draft: ' + errText(e);
			}
		} finally {
			busy = '';
		}
		if (!quiet && !err && !expired && closing) notify('ok', 'Draft saved.');
	}

	function focusField(id: string) {
		document.getElementById(id)?.focus();
	}

	// checkAddrs names the first address that cannot be sent to before the server is asked.
	function checkAddrs(): boolean {
		badField = '';
		const fields = [
			['to', 'To', to],
			['cc', 'Cc', cc],
			['bcc', 'Bcc', bcc]
		] as const;
		for (const [key, name, value] of fields) {
			const bad = badAddr(value);
			if (bad) {
				badField = key;
				err = `“${bad}” in ${name} is not a valid email address. Use the form name@example.com.`;
				if (key !== 'to') more = true;
				queueMicrotask(() => focusField('compose-' + key));
				return false;
			}
		}
		if (!splitAddrs([to, cc, bcc].join(',')).length) {
			badField = 'to';
			err = 'Enter at least one recipient.';
			focusField('compose-to');
			return false;
		}
		return true;
	}

	async function send(e: SubmitEvent) {
		e.preventDefault();
		if (busy || expired) return;
		err = '';
		if (!checkAddrs()) return;
		if (!subject.trim() && !confirmEmpty) {
			confirmEmpty = true;
			return;
		}
		busy = 'send';
		status = 'Sending…';
		try {
			await syncKept();
			const out = await post<{ warning: string }>('/mail/send', form(), { keepSession: true });
			finished = true;
			dropBackup(mailbox);
			notify(out.warning ? 'fail' : 'ok', out.warning || 'Message sent.');
			if (gone) return; // the form was taken down meanwhile: its state is not shared any more
			dirty = false;
			onclose(true, first);
		} catch (e) {
			if (gone) return;
			status = '';
			if (!sessionGone(e)) err = sendErrText(errText(e));
		} finally {
			busy = '';
			confirmEmpty = false;
		}
	}
	let confirmEmpty = $state(false);

	function close() {
		if (busy === 'send') return; // the letter is on its way: it closes itself when sent
		if (dirty) closing = true;
		else {
			finished = true;
			onclose(false, first);
		}
	}

	function discard() {
		if (busy === 'send') return;
		finished = true;
		dropBackup(mailbox);
		onclose(false, first);
	}

	async function saveAndClose() {
		await save();
		if (!dirty) {
			finished = true;
			onclose(false, first);
		}
		closing = false;
	}

	// Escape asks before closing; it first backs out of whatever is open inside the form.
	function keydown(e: KeyboardEvent) {
		if (e.key !== 'Escape' || e.defaultPrevented) return;
		e.preventDefault();
		if (closing) closing = false;
		else close();
	}

	// The browser can close the dialog on its own: the form must not stay mounted but hidden.
	function closed() {
		if (gone) return;
		if (busy === 'send' || (dirty && !finished)) {
			dialog.show();
			if (busy === 'send') return;
			closing = true;
		} else {
			finished = true;
			onclose(false, first);
		}
	}

	function addFiles(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		files = [...files, ...(input.files ?? [])];
		input.value = '';
		touch();
	}

	// ---- formatting ----

	// execCommand is old, but it is still the one way to format a selection that every
	// browser shares; the server cleans whatever it produces.
	function fmt(command: string, value?: string) {
		editor.focus();
		document.execCommand(command, false, value);
		touch();
	}

	function startLink() {
		const s = window.getSelection();
		range = s && s.rangeCount && editor.contains(s.anchorNode) ? s.getRangeAt(0).cloneRange() : null;
		linkURL = '';
		linking = true;
	}

	function applyLink() {
		let url = linkURL.trim();
		linking = false;
		if (!url) return;
		if (!/^(https?:|mailto:)/i.test(url)) url = 'https://' + url;
		editor.focus();
		const s = window.getSelection();
		if (range && s) {
			s.removeAllRanges();
			s.addRange(range);
		}
		// Nothing selected: the address itself becomes the link text.
		if (!s || s.isCollapsed) document.execCommand('insertHTML', false, `<a href="${escapeHTML(url)}">${escapeHTML(url)}</a>`);
		else document.execCommand('createLink', false, url);
		touch();
	}

	// Pasting brings the text only: the styles of another page stay there.
	function paste(e: ClipboardEvent) {
		e.preventDefault();
		document.execCommand('insertText', false, e.clipboardData?.getData('text/plain') ?? '');
		touch();
	}

	const tools = [
		['bold', 'Bold', Bold],
		['italic', 'Italic', Italic],
		['underline', 'Underline', Underline],
		['insertUnorderedList', 'Bulleted list', List],
		['insertOrderedList', 'Numbered list', ListOrdered],
		['removeFormat', 'Clear formatting', RemoveFormatting]
	] as const;
</script>

<dialog
	bind:this={dialog}
	class="compose"
	class:expanded
	aria-label="Compose"
	oncancel={(e) => { e.preventDefault(); close(); }}
	onclose={closed}
	onkeydown={keydown}
>
	<form onsubmit={send}>
		<div class="bar">
			<h2>{first.draft ? 'Draft' : first.answered ? 'Reply' : first.keep ? 'Forward' : 'New message'}</h2>
			<span class="sp"></span>
			<button type="button" class="resize" aria-label={expanded ? 'Restore composer size' : 'Expand composer'}
				title={expanded ? 'Restore composer size' : 'Expand composer'} onclick={() => expanded = !expanded}>
				{#if expanded}<Minimize2 size={16} />{:else}<Maximize2 size={16} />{/if}
			</button>
			<button type="button" onclick={close} disabled={busy === 'send'}>Close</button>
		</div>

		<AddrField id="compose-to" label="To" bind:value={to} {contacts} required invalid={badField === 'to'}
			onenter={() => focusField(more ? 'compose-cc' : 'compose-subject')} />
		{#if more}
			<AddrField id="compose-cc" label="Cc" bind:value={cc} {contacts} invalid={badField === 'cc'} onenter={() => focusField('compose-bcc')} />
			<AddrField id="compose-bcc" label="Bcc" bind:value={bcc} {contacts} invalid={badField === 'bcc'} onenter={() => focusField('compose-subject')} />
		{/if}
		<div class="line">
			<label for="compose-subject">Subject</label>
			<!-- Enter in the subject goes on to the message, it does not send it -->
			<input
				id="compose-subject"
				bind:value={subject}
				maxlength="300"
				onkeydown={(e) => {
					if (e.key === 'Enter' && !e.isComposing) (e.preventDefault(), editor.focus());
				}}
			/>
			{#if !more}<button type="button" class="link" onclick={() => (more = true)}>Cc, Bcc</button>{/if}
		</div>


		<div
			class="editor"
			bind:this={editor}
			contenteditable="true"
			role="textbox"
			tabindex="0"
			aria-multiline="true"
			aria-label="Message body"
			oninput={touch}
			onpaste={paste}
		></div>

		{#if kept.length || files.length}
			<ul class="files" aria-label="Attachments">
				{#each kept as f (f.id)}
					<li>
						<span>{f.name}</span>
						<small class="num">{fileSize(f.size)}</small>
						<button type="button" class="link" disabled={!!busy || stale} title={stale ? 'Wait until the attachment list is refreshed' : undefined} onclick={() => ((kept = kept.filter((x) => x !== f)), touch())}
							>Remove<span class="sr"> {f.name}</span></button
						>
					</li>
				{/each}
				{#each files as f, i (i + f.name)}
					<li>
						<span>{f.name}</span>
						<small class="num">{fileSize(f.size)}</small>
						<button type="button" class="link" disabled={!!busy || (stale && inDraft.includes(f))} title={stale && inDraft.includes(f) ? 'Wait until the attachment list is refreshed' : undefined} onclick={() => ((files = files.filter((x) => x !== f)), touch())}
							>Remove<span class="sr"> {f.name}</span></button
						>
					</li>
				{/each}
			</ul>
		{/if}
		{#if tooBig}
			<p class="error" role="alert">
				Attachments total {fileSize(size)}, exceeding the {fileSize(limit)} per-message limit. Remove some attachments to continue.
			</p>
		{/if}
		{#if confirmEmpty}<p class="error" role="alert">The subject is empty. Select Send again to send anyway.</p>{/if}
		{#if err}<p class="error" role="alert">{err}</p>{/if}
		{#if expired}
			<div class="expired" role="alert">
				<p>
					{#if unkept}
						Your session ended. Your message is kept in this tab only: sign in again without reloading or closing the page, or copy the text first.
						{#if files.length}Files attached since the last save must be attached again.{/if}
					{:else}
						Your session ended. Your message is kept — sign in again to send it.
						{#if files.length}Files attached since the last save must be attached again.{/if}
					{/if}
				</p>
				<button type="button" class="primary" onclick={signInAgain}>Sign in again</button>
			</div>
		{/if}

		<div id="compose-formatting" class="tools" hidden={!formatting || closing} role="toolbar" aria-label="Text formatting">
			{#each tools as [command, name, Icon]}
				<!-- mousedown is stopped so that the selection in the editor survives the click -->
				<button
					type="button"
					aria-label={name}
					title={name}
					onmousedown={(e) => e.preventDefault()}
					onclick={() => fmt(command)}
				>
					<Icon size={18} strokeWidth={1.75} aria-hidden="true" />
				</button>
			{/each}
			<button type="button" aria-label="Link" title="Link" onmousedown={(e) => e.preventDefault()} onclick={startLink}>
				<Link size={18} strokeWidth={1.75} aria-hidden="true" />
			</button>
		</div>
		{#if linking && formatting && !closing}
			<div class="line">
				<label for="compose-link">Link URL</label>
				<!-- svelte-ignore a11y_autofocus -->
				<input
					id="compose-link"
					bind:value={linkURL}
					placeholder="https://"
					autofocus
					onkeydown={(e) => {
						if (e.key === 'Enter') (e.preventDefault(), applyLink());
						if (e.key === 'Escape') {
							e.preventDefault();
							linking = false;
							editor.focus();
						}
					}}
				/>
				<button type="button" onclick={applyLink}>Insert</button>
				<button type="button" onclick={() => (linking = false)}>Cancel</button>
			</div>
		{/if}

		{#if closing}
			<div class="ask" role="alertdialog" aria-label="Unsaved message">
				<p>This message has unsaved changes.</p>
				<div class="row-btns">
					<button type="button" class="primary" onclick={saveAndClose} disabled={!!busy || tooBig || expired}>Save draft</button>
					<button type="button" class="danger" onclick={discard}>Close without saving</button>
					<button type="button" onclick={() => (closing = false)}>Keep writing</button>
				</div>
			</div>
		{:else}
			<div class="row-btns">
				<button class="primary" disabled={!!busy || tooBig || expired}>{busy === 'send' ? 'Sending…' : 'Send'}</button>
				<button type="button" aria-label="Formatting options" title="Formatting options" aria-expanded={formatting}
					aria-controls="compose-formatting" onmousedown={(e) => e.preventDefault()}
					onclick={() => { formatting = !formatting; linking = false; }}>Aa</button>
				<label class="pick action">
					<ActionIcon name="attach" label="Attach files" />
					<input type="file" disabled={busy === 'send'} multiple onchange={addFiles} />
				</label>
				<button type="button" onclick={() => save()} disabled={!!busy || tooBig || !dirty || expired}>
					{busy === 'save' ? 'Saving…' : dirty || !draftRef ? 'Save draft' : 'Draft saved'}
				</button>
			</div>
		{/if}
		<p class="status" role="status">{status}</p>
	</form>
</dialog>

<style>
	.compose {
		position: fixed;
		z-index: 40;
		inset: auto 24px 0 auto;
		width: min(560px, 100%);
		max-height: calc(100dvh - 20px);
		margin: 0;
		color: var(--ink);
		box-shadow: 0 12px 48px rgb(20 32 45 / 22%);
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: 12px 12px 0 0;
		padding: 18px 22px 22px;
		min-width: 0;
	}

	/* Par avion: the thin red and blue edge of an airmail envelope. */
	.compose::before {
		content: '';
		position: absolute;
		inset: 0 0 auto;
		height: 5px;
		border-radius: inherit;
		border-bottom-left-radius: 0;
		border-bottom-right-radius: 0;
		background: repeating-linear-gradient(-45deg, var(--red) 0 9px, var(--surface) 9px 14px, #2d4f86 14px 23px, var(--surface) 23px 28px);
	}
	.resize { display: grid; place-items: center; }
	@media (min-width: 961px) {
		.compose.expanded { inset: 5dvh 0 auto; margin: auto; width: min(880px, 90vw); height: 90dvh; max-height: none; border-radius: 12px; }
		.expanded form { display: flex; flex-direction: column; min-height: 100%; }
		.expanded .editor { flex: 1; max-height: none; }
	}
	@media (max-width: 960px) { .resize { display: none; } }

	.status { margin: 0; min-height: 1.2em; font-size: 13px; color: var(--ink-2); }
	.status:empty { min-height: 0; margin-top: -10px; }
	.expired { border: 1px solid var(--red); border-radius: 6px; padding: 10px 12px; display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; }
	.expired p { margin: 0; flex: 1 1 260px; font-size: 14px; }
	.tools[hidden] { display: none; }

	form {
		gap: 10px;
	}

	.bar {
		display: flex;
		align-items: center;
		gap: 12px;
		margin-bottom: 4px;
	}

	.bar h2 {
		margin: 0;
	}

	.sp {
		flex: 1;
	}

	.line {
		display: flex;
		align-items: center;
		gap: 10px;
	}

	.line label {
		flex: 0 0 64px;
		font-size: 13px;
		font-weight: 600;
	}

	.line input {
		flex: 1;
	}

	.tools {
		display: flex;
		flex-wrap: wrap;
		gap: 3px;
		margin-top: 4px;
		padding: 4px;
		border-radius: 7px;
		background: var(--rail);
	}

	.tools button {
		display: grid;
		place-items: center;
		min-height: 34px;
		padding: 6px;
		min-width: 34px;
		border-color: transparent;
		background: transparent;
	}

	.tools button:enabled:hover { background: var(--surface); border-color: var(--line); }

	.editor {
		min-height: clamp(150px, 34dvh, 340px);
		max-height: 60vh;
		overflow-y: auto;
		padding: 12px 14px;
		border: 1px solid var(--line);
		border-radius: 4px;
		overflow-wrap: anywhere;
		line-height: 1.5;
	}

	.editor :global(blockquote) {
		margin: 6px 0 6px 2px;
		padding-left: 12px;
		border-left: 1px solid var(--line);
		color: var(--ink-2);
	}

	.files {
		margin: 0;
		padding: 0;
		list-style: none;
		font-size: 14px;
		border: 1px solid var(--line-soft);
	}

	.files li {
		display: flex;
		align-items: baseline;
		gap: 12px;
		padding: 7px 12px;
		border-top: 1px solid var(--line-soft);
	}

	.files li:first-child {
		border-top: 0;
	}

	.files li > span {
		flex: 1;
		overflow-wrap: anywhere;
	}

	.files small {
		color: var(--ink-2);
	}

	.sr {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
	}

	/* The file input is inside its label: the label is the button. */
	.pick { position: relative; }

	.pick input {
		position: absolute;
		inset: 0;
		opacity: 0;
		width: 100%;
		cursor: pointer;
	}

	.ask {
		border: 1px solid var(--line);
		padding: 12px 14px;
	}

	.ask p {
		margin: 0 0 10px;
		font-weight: 600;
	}

	@media (max-width: 960px) {
		.compose {
			inset: 0;
			width: 100%;
			height: 100dvh;
			max-width: none;
			max-height: none;
			border: 0;
			border-radius: 0;
			padding: 16px;
		}
		form { min-height: 100%; display: flex; flex-direction: column; }
		.editor { flex: 1; max-height: none; }
		.line input { min-width: 0; }
	}
</style>

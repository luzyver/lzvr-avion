<script lang="ts">
	import '@fontsource-variable/libre-franklin';
	import '../app.css';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { afterNavigate, goto } from '$app/navigation';
	import { app } from '#lib/session.svelte.ts';
	import { get, post, errText } from '#lib/api.ts';
	import type { Session } from '#lib/types.ts';
	import Login from '#lib/components/Login.svelte';
	import { Menu as MenuIcon, PanelLeft } from '@lucide/svelte';
	import Menu from '#lib/components/Menu.svelte';
	import { mailUI, setFolded } from '#lib/mailui.svelte.ts';
	import MailSearch from '#lib/components/mail/MailSearch.svelte';
	import Brand from '#lib/components/Brand.svelte';
	import AdminWorkspace from '#lib/components/AdminWorkspace.svelte';

	let { children } = $props();
	let failed = $state('');
	afterNavigate(() => { mailUI.drawer = false; });

	// One button for the folders: it folds the sidebar on a wide screen and opens the
	// folder drawer on a narrow one.
	let narrow = $state(false);
	onMount(() => {
		const mq = matchMedia('(max-width: 960px)');
		const seen = () => { narrow = mq.matches; if (!narrow) mailUI.drawer = false; };
		seen();
		mq.addEventListener('change', seen);
		return () => mq.removeEventListener('change', seen);
	});
	function folders() {
		if (narrow) mailUI.drawer = !mailUI.drawer;
		else setFolded(!mailUI.folded);
	}

	const icons: Record<string, string> = {
		'/mail': 'M3 5h18v14H3z M3 6l9 7 9-7',
		'/mail/contacts': 'M5 4h14v16H5z M14 10a2 2 0 11-4 0 2 2 0 014 0z M8 17c0-4 8-4 8 0',
		'/mail/settings': 'M4 7h9m4 0h3M4 17h3m4 0h9 M13 4v6m-6 4v6'
	};

	// A mailbox owner gets the mail pages and nothing else; an admin never sees them.
	// A mailbox that is an admin too has both, and a link to cross over.
	const mailMenu = [
		['/mail', 'Mail'],
		['/mail/contacts', 'Contacts'],
		['/mail/settings', 'Settings']
	];
	const box = $derived(app.session?.mailbox ?? null);
	const inMail = $derived(page.url.pathname === '/mail' || page.url.pathname.startsWith('/mail/'));
	const user = $derived(app.session?.user ?? null);
	// Which half is on screen: the mail pages, or the admin pages.
	const mailSide = $derived(!!box && (inMail || !user));
	const mailboxHome = $derived(mailSide && page.url.pathname.replace(/\/$/, '') === '/mail');
	// Each kind of session lives in its own half of the app; with both, nothing is misplaced.
	const misplaced = $derived(box ? !user && !inMail : !!user && inMail);

	$effect(() => {
		if (misplaced) goto(box ? '/mail' : '/', { replaceState: true });
	});

	let booting = $state(false);
	async function boot() {
		booting = true;
		try {
			app.session = await get<Session>('/session');
			failed = '';
		} catch (e) {
			failed = errText(e);
		} finally {
			booting = false;
		}
	}
	onMount(boot);

	// The notice sits in the top layer as a manual popover, so it shows above an open
	// modal dialog (which makes the rest of the page inert). Showing it again moves it
	// to the top of that layer, above a dialog opened after it.
	let noticeSlot = $state<HTMLElement>();
	$effect(() => {
		const el = noticeSlot;
		if (!el || typeof el.showPopover !== 'function') return;
		const text = app.notice?.text;
		if (el.matches(':popover-open')) el.hidePopover();
		if (text) el.showPopover();
	});

	const accountItems = $derived([
		...mailMenu.map(([href, label]) => ({ href, label })),
		...(box && user ? [{ href: '/', label: 'Admin panel' }] : []),
		{ label: 'Sign out', run: () => { logout(); } }
	]);

	async function logout() {
		try {
			await post('/logout');
		} finally {
			if (app.session) app.session.user = app.session.mailbox = null;
		}
	}
</script>

{#if failed}
	<div class="boot">
		<p class="error" role="alert">{failed}</p>
		<button onclick={boot} disabled={booting}>{booting ? 'Trying…' : 'Try again'}</button>
	</div>
{:else if !app.session}
	<p class="boot">Loading…</p>
{:else if !box && !user}
	<Login />
{:else if misplaced}
	<p class="boot">Loading…</p>
{:else}
	<div class="shell" class:maildesk={mailboxHome} class:folded={mailboxHome && mailUI.folded}>
		{#if !mailSide && user}
			<AdminWorkspace username={user.username} demo={app.session.demo} webmail={!!box} {logout}>
				{@render children()}
			</AdminWorkspace>
		{:else}
			<header id="workspace-header" tabindex="-1">
				<div class="identity">
					{#if mailboxHome}
						<button class="folders-toggle" aria-label="Folders" aria-controls="mail-folders"
							aria-expanded={narrow ? mailUI.drawer : !mailUI.folded} onclick={folders}>
							<PanelLeft class="wide-only" size={18} aria-hidden="true" /><MenuIcon class="narrow-only" size={20} aria-hidden="true" />
						</button>
					{/if}
					<Brand workspace="Webmail" />
				</div>
				{#if mailboxHome}
					<div class="header-search"><MailSearch /></div>
				{:else}
					<nav class="tabs" aria-label="Main menu">
						{#each mailMenu as [href, label]}
							<a {href} aria-current={page.url.pathname === href ? 'page' : undefined}>
								<svg aria-hidden="true" viewBox="0 0 24 24"><path d={icons[href]} /></svg>{label}
							</a>
						{/each}
					</nav>
				{/if}
				<Menu class="account" label="Account: {box?.email}" align="end" items={accountItems}>
					{#snippet trigger()}<span class="avatar" aria-hidden="true">{(box?.email ?? '?').slice(0, 1).toUpperCase()}</span>{/snippet}
					{#snippet head()}
						<p class="who"><strong>{box?.email}</strong>{#if app.session?.demo}<small>Demo mailbox</small>{/if}</p>
					{/snippet}
				</Menu>
			</header>
			<div class="content">
				{@render children()}
			</div>
		{/if}
	</div>
{/if}

<div class="notice-slot" popover="manual" bind:this={noticeSlot}>
	{#if app.notice}
		<p class="notice {app.notice.kind}" role={app.notice.kind === 'fail' ? 'alert' : 'status'}>{app.notice.text}</p>
	{/if}
</div>

<style>
	.boot .error { margin: 0 0 12px; }
	.boot {
		max-width: 420px;
		margin: 80px auto;
		padding: 0 16px;
		color: var(--ink-2);
	}

	.shell { min-height: 100svh; display: flex; flex-direction: column; }
	.shell > .content { flex: 1; min-width: 0; }
	header { position: sticky; top: 0; z-index: 20; background: var(--surface); border-bottom: 1px solid var(--line); display: flex; align-items: center; gap: clamp(16px, 3vw, 48px); padding: 10px clamp(16px, 3vw, 46px); }
	.identity { display: flex; align-items: center; min-width: 0; }
	.tabs { display: flex; align-items: center; gap: 3px; flex: 1; min-width: 0; }
	.tabs a { display: flex; align-items: center; gap: 7px; border-radius: 6px; padding: 9px 12px; color: var(--ink-2); font-size: 13px; font-weight: 550; text-decoration: none; white-space: nowrap; }
	.tabs a:hover { background: var(--ground); }
	.tabs a[aria-current] { background: var(--selected); color: var(--accent); }
	.tabs svg { width: 17px; height: 17px; fill: none; stroke: currentColor; stroke-width: 1.7; stroke-linejoin: round; stroke-linecap: round; flex: none; }
	header :global(.account) { margin-left: auto; }
	header :global(.account > .trigger) { padding: 3px; border: 0; border-radius: 50%; background: transparent; }
	header :global(.account > .trigger:hover) { background: var(--rail); }
	.avatar { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 50%; background: var(--accent); color: #fff; font-weight: 650; font-size: 14px; }
	.who { margin: 0 0 6px; padding: 6px 12px 10px; border-bottom: 1px solid var(--line-soft); overflow-wrap: anywhere; font-size: 13px; }
	.who strong, .who small { display: block; }
	.who small { color: var(--ink-2); font-size: 12px; margin-top: 2px; }
	.folders-toggle { border: 0; background: transparent; display: grid; place-items: center; width: 40px; height: 40px; padding: 0; margin-inline: 4px; border-radius: 50%; }
	.folders-toggle:hover { background: var(--rail); }
	.folders-toggle :global(.narrow-only) { display: none; }
	@media (max-width: 960px) {
		header { gap: 10px; padding: 8px 12px; }
		.tabs { order: 3; flex-basis: 100%; overflow-x: auto; }
		header:not(:has(.header-search)) { flex-wrap: wrap; }
		.tabs a { padding: 8px 10px; }
	}

	.maildesk { --folder-width: clamp(184px, 17vw, 256px); }
	.maildesk > header { background: var(--ground); border: 0; display: grid; grid-template-columns: var(--folder-width) minmax(0, 1fr) auto; gap: 0; padding: 8px 14px 8px 0; }
	.maildesk .identity :global(.brand small) { display: none; }
	.maildesk .header-search { min-width: 0; max-width: 760px; }
	@media (min-width: 961px) {
		.maildesk { height: 100dvh; }
		.folded { --folder-width: 68px; }
		.folded > header { grid-template-columns: auto minmax(0,1fr) auto; column-gap: 16px; }
		.maildesk > .content { min-height: 0; }
	}
	/* On a phone the header is one row: the folder drawer, search and the account. */
	@media (max-width: 960px) {
		.maildesk > header { grid-template-columns: auto minmax(0, 1fr) auto; gap: 6px; padding: 8px 10px; }
		.maildesk .identity :global(.brand) { display: none; }
		.folders-toggle { margin: 0; }
		.folders-toggle :global(.wide-only) { display: none; }
		.folders-toggle :global(.narrow-only) { display: block; }
	}
	.notice-slot {
		position: fixed;
		inset: auto 0 24px 0;
		width: auto;
		height: auto;
		margin: 0;
		border: 0;
		background: transparent;
		overflow: visible;
		display: flex;
		justify-content: center;
		pointer-events: none;
		padding: 0 16px;
	}

	.notice-slot:not(:popover-open) { display: none; }

	.notice {
		margin: 0;
		padding: 10px 16px;
		background: var(--navy);
		color: #fff;
		font-size: 14px;
		pointer-events: auto;
	}

	.notice.fail {
		background: var(--red);
		font-weight: 600;
	}
</style>

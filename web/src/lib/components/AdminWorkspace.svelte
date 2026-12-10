<script lang="ts">
	import type { Snippet } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import { ArrowRight, AtSign, Globe, Inbox, PanelLeft, ScrollText, Shield } from '@lucide/svelte';
	import Brand from './Brand.svelte';

	let { username, demo, webmail, logout, children }: {
		username: string; demo: boolean; webmail: boolean; logout: () => void; children: Snippet;
	} = $props();

	const sections = [
		['/', 'Mailboxes', Inbox], ['/alias', 'Aliases', AtSign], ['/domain', 'Domains', Globe],
		['/admin', 'Admin', Shield], ['/log', 'Audit log', ScrollText]
	] as const;
	// The desktop sidebar remembers being folded away across reloads.
	const collapsedKey = 'avion.admin.sidebarCollapsed';
	let collapsed = $state(readCollapsed());
	function readCollapsed() {
		try { return localStorage.getItem(collapsedKey) === '1'; } catch { return false; }
	}
	function toggleCollapsed() {
		collapsed = !collapsed;
		try { localStorage.setItem(collapsedKey, collapsed ? '1' : '0'); } catch { /* storage blocked: keep it for this visit */ }
	}
	let menuOpen = $state(false);
	afterNavigate(() => { menuOpen = false; });
</script>

<div class="admin-workspace" class:collapsed class:expanded={menuOpen}>
	<header id="workspace-header" tabindex="-1">
		<div class="identity">
			<button class="sidebar-toggle" aria-label="Administration sidebar" aria-expanded={!collapsed}
				aria-controls="admin-nav" onclick={toggleCollapsed}><PanelLeft size={18} /></button>
			<Brand workspace="Administration" />
		</div>
		<div class="account"><strong>{username}{demo ? ' · demo' : ''}</strong><button onclick={logout}>Sign out</button></div>
		<button class="menu" aria-expanded={menuOpen} aria-controls="admin-nav" onclick={() => menuOpen = !menuOpen}>{menuOpen ? 'Close menu' : 'Menu'}</button>
	</header>

	<nav id="admin-nav" aria-label="Administration">
		{#each sections as [href, label, Icon]}
			<a {href} aria-current={(page.url.pathname.replace(/\/$/, '') || '/') === href ? 'page' : undefined}>
				<Icon size={18} aria-hidden="true" />{label}
			</a>
		{/each}
		{#if webmail}<a class="cross" href="/mail"><ArrowRight size={18} />Webmail</a>{/if}
	</nav>
	<div class="workspace-content">
		{@render children()}
	</div>
</div>

<style>
	.admin-workspace { --rail-width: clamp(184px, 17vw, 256px); flex: 1; display: grid; grid-template-columns: var(--rail-width) minmax(0, 1fr); grid-template-rows: auto 1fr; }
	header { grid-column: 1 / -1; display: flex; align-items: center; gap: 12px; padding: 8px 16px 8px 4px; min-height: 60px; background: var(--ground); }
	.identity, .account { display: flex; align-items: center; gap: 8px; min-width: 0; }
	.account { margin-left: auto; color: var(--ink-2); font-size: 13px; }
	.account strong { font-weight: 550; overflow-wrap: anywhere; }
	.sidebar-toggle { display: grid; place-items: center; border: 0; padding: 9px; background: transparent; }
	.menu { display: none; }
	nav { display: flex; flex-direction: column; align-self: start; position: sticky; top: 0; padding: 12px; gap: 3px; }
	nav a { display: flex; align-items: center; gap: 10px; padding: 10px 12px; color: var(--ink); text-decoration: none; border-radius: 7px; }
	nav a:hover, nav a[aria-current] { color: var(--accent); background: var(--selected); }
	nav a[aria-current] { font-weight: 650; }
	.cross { margin-top: 12px; }
	.workspace-content { min-width: 0; background: var(--surface); border-radius: 14px 0 0 0; overflow: clip; }
	.workspace-content :global(.page) { width: 100%; max-width: none; margin: 0; padding: 20px clamp(14px, 2vw, 32px) 32px; gap: 16px; align-content: start; }
	/* Every admin page opens the same way: title and count, then the page's actions on one
	   row; search and filters right under it; then the full-width table. */
	.workspace-content :global(.page > .head) { border-bottom: 0; padding: 0; gap: 10px 12px; min-height: 40px; }
	.workspace-content :global(.head .title) { display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px 12px; min-width: 0; }
	.workspace-content :global(.head .count) { margin: 0; color: var(--ink-2); font-variant-numeric: tabular-nums; }
	.workspace-content :global(h1) { font-size: clamp(23px, 2vw, 30px); }
	.workspace-content :global(.page > .toolbar) { grid-column: 1 / -1; display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-top: -4px; }
	.workspace-content :global(.toolbar input[type='search']) { width: min(320px, 100%); }
	.workspace-content :global(.page > .table-wrap) { grid-column: 1 / -1; }
	.workspace-content :global(table:not(.log) td) { padding-block: 12px; vertical-align: middle; }
	@media (max-width: 600px) {
		.workspace-content :global(.page > .head) { flex-wrap: nowrap; align-items: flex-start; }
		.workspace-content :global(.head .title) { flex: 1 1 0; flex-direction: column; align-items: flex-start; }
		.workspace-content :global(.head .count) { font-size: 13px; }
		.workspace-content :global(.head .sp) { display: none; }
		.workspace-content :global(.head > button) { flex: none; }
		.workspace-content :global(.toolbar input[type='search']) { flex: 1 1 100%; width: 100%; }
	}
	@media (min-width: 961px) {
		.collapsed { grid-template-columns: minmax(0, 1fr); }
		.collapsed nav { display: none; }
	}
	@media (max-width: 960px) {
		.admin-workspace { grid-template-columns: minmax(0, 1fr); }
		header { flex-wrap: wrap; padding: 8px 12px; }
		.sidebar-toggle, nav { display: none; }
		.menu { display: block; min-height: 42px; margin-left: auto; }
		.account { display: none; }
		.expanded { grid-template-rows: auto auto 1fr; }
		.expanded .account { display: flex; order: 1; flex-basis: 100%; justify-content: space-between; }
		.expanded nav { display: flex; position: static; }
		nav a { min-height: 44px; }
		.workspace-content { border-radius: 0; }
	}
</style>

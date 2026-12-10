<script lang="ts">
	let { workspace }: { workspace?: string } = $props();
</script>

<div class="brand" class:workspace={workspace}>
	<img src="/favicon.svg" width="32" height="32" alt="" />
	<span class="name">Avion</span>
	{#if workspace}<small>{workspace}</small>{/if}
</div>

<style>
	.brand { display: inline-flex; align-items: center; gap: 9px; flex: none; }
	.name { color: var(--accent); font: italic bold 37px/1 Georgia, "Times New Roman", serif; letter-spacing: -.035em; }
	small { margin-left: 4px; padding-left: 13px; border-left: 1px solid var(--line); color: var(--ink-2); font-size: 12px; line-height: 1.3; }
	@media (max-width: 480px) {
		.name { font-size: 32px; }
		small { margin-left: 0; padding-left: 9px; }
	}
	@media (max-width: 374px) {
		.workspace { display: inline-grid; grid-template-columns: auto auto; justify-content: start; row-gap: 0; }
		.workspace img { grid-row: span 2; }
		small { grid-column: 2; margin: 0; padding: 0; border: 0; }
	}
</style>

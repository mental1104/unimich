<script lang="ts">
  import { pipelineEdges, type NodeId } from '#lib/utils/asset-pipeline.ts';
  import { Icon } from '@immich/ui';
  import { mdiClose } from '@mdi/js';
  import { onMount, type Snippet } from 'svelte';
  import { t } from 'svelte-i18n';

  type Item = { queue: NodeId; title: string; hint: string };
  let {
    node,
    nodes,
    onselect,
    onclose,
    children,
  }: { node: Item; nodes: Item[]; onselect: (id: NodeId) => void; onclose: () => void; children: Snippet } = $props();
  let close: HTMLButtonElement;
  onMount(() => {
    const opener = document.activeElement;
    close.focus({ preventScroll: true });
    return () => {
      if (opener instanceof HTMLElement) opener.focus({ preventScroll: true });
    };
  });
</script>

<svelte:window
  onkeydown={(event) => {
    if (event.key === 'Escape' && !event.defaultPrevented && !document.querySelector('dialog[open]')) onclose();
  }}
/>
<aside
  aria-label={node.title}
  class="absolute inset-y-0 right-0 z-10 w-full max-w-104 overflow-y-auto overscroll-contain border-l border-gray-200 bg-white text-sm shadow-xl dark:border-gray-700 dark:bg-immich-dark-bg"
>
  <div
    class="sticky top-0 z-10 flex items-center justify-between border-b border-gray-200 bg-inherit px-4 py-3 dark:border-gray-700"
  >
    <h3 class="text-lg font-semibold">{node.title}</h3>
    <button
      type="button"
      bind:this={close}
      aria-label={$t('close')}
      onclick={onclose}
      class="rounded-full p-2 hover:bg-gray-100 dark:hover:bg-gray-700"><Icon icon={mdiClose} size="20" /></button
    >
  </div>
  <div class="space-y-4 p-4">
    <p class="text-gray-600 dark:text-gray-300">{node.hint}</p>
    {#each ['up', 'down'] as direction (direction)}
      {const related = $derived(
        nodes.filter((other) =>
          pipelineEdges.some((edge) =>
            direction === 'up'
              ? edge.to === node.queue && edge.from === other.queue
              : edge.from === node.queue && edge.to === other.queue,
          ),
        ),
      )}
      {#if related.length}
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-xs text-gray-500 dark:text-gray-300"
            >{$t(direction === 'up' ? 'pipeline.up' : 'pipeline.down')}</span
          >
          {#each related as item (item.queue)}
            <button
              type="button"
              class="rounded-full bg-primary/10 px-3 py-1 text-xs text-primary"
              onclick={() => onselect(item.queue)}>{item.title}</button
            >
          {/each}
        </div>
      {/if}
    {/each}
    {@render children()}
  </div>
</aside>

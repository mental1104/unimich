<script lang="ts">
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { moveCard, orderCards } from '#lib/utils/card-order.ts';
  import { Button } from '@immich/ui';
  import type { Snippet } from 'svelte';
  import { t } from 'svelte-i18n';

  let {
    categoryId,
    categories = [],
    selectCategory,
    children,
  }: {
    categoryId: string;
    categories?: { id: string; name: string }[];
    selectCategory: (id: string) => void;
    children?: Snippet;
  } = $props();

  const preferences = $derived(browsePreferences('albums'));
  let order = $derived(preferences.read('categoryOrder')?.split(',') ?? []);
  const sorted = $derived(orderCards(categories, order));
  let dragging = $state('');
  let marker = $state<{ id: string; after: boolean }>();

  function resetDrag() {
    dragging = '';
    marker = undefined;
  }

  function move(id: string, target: string, after: boolean) {
    if (!id || !target || id === target) return;
    const ids = sorted.map((category) => category.id);
    const next = moveCard(ids, ids, id, target, after ? 'after' : 'before');
    if (next.indexOf(id) === ids.indexOf(id)) return;
    order = next;
    preferences.save('categoryOrder', next.join(','));
  }

  function preview(event: DragEvent, id: string) {
    if (!dragging || dragging === id || !(event.currentTarget instanceof HTMLElement)) return;
    event.preventDefault();
    const { left, width } = event.currentTarget.getBoundingClientRect();
    const x = (event.clientX - left) / width;
    const forward = sorted.findIndex((item) => item.id === dragging) < sorted.findIndex((item) => item.id === id);
    marker = { id, after: x > 0.55 || (x >= 0.45 && forward) };
  }
</script>

<nav class="flex flex-wrap items-center gap-2 border-b p-3" aria-label={$t('album_categories')}>
  <Button
    size="small"
    variant={categoryId === '' ? 'filled' : 'ghost'}
    aria-pressed={categoryId === ''}
    data-album-category=""
    onclick={() => selectCategory('')}>{$t('album_category_default')}</Button
  >
  {#each sorted as category, index (category.id)}
    <Button
      size="small"
      variant={categoryId === category.id ? 'filled' : 'ghost'}
      aria-pressed={categoryId === category.id}
      data-album-category={category.id}
      draggable={sorted.length > 1}
      aria-keyshortcuts="Alt+ArrowLeft Alt+ArrowRight"
      class={sorted.length > 1 ? 'cursor-grab active:cursor-grabbing' : ''}
      style={dragging === category.id
        ? 'opacity:0.5'
        : marker?.id === category.id
          ? marker.after
            ? 'box-shadow:4px 0 #4285ed'
            : 'box-shadow:-4px 0 #4285ed'
          : ''}
      ondragstart={(event: DragEvent) => {
        if (!event.dataTransfer) return;
        event.dataTransfer.setData('application/x-unimich-album-category', category.id);
        event.dataTransfer.effectAllowed = 'move';
        dragging = category.id;
      }}
      ondragover={(event: DragEvent) => preview(event, category.id)}
      ondragleave={() => {
        if (marker?.id === category.id) marker = undefined;
      }}
      ondragend={resetDrag}
      ondrop={(event: DragEvent) => {
        if (!dragging) return;
        event.preventDefault();
        if (marker?.id === category.id) move(dragging, category.id, marker.after);
        resetDrag();
      }}
      onkeydown={(event: KeyboardEvent) => {
        if (!event.altKey || !['ArrowLeft', 'ArrowRight'].includes(event.key)) return;
        event.preventDefault();
        const right = event.key === 'ArrowRight';
        const neighbor = sorted[index + (right ? 1 : -1)];
        if (neighbor) move(category.id, neighbor.id, right);
      }}
      onclick={() => selectCategory(category.id)}>{category.name}</Button
    >
  {/each}
  <div class="grow"></div>
  {@render children?.()}
</nav>

<script lang="ts">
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
</script>

<nav class="flex flex-wrap items-center gap-2 border-b p-3" aria-label={$t('album_categories')}>
  <Button
    size="small"
    variant={categoryId === '' ? 'filled' : 'ghost'}
    aria-pressed={categoryId === ''}
    data-album-category=""
    onclick={() => selectCategory('')}>{$t('album_category_default')}</Button
  >
  {#each categories as category (category.id)}
    <Button
      size="small"
      variant={categoryId === category.id ? 'filled' : 'ghost'}
      aria-pressed={categoryId === category.id}
      data-album-category={category.id}
      onclick={() => selectCategory(category.id)}>{category.name}</Button
    >
  {/each}
  <div class="grow"></div>
  {@render children?.()}
</nav>

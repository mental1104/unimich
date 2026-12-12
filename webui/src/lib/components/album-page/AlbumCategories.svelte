<script lang="ts">
  import { Route } from '#lib/route.ts';
  import { Button } from '@immich/ui';
  import { mdiImageAutoAdjust } from '@mdi/js';
  import type { Snippet } from 'svelte';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';

  let {
    categoryId = null,
    categories = [],
    smart = false,
    selectCategory,
    children,
  }: {
    categoryId?: string | null;
    categories?: { id: string; name: string }[];
    smart?: boolean;
    selectCategory: (id: string | null) => void;
    children?: Snippet;
  } = $props();
</script>

<nav class="flex flex-wrap items-center gap-2 border-b p-3" aria-label={$t('album_categories')}>
  <Button
    size="small"
    variant={!smart && categoryId === null ? 'filled' : 'ghost'}
    aria-pressed={!smart && categoryId === null}
    onclick={() => selectCategory(null)}>{$t('all_albums')}</Button
  >
  <Button
    size="small"
    variant={!smart && categoryId === '' ? 'filled' : 'ghost'}
    aria-pressed={!smart && categoryId === ''}
    onclick={() => selectCategory('')}>{$t('album_category_default')}</Button
  >
  {#each categories as category (category.id)}
    <Button
      size="small"
      variant={!smart && categoryId === category.id ? 'filled' : 'ghost'}
      aria-pressed={!smart && categoryId === category.id}
      onclick={() => selectCategory(category.id)}>{category.name}</Button
    >
  {/each}
  <Button
    size="small"
    leadingIcon={mdiImageAutoAdjust}
    variant={smart ? 'filled' : 'ghost'}
    aria-pressed={smart}
    onclick={() => goto(Route.savedSearches())}>{$t('saved_searches')}</Button
  >
  <div class="grow"></div>
  {@render children?.()}
</nav>

<script lang="ts">
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getUniqueOriginalPathsQuery } from '#lib/queries/view.query.ts';
  import { Button } from '@immich/ui';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  const query = createQuery(getUniqueOriginalPathsQuery, () => queryClient);
  const listId = $props.id();
  let rule = $derived(searchManager.filter.directory);
  let path = $state(rule?.path ?? '');
  let recursive = $state(rule?.recursive ?? true);
  let accepted = $state(JSON.stringify(rule));
  let error = $state('');
  let input = $state<HTMLInputElement>();
  $effect(() => {
    const snapshot = JSON.stringify(rule);
    if (snapshot !== accepted) {
      accepted = snapshot;
      path = rule?.path ?? '';
      recursive = rule?.recursive ?? recursive;
      error = '';
      input?.setCustomValidity('');
    }
  });
  function update() {
    const value = path.trim();
    error =
      value &&
      (!value.startsWith('/') ||
        value.length > 4096 ||
        value.includes('\0') ||
        value.split('/').some((part) => part === '.' || part === '..'))
        ? $t('search_directory_invalid')
        : '';
    input?.setCustomValidity(error);
    if (error) return;
    const next = value ? { path: value === '/' ? '/' : value.replace(/\/+$/, ''), recursive } : undefined;
    accepted = JSON.stringify(next);
    searchManager.filter.directory = next;
  }
</script>

<div class="space-y-3">
  <p class="text-sm text-immich-fg/60 dark:text-immich-dark-fg/60">{$t('search_directory_hint')}</p>
  <label class="block text-sm"
    ><span class="mb-1 block">{$t('search_directory_path')}</span>
    <input
      bind:this={input}
      type="text"
      list={listId}
      value={path}
      aria-invalid={Boolean(error)}
      autocomplete="off"
      class="min-h-10 w-full min-w-0 rounded-lg border border-light-300 bg-transparent px-3 text-sm dark:border-dark-500"
      placeholder={$t('search_directory_example')}
      oninput={(event) => {
        path = event.currentTarget.value;
        update();
      }}
      onkeydown={(event) => {
        if (event.key === 'Enter') event.preventDefault();
      }}
    />
  </label>
  <datalist id={listId}
    >{#each query.data ?? [] as value (value)}<option {value}></option>{/each}</datalist
  >
  <label class="flex items-center gap-2 text-sm"
    ><input
      type="checkbox"
      checked={recursive}
      onchange={(event) => {
        recursive = event.currentTarget.checked;
        update();
      }}
    />{$t('search_directory_recursive')}</label
  >
  {#if query.isPending}<p role="status" class="text-xs">{$t('loading')}</p>{/if}
  {#if query.isError}<div class="flex items-center gap-2 text-xs">
      <span>{$t('search_directory_load_error')}</span><Button
        size="small"
        variant="ghost"
        onclick={() => query.refetch()}>{$t('retry')}</Button
      >
    </div>{/if}
  {#if error}<p role="alert" class="text-sm text-red-600">{error}</p>{/if}
  <p class="text-xs text-immich-fg/50 dark:text-immich-dark-fg/50">{$t('search_directory_boundary')}</p>
</div>

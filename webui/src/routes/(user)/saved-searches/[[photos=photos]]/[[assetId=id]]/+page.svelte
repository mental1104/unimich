<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SavedSearchOverview from '#lib/components/search/SavedSearchOverview.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import {
    getSearchCatalogQuery,
    searchFolderMoveMutation,
    searchPresetCoverMutation,
  } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { Button, modalManager } from '@immich/ui';
  import { mdiArrowDown, mdiArrowLeft, mdiArrowUp, mdiPencilOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';

  const catalog = createQuery(getSearchCatalogQuery, () => queryClient);
  const requestedId = $derived(page.url.searchParams.get('ruleId'));
  const requestedFolderId = $derived(page.url.searchParams.get('folderId'));
  const folder = $derived(
    !requestedId && requestedFolderId ? catalog.data?.folders.find((item) => item.id === requestedFolderId) : undefined,
  );
  const folderIndex = $derived(catalog.data?.folders.findIndex((item) => item.id === folder?.id) ?? -1);
  let sortingFolder = $state(false);
  async function moveFolder(down: boolean) {
    if (!folder || sortingFolder) return;
    const folders = catalog.data?.folders ?? [];
    if ((!down && folderIndex <= 0) || (down && folderIndex >= folders.length - 1)) return;
    sortingFolder = true;
    try {
      await executeMutation(searchFolderMoveMutation, [
        { id: folder.id, beforeId: down ? (folders[folderIndex + 2]?.id ?? null) : folders[folderIndex - 1].id },
      ]);
    } finally {
      sortingFolder = false;
    }
  }
  const preset = $derived(requestedId ? catalog.data?.presets.find(({ id }) => id === requestedId) : undefined);
  let selectingCover = $state(false);
  let savingCover = $state(false);
  $effect(() => {
    // eslint-disable-next-line @typescript-eslint/no-unused-expressions
    requestedId;
    selectingCover = false;
  });
  async function setCover(assetId: string | null) {
    if (!preset || savingCover) return;
    savingCover = true;
    try {
      await executeMutation(searchPresetCoverMutation, [{ id: preset.id, assetId }]);
      selectingCover = false;
    } finally {
      savingCover = false;
    }
  }
  const searchTerms = $derived(preset ? getSearchPresetQuery(preset.conditions) : undefined);

  /** @returns 只有编辑弹框展示规则明细；保存后刷新照片，删除后打开剩余规则。取消保留原页面。 */
  async function edit() {
    if (!preset) return;
    const id = await modalManager.show(SavedSearchEditor, { preset, folders: catalog.data?.folders ?? [] });
    if (id === null) await goto(Route.savedSearches());
  }
</script>

<UserPageLayout truncateTitle={!!folder} title={preset?.name ?? $t('albums')}>
  {#snippet buttons()}
    {#if preset}<Button
        size="small"
        variant="ghost"
        leadingIcon={mdiArrowLeft}
        onclick={() => goto(Route.savedSearches({ folderId: preset?.folderId ?? undefined }))}
        >{$t('saved_searches')}</Button
      >{/if}
    {#if folder}
      <div class="flex shrink-0 items-center gap-1">
        <Button
          size="small"
          variant="ghost"
          leadingIcon={mdiArrowUp}
          aria-label={$t('saved_searches_folder_up')}
          title={$t('saved_searches_folder_up')}
          disabled={sortingFolder || folderIndex <= 0}
          onclick={() => moveFolder(false)}
          ><span class="hidden md:inline">{$t('saved_searches_folder_up')}</span></Button
        >
        <Button
          size="small"
          variant="ghost"
          leadingIcon={mdiArrowDown}
          aria-label={$t('saved_searches_folder_down')}
          title={$t('saved_searches_folder_down')}
          disabled={sortingFolder || folderIndex >= (catalog.data?.folders.length ?? 0) - 1}
          onclick={() => moveFolder(true)}
          ><span class="hidden md:inline">{$t('saved_searches_folder_down')}</span></Button
        >
      </div>
    {/if}
    {#if preset}
      {#if selectingCover}<Button
          size="small"
          variant="ghost"
          disabled={savingCover}
          onclick={() => (selectingCover = false)}>{$t('cancel')}</Button
        >
      {:else}<Button size="small" variant="ghost" onclick={() => (selectingCover = true)}
          >{$t('saved_searches_select_cover')}</Button
        >
        {#if preset.coverAssetId}<Button
            size="small"
            variant="ghost"
            disabled={savingCover}
            onclick={() => setCover(null)}>{$t('saved_searches_auto_cover')}</Button
          >{/if}
      {/if}
      <Button size="small" variant="ghost" leadingIcon={mdiPencilOutline} onclick={edit}>{$t('edit')}</Button>{/if}
  {/snippet}
  {#if catalog.isPending}<p role="status" class="p-8 text-sm">{$t('loading')}</p>
  {:else if catalog.isError}<div class="p-8"><Button onclick={() => catalog.refetch()}>{$t('retry')}</Button></div>
  {:else if !requestedId && requestedFolderId && requestedFolderId !== 'ungrouped' && !folder}<div class="p-8">
      <p class="mb-4 text-sm">{$t('saved_searches_folder_missing')}</p>
      <Button onclick={() => goto(Route.savedSearches())}>{$t('saved_searches')}</Button>
    </div>
  {:else if !requestedId && catalog.data}<SavedSearchOverview
      catalog={catalog.data}
      folderId={requestedFolderId === 'ungrouped' ? '' : (requestedFolderId ?? undefined)}
    />
  {:else if preset && searchTerms}
    {#if selectingCover}<p role="status" class="px-6 py-3 text-sm">{$t('saved_searches_cover_hint')}</p>{/if}
    {#key `${preset.id}:${JSON.stringify(preset.conditions)}`}
      <SearchResults
        embedded
        {searchTerms}
        onAssetClick={selectingCover
          ? (asset) => {
              handlePromiseError(setCover(asset.id));
            }
          : undefined}
      />
    {/key}
  {:else}<p class="p-8 text-sm opacity-60">{$t('saved_searches_select_rule')}</p>{/if}
</UserPageLayout>

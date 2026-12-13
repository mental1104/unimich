<script lang="ts">
  import AlbumBrowseToolbar from '#lib/components/album-page/AlbumBrowseToolbar.svelte';
  import { albumBrowse } from '#lib/components/album-page/album-browse.svelte.ts';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import { getSearchCatalogQuery, searchPresetCoverMutation } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { withAlbumScope } from '#lib/utils/album-navigation.ts';
  import { Button, modalManager } from '@immich/ui';
  import { mdiArrowLeft, mdiPencilOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';

  const catalog = createQuery(getSearchCatalogQuery, () => queryClient);
  const requestedId = $derived(page.url.searchParams.get('ruleId'));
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
  const browse = $derived(preset ? albumBrowse('smart:' + preset.id, preset.conditions) : undefined);
  let refresh = $state(0);
  const searchTerms = $derived(
    preset && browse
      ? {
          ...getSearchPresetQuery(preset.conditions),
          forkAlbumBrowse: { ...browse.query, order: browse.sorting.value, shuffleSeed: browse.sorting.seed },
        }
      : undefined,
  );

  /** @returns 只有编辑弹框展示规则明细；保存后刷新照片，删除后打开剩余规则。取消保留原页面。 */
  async function edit() {
    if (!preset) return;
    const id = await modalManager.show(SavedSearchEditor, { preset, folders: catalog.data?.folders ?? [] });
    if (id === null) await goto(withAlbumScope(Route.albums(), page.url));
  }
</script>

<UserPageLayout truncateTitle title={preset?.name ?? $t('albums')}>
  {#snippet buttons()}
    <div class="flex max-w-[70%] min-w-0 shrink-0 items-center gap-1 overflow-x-auto whitespace-nowrap *:shrink-0">
      {#if preset}<Button
          size="small"
          variant="ghost"
          leadingIcon={mdiArrowLeft}
          onclick={() => goto(withAlbumScope(Route.albums(), page.url))}>{$t('albums')}</Button
        >{/if}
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
    </div>{/snippet}
  {#if catalog.isPending}<p role="status" class="p-8 text-sm">{$t('loading')}</p>
  {:else if catalog.isError}<div class="p-8"><Button onclick={() => catalog.refetch()}>{$t('retry')}</Button></div>
  {:else if preset && searchTerms && browse}
    <div class="sticky top-0 z-10 bg-white dark:bg-immich-dark-bg">
      <AlbumBrowseToolbar {browse} refresh={() => refresh++} />
    </div>
    {#if selectingCover}<p role="status" class="px-6 py-3 text-sm">{$t('saved_searches_cover_hint')}</p>{/if}
    {#key `${preset.id}:${JSON.stringify(searchTerms)}:${refresh}`}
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

<script lang="ts">
  import SmartVisibilityToggle from '#lib/components/SmartVisibilityToggle.svelte';
  import AlbumBrowseToolbar from '#lib/components/album-page/AlbumBrowseToolbar.svelte';
  import { albumBrowse } from '#lib/components/album-page/album-browse.svelte.ts';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import { getSearchPresetQuery } from '#lib/managers/search-manager.svelte.ts';
  import AlbumOptionsModal from '#lib/modals/AlbumOptionsModal.svelte';
  import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
  import { albumsQueryKey, getAllAlbumsQuery } from '#lib/queries/album.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import { personExclusionIds } from '#lib/queries/people-preferences.ts';
  import { getSearchCatalogQuery, searchPresetCoverMutation } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { withAlbumScope } from '#lib/utils/album-navigation.ts';
  import { getBaseUrl } from '@immich/sdk';
  import { Button, modalManager, toastManager } from '@immich/ui';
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
    selectingCover = page.url.searchParams.get('selectCover') === '1';
  });
  function finishCoverSelection() {
    selectingCover = false;
    if (page.url.searchParams.has('selectCover')) {
      const url = new URL(page.url.href);
      url.searchParams.delete('selectCover');
      handlePromiseError(goto(url, { replaceState: true }));
    }
  }
  async function setCover(assetId: string | null) {
    if (!preset || savingCover) return;
    savingCover = true;
    try {
      await executeMutation(searchPresetCoverMutation, [{ id: preset.id, assetId }]);
      toastManager.primary($t('album_cover_updated'));
      finishCoverSelection();
    } finally {
      savingCover = false;
    }
  }
  let sharing = $state(false);
  let shareError = $state(false);
  const unsupported = $derived(
    preset?.conditions.query ||
      preset?.conditions.queryAssetId ||
      preset?.conditions.albumStatus ||
      preset?.conditions.isArchive,
  );
  async function share() {
    const rule = preset;
    if (!rule || sharing) return;
    sharing = true;
    shareError = false;
    try {
      let id = rule.sharedAlbumId;
      if (!id) {
        const response = await fetch(getBaseUrl() + '/fork/search-presets/' + rule.id + '/share', {
          method: 'POST',
          credentials: 'include',
        });
        if (!response.ok) throw new Error('Share failed');
        const result = await response.json();
        id = result.albumId;
        await catalog.refetch();
      }
      await queryClient.invalidateQueries({ queryKey: albumsQueryKey });
      const list = await queryClient.fetchQuery(getAllAlbumsQuery());
      const album = list.find((item) => item.id === id);
      if (!album) throw new Error('Album missing');
      if (requestedId === rule.id) await modalManager.show(AlbumOptionsModal, { album, smartPresetId: rule.id });
    } catch {
      shareError = true;
    } finally {
      sharing = false;
    }
  }
  const browse = $derived(preset ? albumBrowse('smart:' + preset.id, preset.conditions) : undefined);
  let refresh = $state(0);
  const searchTerms = $derived(
    preset && browse
      ? {
          ...getSearchPresetQuery(preset.conditions, personExclusionIds()),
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
        {#key preset.id}<SmartVisibilityToggle {preset} />{/key}{#if selectingCover}<Button
            size="small"
            variant="ghost"
            disabled={savingCover}
            onclick={finishCoverSelection}>{$t('cancel')}</Button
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
        <Button
          size="small"
          variant="ghost"
          disabled={sharing || (!preset.sharedAlbumId && Boolean(unsupported))}
          title={$t(unsupported ? 'smart_share_unsupported' : 'smart_share_hint')}
          onclick={share}>{$t(preset.sharedAlbumId ? 'smart_share_manage' : 'share')}</Button
        >
        {#if preset.sharedAlbumId}<Button
            size="small"
            variant="ghost"
            href={Route.viewAlbum({ id: preset.sharedAlbumId })}>{$t('smart_share_view')}</Button
          >{/if}
        <Button size="small" variant="ghost" leadingIcon={mdiPencilOutline} onclick={edit}>{$t('edit')}</Button>{/if}
    </div>{/snippet}
  {#if shareError}<p class="p-3 text-red-500" role="alert">{$t('smart_share_error')}</p>{/if}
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
        square={browse.layout.square}
        {searchTerms}
        onSetCover={setCover}
        onAssetClick={selectingCover
          ? (asset) => {
              handlePromiseError(setCover(asset.id));
            }
          : undefined}
      />
    {/key}
  {:else}<p class="p-8 text-sm opacity-60">{$t('saved_searches_select_rule')}</p>{/if}
</UserPageLayout>

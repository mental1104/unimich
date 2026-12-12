<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import AlbumEditModal from '#lib/modals/AlbumEditModal.svelte';
  import { getAllAlbumsQuery } from '#lib/queries/album.query.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getSearchCatalogQuery } from '#lib/queries/search-preset.query.ts';
  import { Route } from '#lib/route.ts';
  import { isAlbumEditor } from '#lib/services/album.service.ts';
  import { recentAlbumVisits } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { smartEntries } from '#lib/utils/album-directory.ts';
  import { Icon, modalManager } from '@immich/ui';
  import { mdiImageSearchOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  const visits = $derived($recentAlbumVisits[authManager.user.id] ?? []);
  const catalog = createQuery(
    () => ({ ...getSearchCatalogQuery(), enabled: visits.some((id) => id.startsWith('smart:')) }),
    () => queryClient,
  );
  const query = createQuery(getAllAlbumsQuery, () => queryClient);
  const albums = $derived.by(() => {
    const regular = query.data ?? [];
    const available = new Map([...regular, ...smartEntries(catalog.data)].map((a) => [a.id, a]));
    const recent = visits.map((id) => available.get(id)).filter((a) => a !== undefined);
    return recent.length > 0
      ? recent
      : [...regular].sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt)).slice(0, 3);
  });
</script>

{#if albums.length}<div class="ps-9 pt-1 text-xs font-semibold text-immich-fg/65 dark:text-immich-dark-fg/65">
    {$t('recent')}
  </div>{/if}
{#each albums as album (album.id)}
  {#if 'preset' in album}
    <a
      class="flex items-center gap-3 rounded-e-full py-2 ps-9 pe-2 hover:bg-subtle hover:text-primary"
      href={Route.savedSearches({ ruleId: album.preset.id })}
    >
      <Icon icon={mdiImageSearchOutline} size="22" class="shrink-0 text-primary" /><span
        class="min-w-0 text-sm wrap-anywhere">{album.albumName}</span
      ></a
    >
  {:else}
    <a
      href={Route.viewAlbum(album)}
      title={album.albumName}
      oncontextmenu={(event) => {
        if (album.albumUsers.length === 0 || !isAlbumEditor(album)) return;
        event.preventDefault();
        event.stopPropagation();
        void modalManager.show(AlbumEditModal, { album });
      }}
      class="flex items-center gap-3 rounded-e-full py-2 ps-9 pe-2 hover:bg-subtle hover:text-primary"
    >
      <div>
        <div
          class="size-6 rounded-sm bg-gray-200 bg-cover dark:bg-gray-600"
          style={album.albumThumbnailAssetId
            ? `background-image:url('${getAssetMediaUrl({ id: album.albumThumbnailAssetId })}')`
            : ''}
        ></div>
      </div>
      <div class="min-w-0 text-sm wrap-anywhere">
        {album.albumName}
      </div>
    </a>
  {/if}{/each}

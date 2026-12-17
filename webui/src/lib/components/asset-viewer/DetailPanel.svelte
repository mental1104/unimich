<script lang="ts">
  import DetailPanelDate from '#lib/components/asset-viewer/DetailPanelDate.svelte';
  import DetailPanelDescription from '#lib/components/asset-viewer/DetailPanelDescription.svelte';
  import DetailPanelLocation from '#lib/components/asset-viewer/DetailPanelLocation.svelte';
  import DetailPanelPeople from '#lib/components/asset-viewer/DetailPanelPeople.svelte';
  import DetailPanelRating from '#lib/components/asset-viewer/DetailPanelStarRating.svelte';
  import DetailPanelTags from '#lib/components/asset-viewer/DetailPanelTags.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { getAlbumsByAssetQuery } from '#lib/queries/album.query.ts';
  import { Route } from '#lib/route.ts';
  import { faceManager } from '#lib/stores/face.svelte.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl, truncateMiddle } from '#lib/utils.ts';
  import { getDimensions } from '#lib/utils/asset-utils.ts';
  import { getByteUnitString } from '#lib/utils/byte-units.ts';
  import { getCameraName } from '#lib/utils/camera-utils.ts';
  import type { PhotoExif } from '#lib/utils/photo-review.ts';
  import { getParentPath } from '#lib/utils/tree-utils.ts';
  import { AssetMediaSize, getAssetInfo, type AlbumResponseDto, type AssetResponseDto } from '@immich/sdk';
  import { Icon, IconButton, Text } from '@immich/ui';
  import { mdiCamera, mdiClose, mdiImageOutline, mdiInformationOutline, mdiSourceBranch } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';
  import { slide } from 'svelte/transition';
  import PersonSidePanel from '../faces-page/PersonSidePanel.svelte';
  import UserAvatar from '../shared-components/UserAvatar.svelte';
  import AlbumListItemDetails from './AlbumListItemDetails.svelte';
  import PhotoReview from './PhotoReview.svelte';
  import type { PhotoReviewSession } from './photo-review.svelte.ts';

  interface Props {
    tab?: 'info' | 'shoot';
    versionsOpen?: boolean;
    onVersions?: () => void;
    asset: AssetResponseDto;
    review: PhotoReviewSession;
    photoExif?: PhotoExif;
    currentAlbum?: AlbumResponseDto | null;
  }

  let {
    tab = $bindable('info'),
    versionsOpen,
    onVersions,
    asset,
    review,
    photoExif,
    currentAlbum = null,
  }: Props = $props();

  const active = $derived(tab === 'shoot' && !photoExif ? 'info' : tab);
  const tabStyle =
    'rounded-lg px-2 py-2 text-sm font-medium text-gray-600 hover:bg-gray-100 aria-pressed:bg-primary/10 aria-pressed:text-primary dark:text-gray-300 dark:hover:bg-white/10';
  let isOwner = $derived(authManager.authenticated && authManager.user.id === asset.ownerId);
  let previousId: string | undefined = $state();
  let previousRoute = $derived(currentAlbum?.id ? Route.viewAlbum(currentAlbum) : Route.photos());

  const albumsQuery = createQuery(() => ({
    ...getAlbumsByAssetQuery(asset.id),
    enabled: !authManager.isSharedLink,
  }));
  const albums = $derived(albumsQuery.data ?? []);

  $effect(() => {
    if (!previousId) {
      previousId = asset.id;
      return;
    }

    if (asset.id === previousId) {
      return;
    }

    assetViewerManager.closeEditFacesPanel();
    previousId = asset.id;
  });

  const getMegapixel = (width: number, height: number): number | undefined => {
    const megapixel = Math.round((height * width) / 1_000_000);

    if (megapixel) {
      return megapixel;
    }

    return undefined;
  };

  const handleRefreshPeople = async () => {
    asset = await getAssetInfo({ id: asset.id });
    assetViewerManager.closeEditFacesPanel();
    faceManager.clear();
    await faceManager.getAssetFaces(asset.id);
  };

  const getAssetFolderHref = (asset: AssetResponseDto) => {
    // Remove the last part of the path to get the parent path
    return Route.folders({ path: getParentPath(asset.originalPath) });
  };

  onDestroy(() => {
    assetViewerManager.closeEditFacesPanel();
  });
</script>

{#if !assetViewerManager.isEditFacesPanelOpen}
  <div class="sticky top-0 z-10 flex items-center gap-1 border-b bg-light p-2 dark:bg-immich-dark-bg">
    <button type="button" class={tabStyle} aria-pressed={active === 'info'} onclick={() => (tab = 'info')}
      >{$t('info')}</button
    >
    {#if photoExif}<button
        type="button"
        data-testid="capture-tab"
        class={tabStyle}
        aria-pressed={active === 'shoot'}
        onclick={() => (tab = 'shoot')}>{$t('version_picker.shoot')}</button
      >{/if}
    <div class="grow"></div>
    {#if onVersions}
      <button
        type="button"
        class="rounded-full p-2 hover:bg-gray-100 aria-expanded:text-primary dark:hover:bg-white/10"
        data-testid="versions-tab"
        aria-label={$t('version_picker.versions')}
        title={$t('version_picker.tree')}
        aria-expanded={versionsOpen}
        aria-controls="version-panel"
        onclick={onVersions}><Icon icon={mdiSourceBranch} size="20" /></button
      >
    {/if}
    <IconButton
      icon={mdiClose}
      aria-label={$t('close')}
      onclick={() => assetViewerManager.closeDetailPanel()}
      shape="round"
      color="secondary"
      variant="ghost"
    />
  </div>
  {#if active === 'shoot'}
    <section class="px-5 py-3 dark:text-immich-dark-fg">
      {#if photoExif}
        {const exif = $derived(photoExif)}
        {#if exif.make || exif.model || exif.lensModel}
          <div class="flex gap-3 py-2.5">
            <div><Icon icon={mdiCamera} size="20" /></div>
            <div class="flex min-w-0 flex-col items-start gap-0.5 wrap-anywhere">
              {#if exif.make || exif.model}
                {const cameraName = $derived(getCameraName(exif.make, exif.model))}
                <a
                  href={Route.search({ make: exif.make ?? undefined, model: exif.model ?? undefined })}
                  title="{$t('search_for')} {cameraName}"
                  class="text-lg font-semibold tracking-tight hover:text-primary">{cameraName}</a
                >
              {/if}
              {#if exif.lensModel}
                <a
                  href={Route.search({ lensModel: exif.lensModel })}
                  title="{$t('search_for')} {exif.lensModel}"
                  class="text-[13px]/5 text-gray-600 hover:text-primary dark:text-gray-400 dark:hover:text-primary"
                  >{exif.lensModel}</a
                >
              {/if}
            </div>
          </div>
        {/if}
        {#key asset.id + ':' + asset.checksum + ':' + asset.thumbhash}
          <PhotoReview {asset} {exif} {review} {isOwner} />
        {/key}
      {/if}
    </section>
  {:else}
    <section class="relative p-2">
      {#if asset.isOffline}
        <section class="p-4">
          <div role="alert">
            <div class="rounded-t bg-red-500 px-4 py-2 font-bold text-white">
              {$t('asset_offline')}
            </div>
            <div class="border border-t-0 border-red-400 bg-red-100 px-4 py-3 text-red-700">
              <p>
                {#if authManager.authenticated && authManager.user.isAdmin}
                  {$t('admin.asset_offline_description')}
                {:else}
                  {$t('asset_offline_description')}
                {/if}
              </p>
            </div>
            <div class="rounded-b bg-red-500 px-4 py-2 text-sm text-white">
              <p>{asset.originalPath}</p>
            </div>
          </div>
        </section>
      {/if}

      <DetailPanelDescription {asset} {isOwner} />
      <DetailPanelRating {asset} {isOwner} />
      <DetailPanelPeople {asset} {isOwner} {previousRoute} />
      <div class="mx-4 mt-2 border-t border-gray-200 pt-3 text-sm dark:border-gray-700">
        {#if photoExif}
          <div class="mb-1">
            <Text size="small" color="muted">{$t('details')}</Text>
          </div>
        {:else}
          <Text size="small" color="muted">{$t('no_exif_info_available')}</Text>
        {/if}

        <DetailPanelDate {asset} />

        <div class="flex gap-3 py-2.5">
          <div><Icon icon={mdiImageOutline} size="20" /></div>

          <div class="min-w-0 flex-1">
            <div class="flex place-items-start justify-between gap-2 break-all whitespace-pre-wrap">
              <Text title={asset.originalFileName}>{truncateMiddle(asset.originalFileName)}</Text>
              {#if isOwner}
                <IconButton
                  icon={mdiInformationOutline}
                  aria-label={$t('show_file_location')}
                  class="-my-1 shrink-0"
                  size="small"
                  shape="round"
                  color="secondary"
                  variant="ghost"
                  onclick={() => assetViewerManager.toggleAssetPath()}
                />
              {/if}
            </div>
            {#if assetViewerManager.isShowAssetPath}
              <p class="pb-2 text-xs break-all opacity-50 hover:text-primary" transition:slide={{ duration: 250 }}>
                <!-- eslint-disable-next-line svelte/no-navigation-without-resolve this is supposed to be treated as an absolute/external link -->
                <a href={getAssetFolderHref(asset)} title={$t('go_to_folder')} class="whitespace-pre-wrap">
                  {asset.originalPath}
                </a>
              </p>
            {/if}
            {#if (asset.exifInfo?.exifImageHeight && asset.exifInfo.exifImageWidth) || (asset.width && asset.height) || asset.exifInfo?.fileSizeInByte}
              <div class="flex flex-wrap gap-x-2 text-[13px]/5 text-gray-600 dark:text-gray-400">
                {#if asset.exifInfo?.exifImageHeight && asset.exifInfo.exifImageWidth}
                  {#if getMegapixel(asset.exifInfo.exifImageHeight, asset.exifInfo.exifImageWidth)}
                    <p>
                      {getMegapixel(asset.exifInfo.exifImageHeight, asset.exifInfo.exifImageWidth)} MP
                    </p>
                  {/if}
                  {const { width, height } = $derived(getDimensions(asset.exifInfo))}
                  <p>{width} × {height}</p>
                {:else if asset.width && asset.height}<p>{asset.width} × {asset.height}</p>
                {/if}
                {#if asset.exifInfo?.fileSizeInByte}
                  <p>{getByteUnitString(asset.exifInfo.fileSizeInByte, $locale)}</p>
                {/if}
              </div>
            {/if}
          </div>
        </div>

        <DetailPanelLocation {isOwner} {asset} />
      </div>
    </section>

    {#if currentAlbum && currentAlbum.albumUsers.length > 1 && asset.owner}
      <section class="mt-4 px-6 dark:text-immich-dark-fg">
        <Text size="small" color="muted">{$t('shared_by')}</Text>
        <div class="flex gap-4 pt-4">
          <div>
            <UserAvatar user={asset.owner} size="md" />
          </div>

          <div class="my-auto">
            <p>
              {asset.owner.name}
            </p>
          </div>
        </div>
      </section>
    {/if}

    {#if albums.length > 0}
      <section class="p-6 dark:text-immich-dark-fg">
        <div class="pb-4">
          <Text size="small" color="muted">{$t('appears_in')}</Text>
        </div>
        {#each albums as album (album.id)}
          <a href={Route.viewAlbum(album)}>
            <div class="flex items-center gap-4 pt-2 hover:cursor-pointer">
              <div>
                <img
                  alt={album.albumName}
                  class="size-12.5 rounded-sm object-cover"
                  src={album.albumThumbnailAssetId &&
                    getAssetMediaUrl({ id: album.albumThumbnailAssetId, size: AssetMediaSize.Preview })}
                  draggable="false"
                />
              </div>

              <div class="my-auto">
                <p class="dark:text-immich-dark-primary">{album.albumName}</p>
                <div class="flex flex-col gap-0 text-sm">
                  <div>
                    <AlbumListItemDetails {album} />
                  </div>
                </div>
              </div>
            </div>
          </a>
        {/each}
      </section>
    {/if}

    {#if authManager.authenticated && authManager.preferences.tags.enabled}
      <section class="relative px-2 pb-12 dark:bg-immich-dark-bg dark:text-immich-dark-fg">
        <DetailPanelTags {asset} {isOwner} />
      </section>
    {/if}
  {/if}
{/if}

{#if assetViewerManager.isEditFacesPanelOpen}
  <PersonSidePanel
    assetId={asset.id}
    assetType={asset.type}
    onClose={() => assetViewerManager.closeEditFacesPanel()}
    onRefresh={handleRefreshPeople}
  />
{/if}

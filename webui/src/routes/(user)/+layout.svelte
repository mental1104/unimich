<script lang="ts">
  import { assetCacheManager } from '#lib/managers/AssetCacheManager.svelte.ts';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { loadIgnoredPeople } from '#lib/queries/people-preferences.ts';
  import { showPhotoMenu } from '#lib/services/asset-context-menu.service.ts';
  import { timelineAction } from '#lib/services/asset.service.ts';
  import { toastManager } from '@immich/ui';
  import { mdiImageSearch } from '@mdi/js';
  import { onMount, type Snippet } from 'svelte';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import UploadCover from './DragAndDropUploadOverlay.svelte';

  onMount(() => {
    void loadIgnoredPeople();
  });

  interface Props {
    children?: Snippet;
  }

  let { children }: Props = $props();

  // $page.data.asset is loaded by route specific +page.ts loaders if that
  // route contains the assetId path.
  $effect.pre(() => {
    if (page.data.asset) {
      assetViewerManager.setAsset(page.data.asset);
    } else {
      assetViewerManager.showAssetViewer(false);
    }
    const asset = page.url.searchParams.get('at');
    assetViewerManager.gridScrollTarget = { at: asset };
  });

  // 探索、摄影和工具页直接渲染的照片没有图库菜单。仅接管同源资产图片，已有菜单优先。
  function onPhotoContext(event: MouseEvent) {
    if (
      event.defaultPrevented ||
      !authManager.authenticated ||
      authManager.isSharedLink ||
      assetViewerManager.isViewing ||
      !(event.target instanceof Element)
    )
      return;
    const image = event.target;
    const thumb = image.closest<HTMLElement>('[data-thumbnail-focus-container]');
    let id = thumb?.dataset.readonly ? thumb.dataset.asset : undefined;
    if (!thumb && image instanceof HTMLImageElement) {
      const url = new URL(image.currentSrc || image.src, location.href);
      if (url.origin !== location.origin) return;
      id = /^\/api\/assets\/([a-f0-9-]{36})\/(?:thumbnail|original)$/i.exec(url.pathname)?.[1];
    }
    if (!id) return;
    void showPhotoMenu(
      event,
      [
        {
          title: $t('view_in_timeline'),
          icon: mdiImageSearch,
          onAction: async () => {
            const asset = await assetCacheManager.getAsset({ id }).catch(() => null);
            const action = asset && timelineAction($t, asset);
            if (action?.$if()) await action.onAction();
            else toastManager.info($t('timeline_asset_unavailable'));
          },
        },
      ],
      $t('actions'),
    );
  }
</script>

<svelte:window oncontextmenu={onPhotoContext} />

<div class:display-none={assetViewerManager.isViewing}>
  {@render children?.()}
</div>
<UploadCover />

<style>
  :root {
    overscroll-behavior: none;
  }
  .display-none {
    display: none;
  }
</style>

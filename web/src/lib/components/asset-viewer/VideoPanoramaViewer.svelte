<script lang="ts">
  import SoftwarePanoramaVideoViewer from '#lib/components/asset-viewer/SoftwarePanoramaVideoViewer.svelte';
  import { getAssetPlaybackUrl, getAssetUrl } from '#lib/utils.ts';
  import type { AssetResponseDto } from '@immich/sdk';
  import { LoadingSpinner } from '@immich/ui';
  import { t } from 'svelte-i18n';
  import { fade } from 'svelte/transition';

  interface Props {
    asset: AssetResponseDto;
    assetId?: string;
    playOriginalVideo?: boolean;
    sourceUrl?: string;
    autoPlay?: boolean;
    onProgress?: (seconds: number, playing: boolean) => void;
  }

  const { asset, assetId, playOriginalVideo = false, sourceUrl, autoPlay = false, onProgress }: Props = $props();
  const playbackId = $derived(assetId ?? asset.id);
  const originalSource = $derived(getAssetUrl({ asset: { ...asset, id: playbackId }, forceOriginal: true })!);
  const playbackSource = $derived(
    sourceUrl ?? (playOriginalVideo ? originalSource : getAssetPlaybackUrl({ id: playbackId })),
  );
  let software = $state(false);

  /** @returns 当前浏览器可创建 WebGL 2 上下文时返回 true；探测上下文立即释放。 */
  function supportsWebGl2(): boolean {
    try {
      const context = document.createElement('canvas').getContext('webgl2');
      if (!context) return false;
      context.getExtension('WEBGL_lose_context')?.loseContext();
      return true;
    } catch {
      return false;
    }
  }

  /** @returns 图形上下文可用时加载原有查看器，否则直接使用软件透视视口。 */
  async function loadModules() {
    if (!supportsWebGl2()) return undefined;
    const [PhotoSphereViewer, adapter, videoPlugin] = await Promise.all([
      import('./PhotoSphereViewerAdapter.svelte').then((module) => module.default),
      import('./PanoramaVideoAdapter.ts').then((module) => module.PanoramaVideoAdapter),
      import('@photo-sphere-viewer/video-plugin').then((module) => module.VideoPlugin),
      import('@photo-sphere-viewer/video-plugin/index.css'),
    ]);
    return { PhotoSphereViewer, adapter, videoPlugin };
  }
  const modules = loadModules();
</script>

<div transition:fade={{ duration: 150 }} class="flex h-full place-content-center place-items-center select-none">
  {#await modules}
    <LoadingSpinner />
  {:then loaded}
    {#if !loaded || software}
      <SoftwarePanoramaVideoViewer
        sourceUrl={playbackSource}
        fallbackSource={sourceUrl ?? originalSource}
        {autoPlay}
        {onProgress}
      />
    {:else}
      <loaded.PhotoSphereViewer
        panorama={{
          source: playbackSource,
        }}
        originalPanorama={sourceUrl ? undefined : { source: originalSource }}
        plugins={[loaded.videoPlugin]}
        adapter={[loaded.adapter, { fallbackSource: sourceUrl ?? originalSource, autoplay: autoPlay, onProgress }]}
        onRendererUnavailable={() => {
          software = true;
        }}
        navbar
      />
    {/if}
  {:catch}
    {$t('errors.failed_to_load_asset')}
  {/await}
</div>

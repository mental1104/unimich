<script lang="ts">
  import ImageThumbnail from '#lib/components/assets/thumbnail/ImageThumbnail.svelte';
  import { ProjectionType } from '#lib/constants.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { panoramaThumbnailManager } from '#lib/managers/panorama-thumbnail-manager.svelte.ts';
  import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { getX5PanoramaIdsQuery } from '#lib/queries/search.query.ts';
  import { onMount } from 'svelte';
  import type { ClassValue } from 'svelte/elements';

  /** 仅负责完整全景候选的静态球形预览；卡片大小、点击和选择仍由Thumbnail管理。 */
  interface Props {
    asset: TimelineAsset;
    url: string;
    altText: string | undefined;
    widthStyle: string;
    heightStyle: string;
    curve?: boolean;
    class?: ClassValue;
    brokenAssetClass?: ClassValue;
    onComplete?: (errored: boolean) => void;
  }
  let {
    asset,
    url,
    altText,
    widthStyle,
    heightStyle,
    curve = false,
    class: imageClass,
    brokenAssetClass,
    onComplete,
  }: Props = $props();
  let container = $state<HTMLDivElement>();
  let visible = $state(false);
  let sphere = $state<string>();

  /** 只有实际进入视口的卡片才开始识别/投影；离开组件时撤销观察，不影响原有虚拟列表。 */
  onMount(() => {
    if (!container) return;
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
    });
    observer.observe(container);
    return () => observer.disconnect();
  });

  $effect(() => {
    const id = asset.id;
    const sourceUrl = url;
    const projection = asset.projectionType;
    const shared = authManager.isSharedLink;
    const authenticated = authManager.authenticated;
    const userId = authenticated ? authManager.user.id : '';
    const scope = shared ? JSON.stringify(authManager.params) : userId;
    sphere = undefined;
    if (!visible) return;
    let cancelled = false;
    /** 共享查询合并账号内候选；旧卡片结果只进入有限缓存，不覆盖切换后的资源。 */
    const initialize = async () => {
      try {
        let recognized = projection === ProjectionType.EQUIRECTANGULAR;
        if (!recognized && !projection && authenticated && !shared) {
          const ids = await queryClient.query(getX5PanoramaIdsQuery(userId));
          recognized = ids.includes(id);
        }
        if (!recognized || cancelled) return;
        const result = await panoramaThumbnailManager.get(sourceUrl, scope);
        if (!cancelled) sphere = result;
      } catch {
        // 预览增强失败时保留既有缩略图；不改变资产数据或阻止点击进入照片。
      }
    };
    void initialize();
    return () => {
      cancelled = true;
    };
  });
</script>

<div bind:this={container} class={['absolute', imageClass]} style:width={widthStyle} style:height={heightStyle}>
  {#if sphere}
    <img
      src={sphere}
      alt={altText ?? ''}
      draggable={false}
      data-testid="panorama-sphere-thumbnail"
      onload={() => onComplete?.(false)}
      onerror={() => (sphere = undefined)}
      class={['size-full bg-gray-300 object-contain dark:bg-gray-700', { 'rounded-xl': curve }]}
    />
  {:else}
    <ImageThumbnail {url} {altText} {widthStyle} {heightStyle} {curve} {brokenAssetClass} {onComplete} />
  {/if}
</div>

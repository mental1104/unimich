<script lang="ts">
  import Thumbhash from '#lib/components/Thumbhash.svelte';
  import { ProjectionType } from '#lib/constants.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { featureFlagsManager } from '#lib/managers/feature-flags-manager.svelte.ts';
  import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
  import { versionLabel } from '#lib/queries/photo-versions.svelte.ts';
  import { mediaQueryManager } from '#lib/stores/media-query-manager.svelte.ts';
  import { locale, playVideoThumbnailOnHover } from '#lib/stores/preferences.store.ts';
  import { getAssetHlsUrl, getAssetMediaUrl, getAssetPlaybackUrl } from '#lib/utils.ts';
  import { moveFocus } from '#lib/utils/focus-util.ts';
  import { currentUrlReplaceAssetId } from '#lib/utils/navigation.ts';
  import { getAltText } from '#lib/utils/thumbnail-util.ts';
  import { AssetMediaSize, AssetVisibility, type UserResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import {
    mdiArchiveArrowDownOutline,
    mdiCheckCircle,
    mdiFileGifBox,
    mdiFolderMultipleImage,
    mdiHeart,
    mdiImageMultipleOutline,
    mdiLayersOutline,
    mdiMagnifyPlusOutline,
    mdiMotionPauseOutline,
    mdiMotionPlayOutline,
    mdiRotate360,
  } from '@mdi/js';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import type { ClassValue } from 'svelte/elements';
  import { fade } from 'svelte/transition';
  import ImageThumbnail from './ImageThumbnail.svelte';
  import PanoramaThumbnail from './PanoramaThumbnail.svelte';
  import VideoThumbnail from './VideoThumbnail.svelte';

  interface Props {
    asset: TimelineAsset;
    groupIndex?: number;
    thumbnailSize?: number;
    thumbnailWidth?: number;
    thumbnailHeight?: number;
    selected?: boolean;
    selectionCandidate?: boolean;
    disabled?: boolean;
    disableLinkMouseOver?: boolean;
    readonly?: boolean;
    showArchiveIcon?: boolean;
    showStackedIcon?: boolean;
    located?: boolean;
    imageClass?: ClassValue;
    brokenAssetClass?: ClassValue;
    albumUsers?: UserResponseDto[];
    onClick?: (asset: TimelineAsset) => void;
    onPreview?: (asset: TimelineAsset) => void;
    onSelect?: (asset: TimelineAsset) => void;
    /** 普通管理图库可用Ctrl/Cmd增减选择及Shift范围选择；专用选择器保留原有点击语义。 */
    enableModifierSelection?: boolean;
    onMouseEvent?: (event: { isMouseOver: boolean; selectedGroupIndex: number }) => void;
    /** 右键命中的单张快照；回调负责决定是否替换浏览器菜单，不更改勾选状态。 */
    onContextMenu?: (event: MouseEvent, asset: TimelineAsset) => void;
    /** 点击外层徽标，仅展开或收起相似场景组。 */
    onSceneToggle?: () => void;
  }

  let {
    asset = $bindable(),
    groupIndex = 0,
    thumbnailSize = undefined,
    thumbnailWidth = undefined,
    thumbnailHeight = undefined,
    selected = false,
    selectionCandidate = false,
    disabled = false,
    disableLinkMouseOver = false,
    readonly = false,
    showArchiveIcon = false,
    showStackedIcon = true,
    albumUsers = [],
    onClick = undefined,
    onPreview = undefined,
    onSelect = undefined,
    enableModifierSelection = false,
    onMouseEvent = undefined,
    onContextMenu,
    onSceneToggle = undefined,
    located = false,
    imageClass = '',
    brokenAssetClass = '',
  }: Props = $props();

  let usingMobileDevice = $derived(mediaQueryManager.pointerCoarse);
  let element: HTMLElement | undefined = $state();
  let mouseOver = $state(false);
  let loaded = $state(false);
  let thumbError = $state(false);
  let skipFade = $state(false);

  // 2:1只筛选候选，组件还需投影元数据或受限相机规格确认；GIF与显式其他投影维持原显示。
  const panoramaCandidate = $derived(
    asset.isImage &&
      !asset.duration &&
      Math.abs(asset.ratio - 2) < 0.02 &&
      (!asset.projectionType || asset.projectionType === ProjectionType.EQUIRECTANGULAR),
  );

  /** @param errored 原缩略图是否读取失败；保留Thumbhash淡出与离屏跳过动画的原有语义。 */
  const completeThumbnail = (errored: boolean) => {
    const rect = element?.getBoundingClientRect();
    skipFade = !rect || rect.bottom < 0 || rect.top > window.innerHeight;
    loaded = true;
    thumbError = errored;
  };

  let width = $derived(thumbnailSize || thumbnailWidth || 235);
  let height = $derived(thumbnailSize || thumbnailHeight || 235);

  const versions = versionLabel(() =>
    showStackedIcon && asset.stack && asset.stack.assetCount > 1 ? asset.stack.id : undefined,
  );
  let assetOwner = $derived(albumUsers?.find((user) => user.id === asset.ownerId) ?? null);

  const onIconClickedHandler = (e?: MouseEvent) => {
    e?.stopPropagation();
    e?.preventDefault();
    if (!disabled) {
      onSelect?.($state.snapshot(asset));
    }
  };

  const callClickHandlers = () => {
    if (selected) {
      onIconClickedHandler();
      return;
    }
    onClick?.($state.snapshot(asset));
  };

  /** @param e 缩略图鼠标点击；管理图库的修饰键点击进入选择，其他场景保留新标签行为。 */
  const handleClick = (e: MouseEvent) => {
    if (enableModifierSelection && (e.ctrlKey || e.metaKey || e.shiftKey) && !readonly && !disabled && onSelect) {
      onIconClickedHandler(e);
      return;
    }
    if (e.ctrlKey || e.metaKey) {
      window.open(currentUrlReplaceAssetId(asset.id), '_blank');
      return;
    }

    e.stopPropagation();
    e.preventDefault();
    callClickHandlers();
  };

  const onMouseEnter = () => {
    if (usingMobileDevice) {
      return;
    }
    mouseOver = true;
    onMouseEvent?.({ isMouseOver: true, selectedGroupIndex: groupIndex });
  };

  const onMouseLeave = () => {
    mouseOver = false;
    onMouseEvent?.({ isMouseOver: false, selectedGroupIndex: groupIndex });
  };

  let timer: ReturnType<typeof setTimeout> | null = null;

  const preventContextMenu = (evt: Event) => evt.preventDefault();
  const disposeables: (() => void)[] = [];

  const clearLongPressTimer = () => {
    if (!timer) {
      return;
    }
    clearTimeout(timer);
    timer = null;
    for (const dispose of disposeables) {
      dispose();
    }
    disposeables.length = 0;
  };

  let startX: number = 0;
  let startY: number = 0;

  /** @param element 绑定的缩略图元素。 @param onLongPress 无修饰键主指针按住350ms后的回调。 @returns 卸载绑定监听器的清理对象；右键及修饰键选择不启动计时。 */
  function longPress(element: HTMLElement, { onLongPress }: { onLongPress: () => void }) {
    let didPress = false;
    /** @param evt 指针按下事件；仅普通主指针启动长按选择计时。 */
    const start = (evt: PointerEvent) => {
      // 右键和中键只执行自身操作，不能启动350ms后的长按选择。
      if (evt.button !== 0 || (enableModifierSelection && (evt.ctrlKey || evt.metaKey || evt.shiftKey))) return;
      startX = evt.clientX;
      startY = evt.clientY;
      didPress = false;
      // 350ms for longpress. For reference: iOS uses 500ms for default long press, or 200ms for fast long press.
      timer = setTimeout(() => {
        onLongPress();
        element.addEventListener('contextmenu', preventContextMenu, { once: true });
        disposeables.push(() => element.removeEventListener('contextmenu', preventContextMenu));
        didPress = true;
      }, 350);
    };
    const click = (e: MouseEvent) => {
      if (!didPress) {
        return;
      }
      e.stopPropagation();
      e.preventDefault();
    };
    element.addEventListener('click', click);
    element.addEventListener('pointerdown', start, { capture: true });
    element.addEventListener('pointerup', clearLongPressTimer, { capture: true, passive: true });
    return {
      destroy: () => {
        element.removeEventListener('click', click);
        element.removeEventListener('pointerdown', start, true);
        element.removeEventListener('pointerup', clearLongPressTimer, true);
      },
    };
  }
  function moveHandler(e: PointerEvent) {
    if (Math.abs(startX - e.clientX) >= 10 || Math.abs(startY - e.clientY) >= 10) {
      clearLongPressTimer();
    }
  }
  onMount(() => {
    document.addEventListener('scroll', clearLongPressTimer, { capture: true, passive: true });
    document.addEventListener('wheel', clearLongPressTimer, { capture: true, passive: true });
    document.addEventListener('contextmenu', clearLongPressTimer, { capture: true, passive: true });
    document.addEventListener('pointermove', moveHandler, { capture: true, passive: true });
    return () => {
      document.removeEventListener('scroll', clearLongPressTimer, true);
      document.removeEventListener('wheel', clearLongPressTimer, true);
      document.removeEventListener('contextmenu', clearLongPressTimer, true);
      document.removeEventListener('pointermove', moveHandler, true);
    };
  });
  const backgroundColorClass = $derived.by(() => {
    if (loaded && !selected) {
      return 'bg-transparent';
    }
    if (disabled) {
      return 'bg-gray-300';
    }
    return 'dark:bg-neutral-700 bg-neutral-200';
  });
</script>

<div
  class={[
    'group flex overflow-hidden focus-visible:outline-none',
    backgroundColorClass,
    { 'rounded-xl': selected },
    disabled ? 'cursor-not-allowed' : 'cursor-pointer',
  ]}
  style:width="{width}px"
  style:height="{height}px"
  onmouseenter={onMouseEnter}
  onmouseleave={onMouseLeave}
  oncontextmenu={(event) => {
    if (!disabled) onContextMenu?.(event, $state.snapshot(asset));
  }}
  use:longPress={{ onLongPress: () => onSelect?.($state.snapshot(asset)) }}
  onkeydown={(evt) => {
    if (evt.key === 'Enter') {
      callClickHandlers();
    } else if (evt.key === 'x') {
      onSelect?.(asset);
    }
    if (document.activeElement === element && evt.key === 'Escape') {
      moveFocus((element) => element.dataset.thumbnailFocusContainer === undefined, 'next');
    }
  }}
  onclick={handleClick}
  bind:this={element}
  data-asset={asset.id}
  data-thumbnail-focus-container
  data-selected={selected || undefined}
  data-readonly={readonly || undefined}
  data-disabled={disabled || undefined}
  tabindex={0}
  role="link"
>
  <div class="group absolute inset-y-0" style:width="inherit" style:height="inherit">
    <div class={['absolute size-full bg-transparent transition-transform select-none', { 'scale-[0.85]': selected }]}>
      {#if panoramaCandidate}
        <PanoramaThumbnail
          {asset}
          class={['absolute group-focus-visible:rounded-lg', imageClass]}
          brokenAssetClass={['z-1 absolute group-focus-visible:rounded-lg', brokenAssetClass]}
          url={getAssetMediaUrl({ id: asset.id, size: AssetMediaSize.Thumbnail, cacheKey: asset.thumbhash })}
          altText={$getAltText(asset)}
          widthStyle="{width}px"
          heightStyle="{height}px"
          curve={selected}
          onComplete={completeThumbnail}
        />
      {:else}
        <ImageThumbnail
          class={['absolute group-focus-visible:rounded-lg', imageClass]}
          brokenAssetClass={['z-1 absolute group-focus-visible:rounded-lg', brokenAssetClass]}
          url={getAssetMediaUrl({ id: asset.id, size: AssetMediaSize.Thumbnail, cacheKey: asset.thumbhash })}
          altText={$getAltText(asset)}
          widthStyle="{width}px"
          heightStyle="{height}px"
          curve={selected}
          onComplete={completeThumbnail}
        />
      {/if}
      {#if asset.isVideo}
        <div class="pointer-events-none absolute size-full group-focus-visible:rounded-lg">
          <VideoThumbnail
            class="group-focus-visible:rounded-lg"
            url={getAssetPlaybackUrl({ id: asset.id, cacheKey: asset.thumbhash })}
            hlsUrl={featureFlagsManager.value.realtimeTranscoding ? getAssetHlsUrl(asset.id, true) : undefined}
            hlsAssetId={asset.id}
            enablePlayback={mouseOver && $playVideoThumbnailOnHover}
            curve={selected}
            durationInSeconds={asset.duration ? asset.duration / 1000 : 0}
            playbackOnIconHover={!$playVideoThumbnailOnHover}
          />
        </div>
      {:else if asset.isImage && asset.livePhotoVideoId}
        <!-- 图库实况直接播放配对原片，分享链接沿用预览以遵守下载限制。 -->
        <div class="pointer-events-none absolute size-full group-focus-visible:rounded-lg">
          <VideoThumbnail
            class="group-focus-visible:rounded-lg"
            url={authManager.isSharedLink
              ? getAssetPlaybackUrl({ id: asset.livePhotoVideoId, cacheKey: asset.thumbhash })
              : getAssetMediaUrl({
                  id: asset.livePhotoVideoId,
                  size: AssetMediaSize.Original,
                  cacheKey: asset.thumbhash,
                  edited: false,
                })}
            hlsUrl={authManager.isSharedLink && featureFlagsManager.value.realtimeTranscoding
              ? getAssetHlsUrl(asset.livePhotoVideoId, true)
              : undefined}
            hlsAssetId={asset.livePhotoVideoId}
            enablePlayback={mouseOver && $playVideoThumbnailOnHover}
            pauseIcon={mdiMotionPauseOutline}
            playIcon={mdiMotionPlayOutline}
            showTime={false}
            curve={selected}
            playbackOnIconHover={!$playVideoThumbnailOnHover}
          />
        </div>
      {:else if asset.isImage && asset.duration && mouseOver}
        <!-- GIF -->
        <div class="pointer-events-none absolute size-full">
          <ImageThumbnail
            class={imageClass}
            {brokenAssetClass}
            url={getAssetMediaUrl({ id: asset.id, size: AssetMediaSize.Original, cacheKey: asset.thumbhash })}
            altText={$getAltText(asset)}
            widthStyle="{width}px"
            heightStyle="{height}px"
            curve={selected}
          />
        </div>
      {/if}

      {#if (!loaded || thumbError) && asset.thumbhash}
        <Thumbhash
          base64ThumbHash={asset.thumbhash}
          data-testid="thumbhash"
          class={[
            'absolute top-0 object-cover group-focus-visible:rounded-lg',
            { 'rounded-xl': selected, hidden: skipFade },
          ]}
          style="width: {width}px; height: {height}px"
          draggable="false"
          fadeOut
        />
      {/if}

      <!-- icon overlay -->
      <div class="absolute inset-0 z-2">
        <!-- Gradient overlay on hover -->
        {#if !usingMobileDevice && !disabled && !asset.isVideo}
          <div
            class={[
              'absolute size-full bg-linear-to-b from-black/25 via-[transparent_25%] opacity-0 transition-opacity group-hover:opacity-100',
              { 'rounded-xl group-focus-visible:rounded-lg': selected },
            ]}
          ></div>
        {/if}

        <!-- Favorite asset star -->
        {#if !authManager.isSharedLink && asset.isFavorite}
          <div class={['absolute inset-s-2 z-2', asset.sceneStack ? 'bottom-11' : 'bottom-2']}>
            <Icon data-testid="favorite-icon" icon={mdiHeart} size="24" class="text-white" />
          </div>
        {/if}

        {#if !!assetOwner}
          <div class="absolute inset-e-2 bottom-1 z-2 max-w-[50%]">
            <p class="text-white-shadow max-w-full truncate p-1 text-xs font-medium text-white">
              {assetOwner.name}
            </p>
          </div>
        {/if}

        {#if !authManager.isSharedLink && showArchiveIcon && asset.visibility === AssetVisibility.Archive}
          <div
            class={[
              'absolute inset-s-2 z-2',
              asset.sceneStack
                ? asset.isFavorite
                  ? 'bottom-18'
                  : 'bottom-11'
                : asset.isFavorite
                  ? 'bottom-10'
                  : 'bottom-2',
            ]}
          >
            <Icon data-testid="archive-icon" icon={mdiArchiveArrowDownOutline} size="24" class="text-white" />
          </div>
        {/if}

        {#if asset.isImage && asset.projectionType === ProjectionType.EQUIRECTANGULAR}
          <div class="absolute inset-e-0 top-0 z-2 flex place-items-center gap-1 text-xs font-medium text-white">
            <span class="pe-2 pt-2">
              <Icon icon={mdiRotate360} size="24" />
            </span>
          </div>
        {/if}

        {#if asset.isImage && asset.duration}
          <div class="absolute inset-e-0 top-0 z-2 flex place-items-center gap-1 text-xs font-medium text-white">
            <span class="pe-2 pt-2">
              <Icon icon={mouseOver ? mdiMotionPauseOutline : mdiFileGifBox} size="24" />
            </span>
          </div>
        {/if}
      </div>

      <!-- lazy show the url on mouse over-->
      {#if !usingMobileDevice && mouseOver && !disableLinkMouseOver}
        <a
          class="absolute inset-y-0 z-2 w-full"
          style:cursor="unset"
          href={currentUrlReplaceAssetId(asset.id)}
          onclick={(evt) => evt.preventDefault()}
          tabindex={-1}
          aria-label="Thumbnail URL"
        >
        </a>
      {/if}
    </div>

    {#if selectionCandidate}
      <div
        data-testid="selection-candidate"
        class={['absolute top-0 z-2 size-full bg-immich-primary opacity-40', { 'rounded-xl': selected }]}
        in:fade={{ duration: 100 }}
        out:fade={{ duration: 100 }}
      ></div>
    {/if}

    {#if asset.stack && showStackedIcon && asset.stack.assetCount > 1}
      <span
        class={[
          'pointer-events-none absolute inset-e-2 z-3 flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-white shadow-sm',
          asset.isImage &&
          !asset.livePhotoVideoId &&
          !asset.duration &&
          asset.projectionType !== ProjectionType.EQUIRECTANGULAR
            ? 'top-2'
            : 'top-8',
          versions.matched ? 'bg-indigo-950/85' : 'bg-black/70',
        ]}
      >
        <Icon icon={versions.matched ? mdiLayersOutline : mdiFolderMultipleImage} size="16" />
        {$t(versions.matched ? 'scene_ui.versions' : 'scene_ui.group', {
          values: { count: asset.stack.assetCount.toLocaleString($locale) },
        })}
      </span>
    {/if}
    {#if asset.sceneStack && onSceneToggle}
      {#if !asset.sceneStack.expanded}
        <span
          aria-hidden="true"
          class="pointer-events-none absolute inset-x-2 bottom-1 z-2 h-1 rounded-b bg-white/80 shadow-sm"
        ></span>
        <span aria-hidden="true" class="pointer-events-none absolute inset-x-4 bottom-0 z-2 h-1 rounded-b bg-white/50"
        ></span>
      {/if}
      <button
        type="button"
        class="absolute inset-s-2 bottom-3 z-3 flex max-w-[calc(100%-1rem)] items-center gap-1 rounded-lg bg-teal-950/90 px-2 py-1 text-xs text-white"
        aria-label={$t(asset.sceneStack.expanded ? 'collapse_scene_stack' : 'expand_scene_stack')}
        title={$t(asset.sceneStack.expanded ? 'collapse_scene_stack' : 'expand_scene_stack')}
        aria-expanded={asset.sceneStack.expanded}
        onclick={(event) => {
          event.stopPropagation();
          event.preventDefault();
          onSceneToggle?.();
        }}
        onkeydown={(event) => event.stopPropagation()}
      >
        <Icon icon={mdiImageMultipleOutline} size="16" />
        <span class="truncate"
          >{$t(asset.sceneStack.expanded ? 'collapse_scene_stack' : 'scene_ui.scene_count', {
            values: { count: asset.sceneStack.count },
          })}</span
        >
      </button>
    {/if}

    <!-- Select asset button  -->
    {#if !readonly && (mouseOver || selected || selectionCandidate)}
      <button
        type="button"
        onclick={onIconClickedHandler}
        class={['group/select absolute z-2 p-2 focus:outline-none', { 'cursor-not-allowed': disabled }]}
        role="checkbox"
        tabindex={-1}
        aria-checked={selected}
        {disabled}
      >
        {#if disabled}
          <Icon icon={mdiCheckCircle} size="24" class="text-zinc-800" />
        {:else if selected}
          <div class="rounded-full bg-[#D9DCEF] dark:bg-[#232932]">
            <Icon icon={mdiCheckCircle} size="24" class="text-primary" />
          </div>
        {:else}
          <Icon icon={mdiCheckCircle} size="24" class="text-white/80 group-hover/select:text-white" />
        {/if}
      </button>
    {/if}

    <!-- Preview asset button (visible on hover when any asset is selected) -->
    {#if mouseOver && onPreview}
      <button
        type="button"
        onclick={(e) => {
          e.stopPropagation();
          e.preventDefault();
          onPreview?.($state.snapshot(asset));
        }}
        class="absolute inset-e-1 bottom-1 z-2 rounded-full bg-black/25 p-1.5 transition-colors hover:bg-black/50 focus:outline-none"
        in:fade={{ duration: 100 }}
        tabindex={-1}
        aria-label="Preview asset"
      >
        <Icon icon={mdiMagnifyPlusOutline} size="20" class="text-white" />
      </button>
    {/if}

    {#if located}
      <div
        data-timeline-target
        class="pointer-events-none absolute inset-0 z-2 border-4 border-immich-primary ring-2 ring-white ring-inset dark:border-immich-dark-primary"
      ></div>
    {/if}
    <!-- Outline on focus -->
    <div
      class={[
        'pointer-events-none absolute z-1 size-full outline-immich-primary group-focus-visible:outline-4 group-focus-visible:-outline-offset-4 dark:outline-immich-dark-primary',
        { 'rounded-xl': selected },
      ]}
      data-outline
    ></div>
  </div>
</div>

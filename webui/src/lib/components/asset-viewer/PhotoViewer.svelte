<script lang="ts">
  import { shortcuts } from '#lib/actions/shortcut.ts';
  import { zoomImageAction } from '#lib/actions/zoom-image.ts';
  import AdaptiveImage from '#lib/components/AdaptiveImage.svelte';
  import AssetViewerEvents from '#lib/components/AssetViewerEvents.svelte';
  import Thumbhash from '#lib/components/Thumbhash.svelte';
  import OcrBoundingBox from '#lib/components/asset-viewer/OcrBoundingBox.svelte';
  import FaceEditor from '#lib/components/asset-viewer/face-editor/FaceEditor.svelte';
  import { assetViewerManager, type Faces } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { castManager } from '#lib/managers/cast-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { portraitGuideQuery } from '#lib/queries/framing.query.ts';
  import { isIgnoredPerson } from '#lib/queries/people-preferences.ts';
  import { faceManager } from '#lib/stores/face.svelte.ts';
  import { ocrManager } from '#lib/stores/ocr.svelte.ts';
  import { SlideshowLook, SlideshowState, slideshowStore } from '#lib/stores/slideshow.store.ts';
  import { handlePromiseError } from '#lib/utils.ts';
  import { canCopyImageToClipboard, copyImageToClipboard, isSvgImage } from '#lib/utils/asset-utils.ts';
  import { getNaturalSize, scaleToFit, type Size } from '#lib/utils/container-utils.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { getOcrBoundingBoxes } from '#lib/utils/ocr-utils.ts';
  import { getBoundingBox, type BoundingBox } from '#lib/utils/people-utils.ts';
  import { matchesAspect } from '#lib/utils/photo-review.ts';
  import { type SharedLinkResponseDto } from '@immich/sdk';
  import { toastManager } from '@immich/ui';
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy, untrack } from 'svelte';
  import { useSwipe, type SwipeCustomEvent } from 'svelte-gestures';
  import { t } from 'svelte-i18n';
  import type { AssetCursor } from './AssetViewer.svelte';
  import FaceRings from './FaceRings.svelte';
  import PortraitDistances from './PortraitDistances.svelte';
  import { photoReviewKey, type PhotoReviewSession } from './photo-review.svelte.ts';

  type Props = {
    cursor: AssetCursor;
    showFaceRings?: boolean;
    review?: PhotoReviewSession;
    element?: HTMLDivElement;
    sharedLink?: SharedLinkResponseDto;
    onReady?: () => void;
    onError?: () => void;
    onSwipe?: (event: SwipeCustomEvent) => void;
  };

  let {
    cursor,
    showFaceRings = false,
    review,
    element = $bindable(),
    sharedLink,
    onReady,
    onError,
    onSwipe,
  }: Props = $props();

  const { slideshowState, slideshowLook } = slideshowStore;
  const asset = $derived(cursor.current);
  const vectorImage = $derived(isSvgImage(asset));
  let svgBackground = $state<'checkerboard' | 'light' | 'dark'>('checkerboard');

  let visibleImageReady: boolean = $state(false);

  const reviewKey = $derived(photoReviewKey(asset));
  let previousSource: string | undefined;
  $effect.pre(() => {
    // 替换原片可能保留旧缩略图。新图就绪前不可把新坐标投影到上一张。
    if (reviewKey === previousSource) {
      return;
    }
    previousSource = reviewKey;
    untrack(() => {
      assetViewerManager.resetZoomState();
      visibleImageReady = false;
      assetViewerManager.clearHighlightedFaces();
    });
  });

  onDestroy(() => {
    assetViewerManager.clearHighlightedFaces();
  });

  let containerWidth = $state(0);
  let containerHeight = $state(0);
  const faceLabelOffset = 32;

  const container = $derived({
    width: containerWidth,
    height: containerHeight,
  });

  const overlaySize = $derived.by((): Size => {
    if (!assetViewerManager.imgRef || !visibleImageReady) {
      return { width: 0, height: 0 };
    }

    return scaleToFit(getNaturalSize(assetViewerManager.imgRef), { width: containerWidth, height: containerHeight });
  });

  const highlightedBoxes = $derived(getBoundingBox(assetViewerManager.highlightedFaces, overlaySize));
  const isHighlighting = $derived(highlightedBoxes.length > 0);
  const canReview = $derived(
    asset.hasMetadata &&
      (!asset.isEdited || !!review?.projection) &&
      !vectorImage &&
      !asset.duration &&
      !asset.exifInfo?.projectionType &&
      !assetViewerManager.isShowEditor &&
      !assetViewerManager.isFaceEditMode &&
      !assetViewerManager.isEditFacesPanelOpen &&
      !ocrManager.showOverlay &&
      $slideshowState === SlideshowState.None,
  );
  // 样片证据只能用于打开时的同一张图，切片或更换版本后重新查对应照片。
  const sampleGuide = $derived(review?.portrait?.key === reviewKey ? review?.portrait?.guide : undefined);
  const distances = createQuery(
    () => ({
      ...portraitGuideQuery(asset.ownerId, asset.id, reviewKey),
      enabled: !sampleGuide && !!review?.showThirds && canReview && !sharedLink,
    }),
    () => queryClient,
  );
  $effect(() => {
    const session = review;
    if (!session) return;
    const image = assetViewerManager.imgRef;
    const quality = assetViewerManager.imageLoaderStatus?.quality;
    const { width, height } = review?.projection?.output ?? asset;
    if (
      canReview &&
      image &&
      visibleImageReady &&
      width &&
      height &&
      containerWidth &&
      containerHeight &&
      (quality?.preview === 'success' || quality?.original === 'success') &&
      matchesAspect(getNaturalSize(image), { width, height })
    ) {
      session.frame = { key: reviewKey, width, height, containerWidth, containerHeight };
      return () => {
        session.frame = undefined;
      };
    }
  });
  const overlay = $derived.by(() => {
    if (!canReview || !review || review.focus.frame?.key !== reviewKey) return;
    const focus = review.focus;
    const boxes = (focus.subject ? review.showSubject : review.showFocus) ? focus.boxes : [];
    const points = review.showFocus && focus.points.length > 0 ? focus.points : undefined;
    const mask = review.mask?.key === reviewKey && !isHighlighting ? review.mask : undefined;
    const label = [
      focus.estimated && boxes.length > 0 ? $t('version_picker.estimate') : undefined,
      focus.outside && boxes.length === 0 && !points ? $t('version_picker.outside') : undefined,
      boxes.length > 0 && focus.subject ? $t('photo_review.subject') : undefined,
      points ? (points.length === 1 ? points[0].code + ' · ' : '') + $t('photo_review.estimated_points') : undefined,
      mask?.label,
    ]
      .filter(Boolean)
      .join(' · ');
    return { boxes, points, estimated: focus.estimated, mask: mask?.image, label };
  });
  let maskCanvas = $state<HTMLCanvasElement>();
  $effect(() => {
    if (maskCanvas && overlay?.mask) maskCanvas.getContext('2d')?.putImageData(overlay.mask, 0, 0);
  });

  let visibleBoxes = $state<BoundingBox[]>([]);
  $effect(() => {
    if (isHighlighting) {
      visibleBoxes = highlightedBoxes;
    }
  });

  const ocrBoxes = $derived(ocrManager.showOverlay ? getOcrBoundingBoxes(ocrManager.data, overlaySize) : []);

  const onCopy = async () => {
    if (!canCopyImageToClipboard() || !assetViewerManager.imgRef) {
      return;
    }

    try {
      await copyImageToClipboard(assetViewerManager.imgRef);
      toastManager.info($t('copied_image_to_clipboard'));
    } catch (error) {
      handleError(error, $t('copy_error'));
    }
  };

  const onZoom = () => {
    const targetZoom = assetViewerManager.zoom > 1 ? 1 : 2;
    assetViewerManager.animatedZoom(targetZoom);
  };

  const onFaceEditModeChange = (isFaceEditMode: boolean) => {
    if (isFaceEditMode && assetViewerManager.zoom > 1) {
      onZoom();
    }
  };

  const onPlaySlideshow = () => ($slideshowState = SlideshowState.PlaySlideshow);

  // TODO move to action + command palette
  const onCopyShortcut = (event: KeyboardEvent) => {
    // eslint-disable-next-line unicorn/no-unnecessary-global-this
    if (globalThis.getSelection()?.type === 'Range') {
      return;
    }
    event.preventDefault();

    handlePromiseError(onCopy());
  };

  let currentPreviewUrl = $state<string>();

  const onUrlChange = (url: string) => {
    currentPreviewUrl = url;
  };

  $effect(() => {
    if (currentPreviewUrl) {
      void cast(currentPreviewUrl);
    }
  });

  const cast = async (url: string) => {
    if (!url || !castManager.isCasting) {
      return;
    }
    const fullUrl = new URL(url, location.href);

    try {
      await castManager.loadMedia(fullUrl.href);
    } catch (error) {
      handleError(error, 'Unable to cast');
      return;
    }
  };

  const blurredSlideshow = $derived(
    $slideshowState !== SlideshowState.None && $slideshowLook === SlideshowLook.BlurredBackground && !!asset.thumbhash,
  );

  let adaptiveImage = $state<HTMLDivElement | undefined>();

  const faceToNameMap = $derived.by(() => {
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    const map = new Map<Faces, string>();
    for (const face of faceManager.data) {
      if (!face.person) {
        continue;
      }
      if (face.person.isHidden || isIgnoredPerson(face.person.id)) {
        continue;
      }
      map.set(face, face.person.name);
    }
    return map;
  });

  const faces = $derived(Array.from(faceToNameMap.keys()));

  // we want to bind to `boundingbox.labelWidth`, which requires deep reactivity
  // $derived does not currently support that, only $state does.
  let boundingBoxes = $state<Array<BoundingBox & { name?: string; face: Faces }>>([]);
  $effect(() => {
    if (assetViewerManager.isFaceEditMode || ocrManager.showOverlay) {
      return;
    }

    const knownBoxes = getBoundingBox(faces, overlaySize);
    const result = knownBoxes.map((box, index) => ({
      ...box,
      face: faces[index],
      name: faceToNameMap.get(faces[index]),
    }));

    if (assetViewerManager.highlightedFaces.length === 0) {
      boundingBoxes = result;
    }

    const knownIds = new Set(faces.map((f) => f.id));
    const unassignedFaces = assetViewerManager.highlightedFaces.filter((f) => !knownIds.has(f.id));
    const unassignedBoxes = getBoundingBox(unassignedFaces, overlaySize);
    for (let i = 0; i < unassignedBoxes.length; i++) {
      result.push({ ...unassignedBoxes[i], face: unassignedFaces[i], name: undefined });
    }

    boundingBoxes = result;
  });
</script>

<AssetViewerEvents {onCopy} {onZoom} {onFaceEditModeChange} />

<svelte:document
  use:shortcuts={[
    { shortcut: { key: 'z' }, onShortcut: onZoom, preventDefault: true },
    { shortcut: { key: 's' }, onShortcut: onPlaySlideshow, preventDefault: true },
    { shortcut: { key: 'c', ctrl: true }, onShortcut: onCopyShortcut, preventDefault: false },
    { shortcut: { key: 'c', meta: true }, onShortcut: onCopyShortcut, preventDefault: false },
  ]}
/>

<div
  bind:this={element}
  class="relative size-full select-none"
  bind:clientWidth={containerWidth}
  bind:clientHeight={containerHeight}
  role="presentation"
  ondblclick={onZoom}
  use:zoomImageAction={{ zoomTarget: adaptiveImage, maxZoom: vectorImage ? 50 : 10 }}
  {...useSwipe((event) => onSwipe?.(event))}
>
  <AdaptiveImage
    {asset}
    {sharedLink}
    {svgBackground}
    {container}
    objectFit={$slideshowState !== SlideshowState.None && $slideshowLook === SlideshowLook.Cover ? 'cover' : 'contain'}
    {onUrlChange}
    onImageReady={() => {
      visibleImageReady = true;
      onReady?.();
    }}
    onError={() => {
      onError?.();
      onReady?.();
    }}
    bind:imgRef={assetViewerManager.imgRef}
    bind:ref={adaptiveImage}
  >
    {#snippet backdrop()}
      {#if blurredSlideshow}
        <Thumbhash base64ThumbHash={asset.thumbhash!} class="absolute inset-s-0 top-0 left-0 h-dvh w-dvw" />
      {/if}
    {/snippet}
    {#snippet overlays()}
      {#if showFaceRings && !sharedLink && visibleImageReady && faceManager.assetId === asset.id && !assetViewerManager.isFaceEditMode && !ocrManager.showOverlay && $slideshowState === SlideshowState.None}
        {#key reviewKey}<FaceRings faces={faceManager.data} />{/key}
      {/if}
      {#if review?.showThirds && canReview && !sharedLink && visibleImageReady}
        {const guide = $derived(sampleGuide ?? (distances.isFetching ? undefined : distances.data))}
        {#if guide}
          {#key asset.id}<PortraitDistances
              {guide}
              bucket={review.portrait?.bucket}
              readoutTop={Math.max(8, 72 - (containerHeight - overlaySize.height) / 2)}
              width={overlaySize.width}
              height={overlaySize.height}
            />{/key}
        {:else}<span
            class="pointer-events-none absolute inset-x-0 top-4 mx-auto w-fit rounded-xl bg-black/75 px-3 py-2 text-sm text-white"
            >{$t(distances.isFetching ? 'loading' : 'photoStudy.noGuide')}</span
          >{/if}
      {/if}
      {#if overlay?.mask}
        <canvas
          bind:this={maskCanvas}
          width={overlay.mask.width}
          height={overlay.mask.height}
          class="absolute inset-0 size-full"
          data-testid="review-mask"
          aria-hidden="true"
        ></canvas>
      {/if}
      {#if overlay?.points}
        <div class="pointer-events-none absolute inset-0 overflow-hidden" aria-hidden="true">
          {#each overlay.points as point (point.code)}
            <span
              data-testid="review-point"
              class={[
                'absolute -translate-1/2 rounded-full border-2 border-amber-300 shadow-[0_0_0_1px_#000b,inset_0_0_0_1px_#000a]',
                overlay.points.length === 1 ? 'size-5' : 'size-2.5',
              ]}
              style:left={point.x * 100 + '%'}
              style:top={point.y * 100 + '%'}
              style:scale={1 / assetViewerManager.zoom}
            ></span>
          {/each}
        </div>
      {/if}
      {#if overlay?.boxes.length}
        {const multiple = $derived(overlay.boxes.length > 1)}
        <div class="pointer-events-none absolute inset-0 overflow-hidden" aria-hidden="true">
          {#each overlay.boxes as box (box)}
            <div
              data-testid="review-region"
              class={[
                'absolute -translate-1/2',
                multiple ? 'shadow-[0_0_0_1px_#0006]' : 'shadow-[0_0_0_1px_#0009,inset_0_0_0_1px_#0006]',
                overlay.estimated
                  ? 'border-dashed border-amber-300'
                  : box.subject
                    ? 'border-dashed border-white'
                    : 'border-[#67ffdc]',
                box.round && 'rounded-full',
              ]}
              style:left={box.x * 100 + '%'}
              style:top={box.y * 100 + '%'}
              style:width={box.width ? box.width * 100 + '%' : '12px'}
              style:height={box.height ? box.height * 100 + '%' : '12px'}
              style:border-width={(multiple ? 1 : 2) / assetViewerManager.zoom + 'px'}
            ></div>
          {/each}
        </div>
      {/if}
      <div
        class="pointer-events-none absolute inset-0 transition-opacity duration-150"
        style:opacity={isHighlighting ? 1 : 0}
      >
        <svg class="absolute inset-0 size-full">
          <defs>
            <mask id="face-dim-mask">
              <rect width="100%" height="100%" fill="white" />
              {#each visibleBoxes as box (box.id)}
                <rect x={box.left} y={box.top} width={box.width} height={box.height} fill="black" rx="8" />
              {/each}
            </mask>
          </defs>
          <rect width="100%" height="100%" fill="rgba(0,0,0,0.4)" mask="url(#face-dim-mask)" />
        </svg>
      </div>
      {#each boundingBoxes as boundingbox (boundingbox.id)}
        {const isActive = $derived(assetViewerManager.highlightedFaces.some((f) => f.id === boundingbox.id))}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          class="pointer-events-auto absolute rounded-lg {isActive && 'border-3 border-solid border-white'}"
          style="top: {boundingbox.top}px; left: {boundingbox.left}px; height: {boundingbox.height}px; width: {boundingbox.width}px;"
          onpointerenter={() => assetViewerManager.setHighlightedFaces([boundingbox.face])}
          onpointerleave={() => assetViewerManager.clearHighlightedFaces()}
        >
          {#if isActive && boundingbox.name}
            {const labelAbove = $derived(
              boundingbox.top + boundingbox.height + faceLabelOffset > overlaySize.height &&
                boundingbox.top >= faceLabelOffset,
            )}
            <div
              aria-hidden="true"
              class="absolute rounded-sm bg-white/90 px-2 py-1 text-sm font-medium whitespace-nowrap text-black shadow-lg"
              bind:clientWidth={boundingbox.labelWidth}
              style="{labelAbove ? 'bottom' : 'top'}: {boundingbox.height + 4}px; {assetViewerManager.imgRef
                ? boundingbox.left >= boundingbox.labelWidth - boundingbox.width
                  ? `right: ${Math.max(boundingbox.left + boundingbox.width - assetViewerManager.imgRef.clientWidth, 0)}px;`
                  : `left: ${-boundingbox.left}px;`
                : ''}"
            >
              {boundingbox.name}
            </div>
          {/if}
        </div>
      {/each}

      {#each ocrBoxes as ocrBox (ocrBox.id)}
        <OcrBoundingBox {ocrBox} />
      {/each}
    {/snippet}
  </AdaptiveImage>
  {#if overlay?.label}
    <span class="pointer-events-none absolute bottom-24 left-4 rounded-sm bg-black/75 px-2 py-1 text-xs text-white"
      >{overlay.label}</span
    >
  {/if}
  {#if vectorImage}
    <label
      class="absolute right-4 bottom-4 z-10 flex items-center gap-2 rounded-lg bg-white/95 p-2 text-sm text-gray-900 shadow-sm dark:bg-gray-900/95 dark:text-gray-100"
      data-overlay-interactive
    >
      {$t('svg_preview.background')}
      <select
        class="rounded-sm border border-gray-300 bg-white p-1 text-gray-900 dark:border-gray-600 dark:bg-gray-900 dark:text-gray-100"
        bind:value={svgBackground}
      >
        <option value="checkerboard">{$t('svg_preview.checkerboard')}</option>
        <option value="light">{$t('light')}</option>
        <option value="dark">{$t('dark')}</option>
      </select>
    </label>
  {/if}

  {#if assetViewerManager.isFaceEditMode && assetViewerManager.imgRef}
    <FaceEditor htmlElement={assetViewerManager.imgRef} {containerWidth} {containerHeight} assetId={asset.id} />
  {/if}
</div>

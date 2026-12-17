<script lang="ts">
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { comparisonRows, focusZoom, photoSettings, validHistogram, type PhotoExif } from '#lib/utils/photo-review.ts';
  import { AssetTypeEnum, type AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiCrosshairs, mdiMagnifyPlusOutline, mdiPinOffOutline, mdiPinOutline, mdiRuler } from '@mdi/js';
  import { t, type Translations } from 'svelte-i18n';
  import ReviewHistogram from './ReviewHistogram.svelte';
  import type { PhotoReviewSession } from './photo-review.svelte.ts';

  let {
    asset,
    exif,
    review,
    isOwner,
  }: { asset: AssetResponseDto; exif: PhotoExif; review: PhotoReviewSession; isOwner: boolean } = $props();
  const photo = $derived(asset.type === AssetTypeEnum.Image && asset.hasMetadata);
  const capture = $derived(photo ? exif.capture : undefined);
  const histogram = $derived(photo && validHistogram(exif.histogram) ? exif.histogram : undefined);
  const settings = $derived(photoSettings(exif, $t, $locale));
  const canPin = $derived(photo && isOwner && !authManager.isSharedLink && !!asset.checksum);
  const pin = $derived(canPin && review.reference?.ownerId === asset.ownerId ? review.reference : undefined);
  const comparing = $derived(pin && pin.id !== asset.id ? photoSettings(pin.exif, $t, $locale) : undefined);
  function togglePin() {
    if (pin) {
      review.reference = undefined;
    } else if (canPin) {
      const { fNumber, exposureTime, iso, focalLength, whiteBalance } = exif;
      const { compensationEv, wbMode, wbVariant, temperatureK, wbFineTuneRaw, wbShift1, wbShift2 } = capture ?? {};
      review.reference = {
        id: asset.id,
        checksum: asset.checksum,
        ownerId: asset.ownerId,
        name: asset.originalFileName,
        exif: {
          fNumber,
          exposureTime,
          iso,
          focalLength,
          whiteBalance,
          capture: { compensationEv, wbMode, wbVariant, temperatureK, wbFineTuneRaw, wbShift1, wbShift2 },
        },
      };
    }
  }

  const { frame, hasTarget, subject, codes, boxes, points } = $derived(review.focus);
  const zoomTarget = $derived(
    frame &&
      focusZoom(
        { width: frame.containerWidth, height: frame.containerHeight },
        frame,
        boxes.length > 0 ? boxes : points,
      ),
  );
  const showRegion = $derived(subject ? review.showSubject : review.showFocus);
  function setRegion(value: boolean) {
    if (subject) review.showSubject = value;
    else review.showFocus = value;
  }
  const zoomed = $derived(assetViewerManager.zoom > 1);
  function zoom() {
    if (!zoomTarget) return;
    if (zoomed) {
      assetViewerManager.resetZoomState();
      return;
    }
    setRegion(true);
    assetViewerManager.emit('ZoomToRegion', zoomTarget);
    review.focusZoomState = assetViewerManager.zoomState;
  }

  const meters = (value?: number) =>
    value !== undefined && Number.isFinite(value)
      ? value.toLocaleString($locale, { maximumFractionDigits: 3 }) + ' m'
      : undefined;
  const describe = (code?: string) => (code ? $t(('photo_review.' + code) as Translations) : undefined);
  // 标准 EXIF 可能只记录主体距离，不能据此推断对焦位置或合焦状态。
  const distance = $derived(meters(capture?.focusDistanceM));
  const focus = $derived(
    [capture?.focusMode?.replaceAll('_', '-').toUpperCase(), describe(capture?.afAreaMode)].filter(Boolean).join(' · '),
  );
  const status = $derived(
    [
      capture?.focusAcquired === undefined
        ? undefined
        : $t(capture.focusAcquired ? 'photo_review.captured' : 'photo_review.missed'),
      capture?.afStable === undefined
        ? undefined
        : $t(capture.afStable ? 'photo_review.stable' : 'photo_review.unstable'),
    ]
      .filter(Boolean)
      .join(' · '),
  );
  const extras = $derived(
    [
      [$t('photo_review.metering'), describe(capture?.meteringMode)],
      [
        $t('photo_review.auto_iso'),
        capture?.autoIso === undefined ? undefined : describe(capture.autoIso ? 'on' : 'off'),
      ],
      [$t('photo_review.stabilization'), describe(capture?.stabilizationMode)],
      [
        $t('photo_review.profile'),
        capture?.pictureProfile === 'auto' ? $t('white_balance_auto') : describe(capture?.pictureProfile),
      ],
      [$t('photo_review.near'), meters(capture?.focusNearM)],
      [$t('photo_review.far'), meters(capture?.focusFarM)],
      [$t('photo_review.confidence'), capture?.afConfidence?.toLocaleString($locale)],
      [
        $t('photo_review.source'),
        histogram
          ? describe(histogram.pixelSource) +
            ' · ' +
            histogram.width +
            ' × ' +
            histogram.height +
            ' · v' +
            histogram.algorithmVersion
          : undefined,
      ],
    ].filter(([, value]) => value !== undefined),
  );
</script>

{#snippet fields(items: [string, string][], previous?: [string, string][], label?: string)}
  {const rows = $derived(comparisonRows(items, previous))}
  {#if rows.length}
    <dl class="grid auto-cols-fr grid-flow-col py-3" aria-label={label}>
      {#each rows as { name, value, old } (name)}
        <div class="flex flex-col px-1 wrap-anywhere">
          <dt class="text-xs text-gray-600 dark:text-gray-400">{name}</dt>
          <dd
            class={['-order-1 mb-1 font-semibold tabular-nums', label ? 'text-sm' : 'text-base tracking-tight']}
            class:text-primary={!!old && !!value && old !== value}
          >
            {value ?? $t('photo_review.missing')}
          </dd>
          {#if previous}
            <dd class="mt-0.5 text-xs text-gray-600 tabular-nums dark:text-gray-400">
              {old === value ? $t('photo_review.same') : (old ?? $t('photo_review.missing'))}
            </dd>
          {/if}
        </div>
      {/each}
    </dl>
  {/if}
{/snippet}

{#if settings.exposure.length || settings.whiteBalance.length || capture || histogram || pin || boxes.length || points.length || review.focus.outside}
  <div class="divide-y divide-gray-200 text-[13px] dark:divide-gray-700" data-testid="photo-review">
    {#if settings.exposure.length || settings.whiteBalance.length || pin}
      <div class="pb-2">
        {#if canPin}
          <div class="flex items-center justify-between gap-2 pb-1">
            <span class="min-w-0 truncate text-xs text-gray-600 dark:text-gray-400" title={pin?.name}
              >{pin
                ? comparing
                  ? $t('photo_review.reference', { values: { name: pin.name } })
                  : $t('photo_review.pinned')
                : $t('photo_review.settings')}</span
            >
            <button
              type="button"
              class="inline-flex shrink-0 items-center gap-1 rounded-md p-1.5 text-xs text-primary hover:bg-primary/10"
              aria-pressed={!!pin}
              data-testid="review-pin"
              onclick={togglePin}
            >
              <Icon icon={pin ? mdiPinOffOutline : mdiPinOutline} size="15" />{$t(
                pin ? 'photo_review.unpin' : 'photo_review.pin',
              )}
            </button>
          </div>
        {/if}
        <div class="rounded-xl bg-slate-100 text-center dark:bg-gray-800">
          {@render fields(settings.exposure, comparing?.exposure)}
          {#if settings.whiteBalance.length || comparing?.whiteBalance.length}
            <div class="mx-2 border-t border-black/10 dark:border-white/10">
              {@render fields(settings.whiteBalance, comparing?.whiteBalance, $t('white_balance'))}
              {const temperature = $derived(capture?.temperatureK ?? exif.whiteBalance?.temperature)}
              {#if temperature}<div
                  class="relative mx-2 mb-3 h-1 rounded-full bg-linear-to-r from-blue-400 via-stone-200 to-amber-400"
                >
                  <span
                    class="absolute -top-1 size-3 -translate-x-1/2 rounded-full border-2 border-white bg-gray-700 shadow-sm"
                    style:left={Math.min(100, Math.max(0, (temperature - 2000) / 80)) + '%'}
                  ></span>
                </div>{/if}
            </div>{/if}
        </div>
      </div>
    {/if}
    {#if histogram}
      <ReviewHistogram
        {histogram}
        {asset}
        {frame}
        {review}
        onMask={(image, label) => {
          review.mask = image && frame ? { key: frame.key, image, label } : undefined;
        }}
      />
    {/if}
    {#if asset.isEdited && !review.projection && (hasTarget || codes.length || histogram)}
      <p class="py-2 text-xs text-gray-600 dark:text-gray-400">{$t('photo_review.edited')}</p>
    {/if}
    {#if review.focus.outside && boxes.length === 0 && points.length === 0}<p class="py-2 text-xs">
        {$t('version_picker.outside')}
      </p>{/if}
    {#if review.focus.estimated && boxes.length > 0}<p class="py-2 text-xs">{$t('version_picker.estimate')}</p>{/if}
    {#if focus || status || hasTarget || codes.length}
      <section class="space-y-1.5 py-3">
        <div class="flex flex-wrap items-center justify-between gap-1">
          <h3 class="inline-flex items-center gap-1.5 text-sm font-semibold">
            <Icon icon={mdiCrosshairs} size="17" />
            {#if boxes.length > 1}
              {$t('photo_review.boxes', { values: { count: boxes.length } })}
            {:else}
              {$t(subject ? 'photo_review.subject' : 'photo_review.focus')}
            {/if}
          </h3>
          {#if boxes.length || points.length}
            <button
              type="button"
              role="switch"
              aria-checked={showRegion}
              class="flex items-center gap-2 rounded-sm py-1 text-xs"
              data-testid="review-focus"
              onclick={() => setRegion(!showRegion)}
            >
              {$t(review.focusLabel)}
              <span
                class={[
                  'inline-flex h-5 w-9 items-center rounded-full p-0.5',
                  showRegion ? 'justify-end bg-primary' : 'bg-gray-500',
                ]}
              >
                <span class="size-4 rounded-full bg-white"></span>
              </span>
            </button>
          {/if}
        </div>
        {#if focus || distance}
          <p>{[focus, distance && $t('photo_review.distance') + ' ' + distance].filter(Boolean).join(' · ')}</p>
        {/if}
        <div class="flex flex-wrap items-center justify-between gap-1">
          {#if status}<span class="text-xs text-gray-600 dark:text-gray-400"
              >{#if capture?.focusAcquired !== undefined}<span
                  class={capture.focusAcquired ? 'text-emerald-500' : 'text-amber-500'}
                  >●
                </span>{/if}{status}</span
            >{/if}
          {#if zoomTarget}
            <button
              type="button"
              class="inline-flex items-center gap-1 rounded-sm py-1 font-medium text-primary hover:underline"
              data-testid="review-zoom"
              onclick={zoom}
            >
              <Icon icon={mdiMagnifyPlusOutline} size="16" />{$t(
                zoomed
                  ? 'photo_review.reset'
                  : subject
                    ? 'photo_review.zoom_subject'
                    : boxes.length > 1
                      ? 'photo_review.zoom_boxes'
                      : 'photo_review.zoom_focus',
              )}
            </button>
          {:else if hasTarget && boxes.length === 0 && !asset.isEdited}
            <span class="text-xs text-gray-600 dark:text-gray-400">{$t('photo_review.mismatch')}</span>
          {/if}
        </div>
        {#if codes.length}
          {#if codes.length <= 4}
            <p data-testid="review-codes" class="flex flex-wrap items-center gap-2 text-xs">
              {$t('photo_review.codes', { values: { count: codes.length } })}
              <strong class="font-semibold tabular-nums">{codes.join(' · ')}</strong>
            </p>
          {:else}
            <details>
              <summary class="cursor-pointer py-1 text-primary" data-testid="review-codes">
                {$t('photo_review.codes', { values: { count: codes.length } })} · {codes.slice(0, 3).join(' · ')}…
              </summary>
              <p class="text-xs/relaxed tabular-nums">{codes.join(' · ')}</p>
            </details>
          {/if}
          {#if !asset.isEdited || review.projection}
            <p class="text-xs text-gray-600 dark:text-gray-400">
              {$t(points.length > 0 ? 'photo_review.point_hint' : 'photo_review.codes_only')}
            </p>
          {/if}
        {/if}
      </section>
    {:else if distance}
      <section class="flex items-center justify-between gap-2 py-3">
        <h3 class="inline-flex items-center gap-1.5 text-sm font-semibold">
          <Icon icon={mdiRuler} size="17" />{$t('photo_review.distance')}
        </h3>
        <span class="tabular-nums">{distance}</span>
      </section>
    {/if}
    {#if extras.length}
      <details bind:open={review.expanded} class="py-2">
        <summary class="cursor-pointer py-1 font-medium">{$t('photo_review.more')}</summary>
        <dl class="mt-1 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 text-xs">
          {#each extras as [label, value] (label)}
            <dt class="text-gray-600 dark:text-gray-400">{label}</dt>
            <dd class="text-end tabular-nums">{value}</dd>
          {/each}
        </dl>
      </details>
    {/if}
  </div>
{/if}

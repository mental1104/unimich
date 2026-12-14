<script lang="ts">
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import {
    comparisonRows,
    estimateFocusPoints,
    focusZoom,
    photoSettings,
    projectRegion,
    validHistogram,
    type PhotoExif,
  } from '#lib/utils/photo-review.ts';
  import { AssetTypeEnum, type AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiCrosshairs, mdiMagnifyPlusOutline, mdiPinOffOutline, mdiPinOutline } from '@mdi/js';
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

  const key = $derived(`${asset.id}:${asset.checksum}:${asset.thumbhash}`);
  const frame = $derived(review.frame?.key === key && !asset.isEdited && photo ? review.frame : undefined);
  const regions = $derived(Array.isArray(capture?.regions) ? capture.regions : []);
  const target = $derived(regions.find((r) => r.kind === 'af_box') ?? regions.find((r) => r.kind === 'subject'));
  const subject = $derived(target?.kind === 'subject');
  const codes = $derived(regions.filter((r) => r.kind === 'af_point' && r.pointCode).map((r) => r.pointCode));
  const region = $derived(frame && target ? projectRegion(target, exif.orientation, frame) : undefined);
  const points = $derived(frame && !target && codes.length > 0 ? estimateFocusPoints(exif, frame) : []);
  const zoomTarget = $derived(region ?? (points.length === 1 ? points[0] : undefined));
  const estimatedLabel = $derived(
    points.length === 1
      ? points[0].code + ' · ' + $t('photo_review.estimated_points')
      : $t('photo_review.estimated_points'),
  );
  const showRegion = $derived(subject ? review.showSubject : review.showFocus);
  let mask = $state.raw<ImageData>();
  let maskLabel = $state<string>();
  $effect(() => {
    if (!frame) return;
    review.overlay = {
      key,
      region: showRegion ? region : undefined,
      points: showRegion && points.length > 0 ? points : undefined,
      mask,
      label: [
        region && showRegion && subject ? $t('photo_review.subject') : undefined,
        showRegion && points.length > 0 ? estimatedLabel : undefined,
        maskLabel,
      ]
        .filter(Boolean)
        .join(' · '),
    };
    return () => {
      review.overlay = undefined;
    };
  });
  function setRegion(value: boolean) {
    if (subject) review.showSubject = value;
    else review.showFocus = value;
  }
  const zoomed = $derived(assetViewerManager.zoom > 1);
  function zoom() {
    if (!frame || !zoomTarget) return;
    if (zoomed) {
      assetViewerManager.resetZoomState();
      return;
    }
    setRegion(true);
    assetViewerManager.emit(
      'ZoomToRegion',
      focusZoom({ width: frame.containerWidth, height: frame.containerHeight }, frame, zoomTarget),
    );
    review.focusZoomState = assetViewerManager.zoomState;
  }

  const meters = (value?: number) =>
    value !== undefined && Number.isFinite(value)
      ? value.toLocaleString($locale, { maximumFractionDigits: 3 }) + ' m'
      : undefined;
  const describe = (code?: string) => (code ? $t(('photo_review.' + code) as Translations) : undefined);
  const focus = $derived(
    [
      capture?.focusMode?.replaceAll('_', '-').toUpperCase(),
      describe(capture?.afAreaMode),
      meters(capture?.focusDistanceM),
    ]
      .filter(Boolean)
      .join(' · '),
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
    <dl class="grid auto-cols-fr grid-flow-col divide-x divide-gray-200 py-2.5 dark:divide-gray-700" aria-label={label}>
      {#each rows as { name, value, old } (name)}
        <div class="px-1 wrap-anywhere">
          <dt class="text-xs text-gray-600 dark:text-gray-400">{name}</dt>
          <dd class="mt-1 font-medium tabular-nums" class:text-primary={!!old && !!value && old !== value}>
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

{#if settings.exposure.length || settings.whiteBalance.length || capture || histogram || pin}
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
        <div class="divide-y divide-gray-200 rounded-xl bg-gray-100 text-center dark:divide-gray-700 dark:bg-gray-800">
          {@render fields(settings.exposure, comparing?.exposure)}
          {@render fields(settings.whiteBalance, comparing?.whiteBalance, $t('white_balance'))}
        </div>
      </div>
    {/if}
    {#if asset.isEdited && (target || codes.length || histogram)}
      <p class="py-2 text-xs text-gray-600 dark:text-gray-400">{$t('photo_review.edited')}</p>
    {/if}
    {#if focus || status || target || codes.length}
      <section class="space-y-1.5 py-3">
        <div class="flex flex-wrap items-center justify-between gap-1">
          <h3 class="inline-flex items-center gap-1.5 text-sm font-semibold">
            <Icon icon={mdiCrosshairs} size="17" />{$t(subject ? 'photo_review.subject' : 'photo_review.focus')}
          </h3>
          {#if region || points.length}
            <button
              type="button"
              role="switch"
              aria-checked={showRegion}
              class="flex items-center gap-2 rounded-sm py-1 text-xs"
              data-testid="review-focus"
              onclick={() => setRegion(!showRegion)}
            >
              {$t(
                subject
                  ? 'photo_review.show_subject'
                  : points.length > 0
                    ? 'photo_review.show_points'
                    : 'photo_review.show_focus',
              )}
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
        {#if focus}<p>{focus}</p>{/if}
        <div class="flex flex-wrap items-center justify-between gap-1">
          {#if status}<span class="text-xs text-gray-600 dark:text-gray-400">{status}</span>{/if}
          {#if zoomTarget}
            <button
              type="button"
              class="inline-flex items-center gap-1 rounded-sm py-1 font-medium text-primary hover:underline"
              data-testid="review-zoom"
              onclick={zoom}
            >
              <Icon icon={mdiMagnifyPlusOutline} size="16" />{$t(
                zoomed ? 'photo_review.reset' : subject ? 'photo_review.zoom_subject' : 'photo_review.zoom_focus',
              )}
            </button>
          {:else if target && !asset.isEdited}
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
          {#if !asset.isEdited}
            <p class="text-xs text-gray-600 dark:text-gray-400">
              {$t(points.length > 0 ? 'photo_review.point_hint' : 'photo_review.codes_only')}
            </p>
          {/if}
        {/if}
      </section>
    {/if}
    {#if histogram}
      <ReviewHistogram
        {histogram}
        {asset}
        {frame}
        {review}
        onMask={(image, label) => {
          mask = image;
          maskLabel = label;
        }}
      />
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

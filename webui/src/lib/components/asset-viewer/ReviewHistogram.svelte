<script lang="ts">
  import { locale } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { bandRatio, bands, histogramPath, lumaMask, samplePreview, type Histogram } from '#lib/utils/photo-review.ts';
  import { AssetMediaSize, type AssetResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiChartHistogram } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import type { PhotoReviewSession, ReviewFrame } from './photo-review.svelte.ts';

  let {
    histogram,
    asset,
    frame,
    review,
    onMask,
  }: {
    histogram: Histogram;
    asset: AssetResponseDto;
    frame?: ReviewFrame;
    review: PhotoReviewSession;
    onMask: (mask?: ImageData, label?: string) => void;
  } = $props();
  let selected = $state<number>();
  let sample = $state.raw<ReturnType<typeof samplePreview>>();
  let failed = $state(false);
  const active = $derived(!!frame && !review.rgb && selected !== undefined);
  // 始终请求预览端点。查看器放大后可能已切到原图，不能直接读取 imgRef 的像素。
  $effect(() => {
    if (!active || !frame) {
      selected = undefined;
      sample = undefined;
      failed = false;
      return;
    }
    failed = false;
    const current = frame;
    const space = histogram.colorSpace;
    const image = new Image();
    const fail = () => {
      failed = true;
      sample = undefined;
    };
    image.addEventListener('error', fail);
    const load = () => {
      try {
        sample = samplePreview(image, current, space);
        if (!sample) fail();
      } catch {
        fail();
      }
    };
    image.addEventListener('load', load);
    image.src = getAssetMediaUrl({ id: asset.id, size: AssetMediaSize.Preview, cacheKey: asset.thumbhash });
    return () => {
      image.removeEventListener('load', load);
      image.removeEventListener('error', fail);
      image.removeAttribute('src');
    };
  });
  const sampling = $derived(active && sample);
  const bins = $derived(histogram.lumaBins);
  const max = $derived(
    review.rgb ? Math.max(...histogram.redBins, ...histogram.greenBins, ...histogram.blueBins) : Math.max(...bins),
  );
  const source = $derived(
    $t(`photo_review.${histogram.pixelSource}`) +
      ' · ' +
      (histogram.colorSpace === 'srgb' ? 'sRGB' : histogram.colorSpace === 'p3' ? 'Display P3' : histogram.colorSpace),
  );
  const label = (index: number) => $t('photo_review.band', { values: bands[index] });
  const share = $derived.by(() => {
    if (!active || selected === undefined) return;
    return (
      label(selected) +
      ' · ' +
      bandRatio(histogram, bands[selected]).toLocaleString($locale, { style: 'percent', maximumFractionDigits: 2 })
    );
  });
  $effect(() => {
    const activeMask = sampling && selected !== undefined ? lumaMask(sampling, bands[selected]) : undefined;
    onMask(activeMask, activeMask && share ? $t('photo_review.sample') + ' · ' + share : undefined);
    return () => {
      onMask();
    };
  });
  const toggleBand = (index: number) => {
    selected = selected === index ? undefined : index;
  };
  function changeChannel(rgb: boolean) {
    review.rgb = rgb;
    selected = undefined;
    failed = false;
  }
</script>

<section class="space-y-2 py-3" data-testid="review-histogram">
  <div class="flex items-center justify-between gap-2">
    <h3 class="inline-flex items-center gap-1.5 text-sm font-semibold">
      <Icon icon={mdiChartHistogram} size="17" />{$t('photo_review.histogram')}
    </h3>
    <div class="flex rounded-lg bg-gray-100 p-0.5 text-xs dark:bg-gray-800">
      {#each [false, true] as rgb (rgb)}
        <button
          type="button"
          data-testid={rgb ? 'review-rgb' : 'review-luma'}
          class={[
            'rounded-md px-2.5 py-1',
            review.rgb === rgb && 'bg-white font-medium text-primary shadow-sm dark:bg-gray-700',
          ]}
          aria-pressed={review.rgb === rgb}
          onclick={() => changeChannel(rgb)}>{rgb ? 'RGB' : $t('photo_review.luma')}</button
        >
      {/each}
    </div>
  </div>
  <div class="relative rounded-md bg-gray-100 dark:bg-gray-800">
    <svg
      role="img"
      aria-label={source + ' · ' + (review.rgb ? 'RGB' : $t('photo_review.luma')) + ' 0–255'}
      viewBox="0 0 256 80"
      preserveAspectRatio="none"
      class="h-20 w-full"
    >
      {#each [64, 128, 192] as x (x)}
        <path d={'M' + x + ' 0v80'} stroke="currentColor" stroke-width=".5" opacity=".16" />
      {/each}
      {#if review.rgb}
        {#each [histogram.redBins, histogram.greenBins, histogram.blueBins] as channel, i (i)}
          <path
            d={histogramPath(channel, max)}
            fill="currentColor"
            fill-opacity=".18"
            stroke="currentColor"
            stroke-width=".9"
            class={['text-red-500', 'text-emerald-600 dark:text-emerald-400', 'text-blue-500'][i]}
          />
        {/each}
      {:else}
        <path d={histogramPath(bins, max)} class="fill-gray-500 dark:fill-gray-300" />
      {/if}
    </svg>
    {#if frame && !review.rgb}
      <div class="absolute inset-0 grid grid-cols-6">
        {#each bands as _, index (index)}
          <button
            type="button"
            class={[
              'rounded-sm hover:bg-primary/15 focus-visible:outline-2 focus-visible:outline-primary',
              index === selected && 'bg-pink-500/25 ring-1 ring-pink-500 ring-inset',
            ]}
            aria-pressed={index === selected}
            title={label(index)}
            aria-label={label(index)}
            data-testid={'review-band-' + index}
            onclick={() => toggleBand(index)}
          ></button>
        {/each}
      </div>
    {/if}
  </div>
  <div
    class="flex justify-between text-[11px] leading-none text-gray-500 tabular-nums dark:text-gray-400"
    aria-hidden="true"
  >
    <span>0</span><span>64</span><span>128</span><span>192</span><span>255</span>
  </div>
  <div class="flex flex-wrap items-center justify-between gap-1 text-xs">
    <span class="text-gray-600 dark:text-gray-400" data-testid="review-source">{source}</span>
    {#if review.rgb}
      <div class="inline-flex gap-2 font-medium">
        <span class="text-red-600 dark:text-red-400">{$t('photo_review.red')}</span>
        <span class="text-emerald-700 dark:text-emerald-400">{$t('photo_review.green')}</span>
        <span class="text-blue-600 dark:text-blue-400">{$t('photo_review.blue')}</span>
      </div>
    {:else if active}
      <button
        type="button"
        class="py-1 text-primary hover:underline"
        data-testid="review-clear"
        onclick={() => (selected = undefined)}>{$t('photo_review.clear')}</button
      >
    {:else if frame}
      <button type="button" class="py-1 text-primary hover:underline" onclick={() => toggleBand(5)}
        >{$t('photo_review.highlights')}</button
      >
    {/if}
  </div>
  {#if active}
    <div role="status" class="space-y-1 text-xs tabular-nums" data-testid="review-mark">
      <p class="flex items-center gap-2">
        {#if sampling}<span class="size-2 rounded-full bg-pink-500"></span>{/if}{share}
      </p>
      <p class="text-gray-600 dark:text-gray-400">
        {sampling
          ? $t('photo_review.sample') + ' · ' + sampling.colorSpace
          : $t(failed ? 'photo_review.sample_error' : 'loading')}
      </p>
    </div>
  {/if}
</section>

<script lang="ts">
  import { guides } from '#lib/components/asset-viewer/composition-geometry.ts';
  import type { PortraitMeasure } from '#lib/components/asset-viewer/portrait-ranking.ts';
  import type { FramingEntry } from '#lib/queries/framing.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { matchesAspect } from '#lib/utils/photo-review.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { t } from 'svelte-i18n';

  let {
    entry,
    measure,
    grid,
    offset,
    choice,
    disabled,
    onclick,
  }: {
    entry: FramingEntry;
    measure: PortraitMeasure;
    grid: boolean;
    offset: string;
    choice?: number;
    disabled: boolean;
    onclick: () => void;
  } = $props();
  const ratio = $derived(entry.analysis ? entry.analysis.width / entry.analysis.height : 1);
  const lines = $derived(guides(measure.grid));
  const label = $derived($t(`composition_review.${measure.point.kind}`) + ' · ' + offset);
  const src = $derived(getAssetMediaUrl({ id: entry.id, size: AssetMediaSize.Thumbnail, cacheKey: entry.version }));
  let loaded = $state<{ src: string; valid: boolean }>();
  const valid = $derived(loaded?.src === src && loaded.valid);
</script>

<button
  type="button"
  class="tile"
  style:--ratio={ratio}
  {onclick}
  {disabled}
  data-portrait={entry.id}
  aria-label={label}
  title={label}
  aria-pressed={choice === undefined ? undefined : choice >= 0}
>
  <img
    {src}
    loading="lazy"
    alt=""
    onload={({ currentTarget: img }) =>
      (loaded = {
        src,
        valid:
          img instanceof HTMLImageElement &&
          !!entry.analysis &&
          matchesAspect(entry.analysis, { width: img.naturalWidth, height: img.naturalHeight }),
      })}
  />
  {#if grid && valid}
    <svg class="absolute inset-0 size-full" aria-hidden="true" data-testid="portrait-grid">
      {#if measure.axes !== 'y'}
        {#each lines as x (x)}
          <line x1={x * 100 + '%'} x2={x * 100 + '%'} y1="0" y2="100%" />
        {/each}
      {/if}
      {#if measure.axes !== 'x'}
        {#each measure.axes === 'y' ? [measure.target.y] : lines as y (y)}
          <line y1={y * 100 + '%'} y2={y * 100 + '%'} x1="0" x2="100%" />
        {/each}
      {/if}
      <line
        class="delta"
        x1={measure.point.x * 100 + '%'}
        y1={measure.point.y * 100 + '%'}
        x2={measure.target.x * 100 + '%'}
        y2={measure.target.y * 100 + '%'}
      />
      <circle cx={measure.point.x * 100 + '%'} cy={measure.point.y * 100 + '%'} r="5" />
    </svg>
  {/if}
  <span class="badge">{grid ? label : offset}</span>
  {#if choice !== undefined}<span class="pick">{choice === -1 ? '' : 'AB'[choice]}</span>{/if}
</button>

<style>
  .tile {
    position: relative;
    flex: var(--ratio) 0 calc(var(--ratio) * var(--row));
    min-width: min(100%, 110px);
    max-width: 100%;
    aspect-ratio: var(--ratio);
    border-radius: 0.8rem;
    overflow: hidden;
    background: #18191d;
    color: white;
    align-self: center;
  }
  .tile[aria-pressed='true'] {
    outline: 3px solid #5277ee;
    outline-offset: 1px;
  }
  .tile:disabled {
    opacity: 0.65;
  }
  img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .badge,
  .pick {
    position: absolute;
    background: #0009;
    border-radius: 1rem;
    font-size: 0.75rem;
    line-height: 1.4rem;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .badge {
    bottom: 0.5rem;
    max-width: calc(100% - 1rem);
    line-height: 1.15;
    padding-block: 0.3rem;
    inset-inline-start: 0.5rem;
    padding-inline: 0.55rem;
  }
  .pick {
    top: 0.5rem;
    inset-inline-end: 0.5rem;
    border: 2px solid white;
    width: 1.8rem;
    line-height: 1.55rem;
  }
  line,
  circle {
    stroke: white;
    stroke-width: 1.3px;
    filter: drop-shadow(0 1px 2px #000b);
  }
  .delta,
  circle {
    stroke-width: 2px;
    fill: #ffcb54;
  }
  .delta {
    stroke: #ffcb54;
    stroke-dasharray: 4 3;
  }
</style>

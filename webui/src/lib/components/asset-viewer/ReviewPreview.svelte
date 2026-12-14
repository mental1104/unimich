<script lang="ts">
  import type { SubjectChoice, SubjectEntry } from '#lib/queries/framing.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { getNaturalSize, scaleToFit, type Point } from '#lib/utils/container-utils.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { t } from 'svelte-i18n';
  import { containsPoint, hasHeat, measure, normalized, objectAt } from './photography.ts';

  let {
    entry,
    choice,
    lighting,
    edited,
    busy,
    onpick,
    ready = $bindable(false),
  }: {
    entry: SubjectEntry;
    choice: SubjectChoice;
    lighting: boolean;
    edited: boolean;
    busy: boolean;
    onpick: (point: Point) => void;
    ready: boolean;
  } = $props();
  const review = $derived(entry.review);
  const layers = ['markers', 'original', 'heat', 'outline', 'bands'] as const;
  type Layer = (typeof layers)[number];
  let layer = $state<Layer>(lighting ? 'bands' : 'markers');
  const noHeat = $derived(!review.heat || !hasHeat(review));
  const noOutline = $derived(review.objects.every((obj) => !(obj.outline && obj.outline.length >= 3)));
  let failed = $state(false);
  let width = $state(0);
  let height = $state(0);
  let natural = $state({ width: 0, height: 0 });
  const size = $derived(scaleToFit(natural, { width, height }));
  let cursor = $state<Point>();
  const bands = ['top', 'middle', 'bottom'] as const;
  const percent = (n: number) => n * 100 + '%';
  const heatId = $props.id();

  function choose(point: Point) {
    if (layer === 'original') layer = 'markers';
    onpick(point);
  }

  function move(event: KeyboardEvent) {
    const dx = Number(event.key === 'ArrowRight') - Number(event.key === 'ArrowLeft');
    const dy = Number(event.key === 'ArrowDown') - Number(event.key === 'ArrowUp');
    if (!dx && !dy) return;
    event.preventDefault();
    if (layer === 'original') layer = 'markers';
    const from = cursor ?? choice.points.at(-1) ?? { x: 0.5, y: 0.5 };
    cursor = normalized({ x: from.x + dx / 100, y: from.y + dy / 100 });
  }

  function pick(event: MouseEvent & { currentTarget: HTMLButtonElement }) {
    if (!ready || busy) return;
    if (event.detail === 0) {
      choose(cursor ?? { x: 0.5, y: 0.5 });
      return;
    }
    cursor = undefined;
    // 点击标记时只选中它本身，避免生成一个与原落点相差几个像素的新点。
    const marker =
      event.target instanceof HTMLElement
        ? event.target.closest<HTMLElement>('[data-candidate], [data-selected]')
        : null;
    if (marker?.dataset.candidate !== undefined) return choose(review.objects[Number(marker.dataset.candidate)]);
    if (marker?.dataset.selected !== undefined) return choose(choice.points[Number(marker.dataset.selected)]);
    const bounds = event.currentTarget.getBoundingClientRect();
    if (!bounds.width || !bounds.height) return;
    choose(
      normalized({ x: (event.clientX - bounds.left) / bounds.width, y: (event.clientY - bounds.top) / bounds.height }),
    );
  }
</script>

<div class="stage">
  <div class="flex flex-wrap justify-center gap-1">
    {#each layers as option (option)}
      <button
        type="button"
        data-testid={'review-layer-' + option}
        class="rounded-full p-2 text-xs hover:bg-white/10 aria-pressed:bg-white/15 aria-pressed:text-sky-200 sm:px-3 md:text-sm"
        aria-pressed={layer === option}
        onclick={() => {
          cursor = undefined;
          layer = option;
        }}>{$t(`photography.${option}`)}</button
      >
    {/each}
  </div>
  <div class="relative grid min-h-0 place-items-center" bind:clientWidth={width} bind:clientHeight={height}>
    {#if failed}
      <p role="alert">
        {$t('composition_review.error')}
        <button type="button" class="ms-3 text-sky-200" onclick={() => (failed = false)}>{$t('retry')}</button>
      </p>
    {:else}
      {#if !ready}<p class="absolute" role="status">{$t('loading')}</p>{/if}
      <button
        type="button"
        class="relative block cursor-crosshair focus-visible:outline-2 focus-visible:outline-sky-300"
        style:width={size.width + 'px'}
        style:height={size.height + 'px'}
        aria-label={$t('photography.pick')}
        data-testid="review-point"
        disabled={!ready || busy}
        onclick={pick}
        onkeydown={move}
        onblur={() => (cursor = undefined)}
      >
        <img
          src={getAssetMediaUrl({ id: entry.id, cacheKey: entry.version, size: AssetMediaSize.Preview })}
          alt=""
          draggable="false"
          class="absolute inset-0 size-full select-none"
          onload={(event) => {
            natural = getNaturalSize(event.currentTarget as HTMLImageElement);
            ready = true;
          }}
          onerror={() => {
            ready = false;
            failed = true;
          }}
        />
        {#if layer === 'heat' && !noHeat}
          <svg aria-hidden="true" class="absolute inset-0 size-full" viewBox="0 0 64 64" preserveAspectRatio="none">
            <defs>
              <filter id={heatId} color-interpolation-filters="sRGB">
                <!-- 灰度决定颜色与透明度，低响应区域保留底图。 -->
                <feColorMatrix values="1 0 0 0 0  0 1 0 0 0  0 0 1 0 0  1 0 0 0 0" />
                <feComponentTransfer>
                  <feFuncR type="table" tableValues="0 .45 1 1 1" />
                  <feFuncG type="table" tableValues="0 .07 .14 .55 1" />
                  <feFuncB type="table" tableValues="0 .53 .1 .02 .36" />
                  <feFuncA type="table" tableValues="0 .35 .58 .72 .85" />
                </feComponentTransfer>
              </filter>
            </defs>
            <image
              href={'data:image/png;base64,' + review.heat}
              width="64"
              height="64"
              filter={'url(#' + heatId + ')'}
            />
          </svg>
        {:else if layer === 'outline' && !noOutline}
          <svg aria-hidden="true" class="absolute inset-0 size-full" viewBox="0 0 1 1" preserveAspectRatio="none">
            {#each review.objects as obj, index (index)}
              {#if obj.outline && obj.outline.length >= 3}
                {const color = $derived(containsPoint(choice.points, obj) ? '#40cdff' : '#fff')}
                <polygon
                  points={obj.outline.map((p) => p.x + ',' + p.y).join(' ')}
                  stroke={color}
                  fill={color}
                  fill-opacity="0.12"
                  stroke-width="2"
                  vector-effect="non-scaling-stroke"
                />
              {/if}
            {/each}
          </svg>
          {#each review.objects as obj, index (index)}
            {#if !containsPoint(choice.points, obj)}
              <span class="marker" data-candidate={index} style:left={percent(obj.x)} style:top={percent(obj.y)}
                >{index + 1}</span
              >
            {/if}
          {/each}
        {:else if layer === 'bands'}
          <span class="absolute inset-0 grid grid-rows-3 divide-y divide-dashed divide-white/85 text-xs">
            {#each bands as band, index (band)}
              <span class="flex items-center px-2">
                <span class="rounded-sm bg-black/70 px-2 py-1"
                  >{$t(`photography.${band}`)} · {measure(review.bands[index])}</span
                >
              </span>
            {/each}
          </span>
        {/if}
        {#if layer !== 'original' && (edited || layer !== 'bands')}
          {#each choice.points as point, i (i)}
            {const object = $derived(objectAt(review, point))}
            <span class="marker selected" data-selected={i} style:left={percent(point.x)} style:top={percent(point.y)}
              >{object >= 0 ? object + 1 : '•'}</span
            >
          {/each}
        {/if}
        {#if cursor}
          <span class="marker cursor" style:left={percent(cursor.x)} style:top={percent(cursor.y)}></span>
        {/if}
      </button>
    {/if}
  </div>
  <p class="text-center text-xs text-slate-300">
    {#if layer === 'heat'}
      {$t(noHeat ? 'photography.no_heat' : 'photography.heat_help')}
    {:else if layer === 'outline'}
      {$t(noOutline ? 'photography.no_outline' : 'photography.outline_help')}
    {:else if layer === 'bands'}
      {$t('photography.bands_help')}
    {:else}
      {$t('photography.pick')}
    {/if}
  </p>
</div>

<style>
  .stage {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: auto minmax(0, 1fr) auto;
    gap: 12px;
    padding: 12px;
    height: 100%;
    min-width: 0;
    background: #0e1117;
    color: #edf0f6;
    overflow: hidden;
    user-select: none;
  }
  .marker {
    position: absolute;
    transform: translate(-50%, -50%);
    width: 23px;
    height: 23px;
    border: 2px solid white;
    border-radius: 50%;
    background: #111827d9;
    font-size: 12px;
    font-weight: 600;
    line-height: 19px;
    box-shadow: 0 1px 5px #0009;
  }
  .selected {
    color: #082f49;
    background: #65deff;
    border-color: #fff;
    box-shadow:
      0 0 0 4px #22b8ec4d,
      0 1px 5px #0009;
  }
  .cursor {
    pointer-events: none;
    width: 30px;
    height: 30px;
    background: transparent;
    border-color: #ffe08d;
  }
</style>

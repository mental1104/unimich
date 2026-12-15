<script lang="ts">
  import PortraitDistances from '#lib/components/asset-viewer/PortraitDistances.svelte';
  import { queryClient } from '#lib/queries/client.ts';
  import { getSubjectQuery } from '#lib/queries/framing.query.ts';
  import type { ResearchSample } from '#lib/queries/photography.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { getNaturalSize, scaleToFit } from '#lib/utils/container-utils.ts';
  import { samplePreview } from '#lib/utils/photo-review.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { t, type Translations } from 'svelte-i18n';
  import ThirdGuides from './ThirdGuides.svelte';
  import { compact, thirdLines } from './visual.ts';

  let {
    owner,
    photo,
    field,
    hidden = false,
    open,
    onRatio,
    bucket,
  }: {
    owner: string;
    photo: ResearchSample;
    field: string;
    hidden?: boolean;
    onRatio?: (value: number) => void;
    open?: (id: string) => Promise<void>;
    bucket?: string;
  } = $props();
  const evidence = $derived(photo.evidence);
  const directional = $derived(thirdLines.includes(field));
  const spatial = $derived(
    directional ||
      field === 'placement' ||
      field === 'coverage' ||
      field.startsWith('outline') ||
      field.startsWith('margin'),
  );
  const paths = $derived(spatial ? evidence?.outlines : undefined);
  const guide = $derived(field === 'coverage' ? undefined : evidence?.guide);
  const thirds = $derived(field === 'thirds' || field === 'thirdsLine');
  const body = $derived(['shot', 'spaceTop', 'bodyHeight'].includes(field));
  const regions = $derived(['subjectArea', 'subjectDelta', 'light', 'role'].includes(field));
  const point = $derived(thirds ? evidence?.anchor : field === 'position' ? evidence?.subject : undefined);
  const points = $derived(evidence?.points ?? []);
  const box = $derived(
    (points.find((p) => p.kind === 'silhouette' && p.box) ?? points.find((p) => p.kind === 'person' && p.box))?.box,
  );
  const detail = createQuery(
    () => ({ ...getSubjectQuery(owner, photo), enabled: regions && !!evidence?.review, retry: false }),
    () => queryClient,
  );
  const review = $derived(detail.data?.review);
  const objects = $derived(
    review?.picks.map((i) => review.objects[i]).filter((o) => o && (field !== 'subjectDelta' || o.delta !== null)) ??
      [],
  );
  let width = $state(0),
    height = $state(0),
    natural = $state({ width: 0, height: 0 }),
    failed = $state(false),
    held = $state(false);
  const size = $derived(scaleToFit(natural, { width, height }));
  const w = $derived(size.width),
    h = $derived(size.height);
  const refX = $derived(point && point.x > 0.5 ? 2 / 3 : 1 / 3);
  const refY = $derived(point && point.y > 0.5 ? 2 / 3 : 1 / 3);
  const percent = (n: number) => (100 * Math.abs(n)).toFixed(1) + '%';
  const annotation = $derived.by(() => {
    if (evidence?.portraitGuide) {
      const g = evidence.portraitGuide;
      if (field === 'portraitZone')
        return $t(
          bucket?.startsWith('gold') || bucket?.startsWith('cross') ? 'photoStudy.goldHint' : 'photoStudy.zoneHint',
        );
      if (g.layout === 'axisCenter') return $t('photoStudy.axisHint');
      if (g.source === 'group') return $t('photoStudy.groupHint');
      if (g.source === 'outline') return $t('photoStudy.outlineHint');
      return $t(
        g.point
          ? 'photoStudy.pointHint'
          : g.eyes
            ? 'photoStudy.eyeHint'
            : g.head
              ? 'photoStudy.faceHint'
              : 'photoStudy.axisHint',
      );
    }
    if (spatial) {
      if (!paths?.length) return $t('photoStudy.unavailable');
      if (field === 'placement' && typeof photo.x === 'string')
        return $t(('photoStudy.layout_' + photo.x) as Translations) + (guide ? ' · ' + $t('photoStudy.torso') : '');
      if (directional && typeof photo.x === 'string') {
        const label = $t(('photography_research.fields.' + field) as Translations);
        if (guide && (photo.x === 'near' || photo.x === 'far')) {
          const gap = Math.abs(guide.from.x - guide.to.x) + Math.abs(guide.from.y - guide.to.y);
          return label + ' · ' + $t('photoStudy.guideGap', { values: { value: gap < 0.001 ? '<0.1%' : percent(gap) } });
        }
        return label + ' · ' + $t(('photoStudy.third_' + photo.x) as Translations);
      }
      if (field === 'coverage') return $t('photoStudy.mark');
      if (typeof photo.x !== 'number') return '';
      const value = photo.x > 0 && photo.x < 0.1 ? '<0.1%' : photo.x.toFixed(1) + '%';
      if (field.startsWith('margin')) return value;
      if (!guide) return '';
      const horizontal = $t(guide.to.x < 0.5 ? 'photoStudy.left' : 'photoStudy.right');
      const target =
        field === 'outlineLine'
          ? horizontal
          : horizontal + ' · ' + $t(guide.to.y < 0.5 ? 'photoStudy.top' : 'photoStudy.bottom');
      return (
        target +
        ' · ' +
        (photo.x < 0.000001
          ? $t(field === 'outlineLine' ? 'photoStudy.touches' : 'photoStudy.covers')
          : $t('photoStudy.gap', { values: { value } }))
      );
    }
    if (point && thirds) {
      const horizontal =
        (refX > 0.5 ? $t('photoStudy.right') : $t('photoStudy.left')) +
        ' ' +
        (point.x < refX ? '←' : '→') +
        percent(point.x - refX);
      return field === 'thirdsLine'
        ? horizontal
        : horizontal +
            '  ·  ' +
            (refY > 0.5 ? $t('photoStudy.bottom') : $t('photoStudy.top')) +
            ' ' +
            (point.y < refY ? '↑' : '↓') +
            percent(point.y - refY);
    }
    if (point) return 'X ' + percent(point.x) + '  ·  Y ' + percent(point.y);
    if (typeof photo.x === 'number') {
      if (['subjectArea', 'bodyHeight', 'spaceTop'].includes(field)) return photo.x.toFixed(1) + '%';
      if (field === 'subjectDelta')
        return (
          (photo.x < 0 ? $t('photoStudy.darker') : photo.x > 0 ? $t('photoStudy.brighter') : '') +
          '  ΔL* ' +
          photo.x.toFixed(1)
        );
      return (
        (field === 'iso' ? 'ISO ' : '') +
        compact(field, photo.x) +
        ({ focal: ' mm', shutter: ' s', ev: ' EV' }[field] ?? '')
      );
    }
    return field === 'hour' ? photo.x + ':00' : '';
  });
  let down = 0;
  let preview = $state<HTMLImageElement>();
  let heat = $state(false),
    unavailable = $state(false);
  function draw(canvas: HTMLCanvasElement) {
    if (!preview) return;
    try {
      const pixels = samplePreview(preview, natural);
      const ctx = canvas.getContext('2d');
      if (!pixels || !ctx) {
        unavailable = true;
        return;
      }
      canvas.width = pixels.width;
      canvas.height = pixels.height;
      const map = ctx.createImageData(pixels.width, pixels.height);
      // 这里只标记缩略预览接近黑白端点的像素，不能推断原始文件曝光。
      for (const [i, y] of pixels.luma.entries()) {
        if (y < 0) continue;
        if (y <= 5) map.data.set([50, 110, 255, 220], 4 * i);
        else if (y >= 250) map.data.set([255, 83, 60, 220], 4 * i);
        else map.data.set([y, 190 - Math.abs(y - 128), 255 - y, 106], 4 * i);
      }
      ctx.putImageData(map, 0, 0);
    } catch {
      unavailable = true;
    }
  }
  const marked = $derived(!!paths?.length || !!point || (body && points.length > 0) || (regions && !!review));
</script>

<div
  class="relative grid h-full min-h-0 place-items-center overflow-hidden rounded-2xl bg-[#111619] text-white"
  bind:clientWidth={width}
  bind:clientHeight={height}
>
  {#if failed}<button type="button" onclick={() => (failed = false)}>{$t('retry')}</button>
  {:else}
    <button
      type="button"
      data-testid="evidence"
      class="relative block touch-manipulation select-none"
      aria-label={$t(open ? 'photoStudy.detail' : 'photoStudy.hold')}
      onclick={(e) => {
        if (open && (e.detail === 0 || performance.now() - down < 420)) void open(photo.id);
      }}
      style:width={w + 'px'}
      style:height={h + 'px'}
      onpointerdown={(e) => {
        down = performance.now();
        if (e.target instanceof Element && e.target.closest('button') !== e.currentTarget) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        held = true;
      }}
      onlostpointercapture={() => (held = false)}
      onkeydown={(e) => {
        if (e.key === ' ' || e.key === 'Enter') held = true;
      }}
      onkeyup={() => (held = false)}
      onblur={() => (held = false)}
    >
      <img
        bind:this={preview}
        src={getAssetMediaUrl({ id: photo.id, cacheKey: photo.version, size: AssetMediaSize.Preview })}
        alt=""
        draggable="false"
        class="absolute inset-0 size-full"
        onload={(e) => {
          natural = getNaturalSize(e.currentTarget as HTMLImageElement);
          if (natural.height) onRatio?.(natural.width / natural.height);
        }}
        onerror={() => (failed = true)}
      />
      {#if heat && w && !hidden && !held && !unavailable}<canvas
          class="pointer-events-none absolute inset-0 size-full"
          use:draw
        ></canvas>{/if}
      {#if evidence?.portraitGuide && !held && !hidden}
        <PortraitDistances {bucket} guide={evidence.portraitGuide} width={w} height={h} />
      {:else if w && marked && !held && !hidden}
        <svg
          class="pointer-events-none absolute inset-0 size-full"
          aria-hidden="true"
          data-testid="guides"
          fill="none"
          stroke-width="2"
          stroke="#ffbf55"
          style="filter:drop-shadow(0 1px 2px #000a)"
        >
          {#if paths?.length}
            {#each paths as path, i (i)}
              <polygon
                data-testid="subject-outline"
                points={path.map((p) => p.x * w + ',' + p.y * h).join(' ')}
                fill="#ffbf5526"
                stroke-linejoin="round"
              />
            {/each}
            {#if (directional || field === 'placement') && typeof photo.x === 'string'}
              <ThirdGuides {field} {paths} {w} {h} {guide} bucket={photo.x} />
            {:else if field === 'coverage' && bucket}
              <rect
                data-testid="covered-cell"
                x={(Number(bucket[0]) * w) / 10}
                y={(Number(bucket[2]) * h) / 10}
                width={w / 10}
                height={h / 10}
                stroke="#56ead1"
                fill="#56ead12e"
              />
            {:else if guide}
              {#if field.startsWith('outline')}
                <line stroke="#56ead1" x1={guide.to.x * w} x2={guide.to.x * w} y1="0" y2={h} />
                {#if field === 'outlineCross'}<line
                    stroke="#56ead1"
                    x1="0"
                    x2={w}
                    y1={guide.to.y * h}
                    y2={guide.to.y * h}
                  />{/if}
              {/if}
              <line
                data-testid="outline-gap"
                x1={guide.from.x * w}
                y1={guide.from.y * h}
                x2={guide.to.x * w}
                y2={guide.to.y * h}
                stroke-dasharray="4 3"
                stroke="white"
              />
              <circle cx={guide.to.x * w} cy={guide.to.y * h} r="5" fill="#56ead1" stroke="white" />
            {/if}
          {/if}
          {#if point}
            {#if thirds}
              <g stroke="#56ead1" stroke-width="1.6">
                <line x1={w * refX} x2={w * refX} y1="0" y2={h} />
                {#if field === 'thirds'}<line y1={h * refY} y2={h * refY} x1="0" x2={w} />{/if}
                <circle cx={w * refX} cy={h * (field === 'thirds' ? refY : point.y)} r="5" fill="#56ead1" />
              </g>
              <path
                d={'M' +
                  w * refX +
                  ' ' +
                  h * (field === 'thirds' ? refY : point.y) +
                  ' L' +
                  w * refX +
                  ' ' +
                  h * point.y +
                  ' H' +
                  w * point.x}
                stroke-dasharray="5 4"
              />
            {:else}
              <path d={'M0 ' + point.y * h + 'H' + w + 'M' + w * point.x + ' 0V' + h} stroke-dasharray="4 5" />
            {/if}
            <circle cx={point.x * w} cy={point.y * h} r="10" /><circle
              cx={point.x * w}
              cy={point.y * h}
              r="3"
              fill="#ffbf55"
            />
          {/if}
          {#if body}
            {#each points as p, i (i)}
              {#if p.box && ['person', 'silhouette', 'face'].includes(p.kind)}
                <rect x={p.box.x * w} y={p.box.y * h} width={p.box.width * w} height={p.box.height * h} rx="4" />
              {:else if ['shoulders', 'hips', 'knees', 'ankles'].includes(p.kind)}<circle
                  cx={p.x * w}
                  cy={p.y * h}
                  r="4"
                  fill="#ffbf55"
                />{/if}
            {/each}
            {#if field === 'spaceTop' && box}
              <path stroke="#56ead1" d={'M' + (box.x + box.width / 2) * w + ' 0V' + box.y * h + 'm-9 0h18'} />
            {/if}
          {/if}
          {#if regions}
            {#each objects as o, i (i)}
              {#if o.outline && o.outline.length >= 3}
                <polygon
                  data-testid="outline"
                  points={o.outline.map((p) => p.x * w + ',' + p.y * h).join(' ')}
                  fill="#ffbf5538"
                />
              {:else}<circle cx={o.x * w} cy={o.y * h} r="12" />{/if}
              {#if o.delta !== null && field !== 'subjectArea'}<text
                  x={Math.max(40, Math.min(w - 40, o.x * w))}
                  y={Math.max(20, o.y * h)}
                  text-anchor="middle"
                  stroke="#101719"
                  stroke-width="4"
                  fill="white"
                  paint-order="stroke"
                  font-size="14">Δ {o.delta.toFixed(1)}</text
                >{/if}
            {/each}
            {#if field === 'light' && review?.bands.length === 3}
              {#each review.bands as band, i (i)}
                <line x1="0" x2={w} y1={(h * i) / 3} y2={(h * i) / 3} stroke="#56ead1" stroke-dasharray="5 5" />
                <text
                  x="12"
                  y={(h * (i + 0.5)) / 3}
                  stroke="#101719"
                  stroke-width="4"
                  paint-order="stroke"
                  fill="white"
                  font-size="13">L* {Math.round(band)}</text
                >
              {/each}
            {/if}
          {/if}
        </svg>
      {/if}
    </button>
    {#if regions && w && !hidden && !held}<button
        type="button"
        class="absolute top-3 right-3 rounded-full bg-black/65 px-3 py-2 text-xs"
        aria-pressed={heat}
        disabled={unavailable}
        onclick={() => (heat = !heat)}
        >{$t(unavailable ? 'photoStudy.unavailable' : heat ? 'photoStudy.mapOn' : 'photoStudy.map')}</button
      >{/if}
    {#if !held && !hidden && w > 0}
      <div
        class="pointer-events-none absolute inset-x-0 bottom-0 flex flex-wrap items-center justify-between gap-1 bg-linear-to-t from-black/85 to-transparent px-4 pt-8 pb-3 text-xs tabular-nums"
      >
        <strong>{annotation}</strong>
        {#if marked || evidence?.portraitGuide}<span>{$t('photoStudy.hold')}</span
          >{:else if regions && !detail.isFetching}<span>{$t('photoStudy.unavailable')}</span>{/if}
      </div>
    {/if}
  {/if}
</div>

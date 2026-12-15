<script lang="ts">
  import type { PortraitGuide } from '#lib/queries/framing.query.ts';
  import { t } from 'svelte-i18n';

  let {
    bucket = '',
    guide: primary,
    width: w,
    height: h,
    readoutTop = 8,
  }: { bucket?: string; guide: PortraitGuide; width: number; height: number; readoutTop?: number } = $props();
  let scenic = $state(false);
  const g = $derived(scenic && primary.scenic ? primary.scenic : primary);
  const x = $derived(g.target.x * w),
    y = $derived(g.target.y * h);
  const center = $derived(
    g.layout === 'axisCenter' || g.layout === 'pointCenter' || bucket === 'pointMid' || bucket === 'pointMidLow',
  );
  const zone = $derived(/^(grid|heat|gold|cross|far)/.test(bucket) && !scenic);
  const side = $derived(bucket.startsWith('grid') ? 3 : 10);
  const cell = $derived(Number(bucket.replace(/^\D+/, '')));
  const rx = $derived(center ? 0.5 : g.reference.x);
  const u = $derived(rx * w),
    v = $derived((center && g.point ? 0.5 : g.reference.y) * h);
  const mid = $derived(g.axis && !g.point ? ((g.axis.from.y + g.axis.to.y) * h) / 2 : y);
  const foot = $derived(g.body.to.y * h);
  const size = $derived(Math.min(16, Math.max(11, w / 32)));
  const pct = (value: number) => (100 * Math.abs(value)).toFixed(1) + '%';
  const dx = $derived(pct(g.target.x - rx));
  const dy = $derived(pct(g.target.y - (center && g.point ? 0.5 : g.reference.y)));
  const clamp = (z: number, min: number, max: number) => Math.max(min, Math.min(max, z));
</script>

{#if w && h}
  <svg
    class="pointer-events-none absolute inset-0 size-full"
    data-testid="portrait-distances"
    aria-hidden="true"
    fill="none"
    stroke="white"
    style="filter:drop-shadow(0 1px 2px #000b)"
  >
    {#if zone}
      {#if bucket.startsWith('far')}
        <rect x={bucket === 'farLeft' ? 0 : w * 0.8} width={w * 0.2} height={h} fill="#68e6d522" stroke="#68e6d5" />
      {:else if bucket.startsWith('gold') || bucket.startsWith('cross')}
        {#each [0.381966, 0.618034] as n, i (n)}
          <line
            x1={n * w}
            x2={n * w}
            y1="0"
            y2={h}
            stroke={cell % 2 === i ? '#68e6d5' : '#ffffff60'}
            stroke-width="2"
          />
          {#if bucket.startsWith('cross')}<line
              y1={n * h}
              y2={n * h}
              x1="0"
              x2={w}
              stroke={Math.floor(cell / 2) === i ? '#68e6d5' : '#ffffff60'}
              stroke-width="2"
            />{/if}
        {/each}
      {:else}
        <rect
          x={((cell % side) * w) / side}
          y={(Math.floor(cell / side) * h) / side}
          width={w / side}
          height={h / side}
          fill="#68e6d522"
          stroke="#68e6d5"
          stroke-width="2"
        />
      {/if}
      <circle cx={x} cy={mid} r="5" fill="#ffc56b" />
    {:else}
      {#each [1, 2] as n (n)}
        <path d={'M' + (w * n) / 3 + ' 0V' + h + 'M0 ' + (h * n) / 3 + 'H' + w} stroke-dasharray="5 5" opacity=".6" />
      {/each}
      <path
        d={'M' + u + ' 0V' + h + (center && !g.point ? '' : 'M0 ' + v + 'H' + w)}
        stroke="#68e6d5"
        opacity=".9"
        stroke-width="1.7"
      />
      {#if !center || g.point}<circle cx={u} cy={v} r="6" stroke-width="2" stroke="#68e6d5" />{/if}
      {#if g.axis && !g.point}
        <line
          x1={g.axis.from.x * w}
          y1={g.axis.from.y * h}
          x2={g.axis.to.x * w}
          y2={g.axis.to.y * h}
          stroke="#ffc56b"
          stroke-linecap="round"
          stroke-width="4"
        />
      {/if}
      {#if g.point}
        {const left = $derived(g.body.from.x * w)}
        {const right = $derived(g.body.to.x * w)}
        {const top = $derived(g.body.from.y * h)}
        {const edge = $derived(Math.min(18, (right - left) * 0.28, (foot - top) * 0.28))}
        <g data-testid="portrait-bounds" stroke="#ffc56b" stroke-width="2" stroke-linecap="round">
          {#each [[left, top, 1, 1], [right, top, -1, 1], [right, foot, -1, -1], [left, foot, 1, -1]] as corner, i (i)}
            <path
              d={'M' + (corner[0] + corner[2] * edge) + ' ' + corner[1] + 'H' + corner[0] + 'v' + corner[3] * edge}
            />
          {/each}
        </g>
      {:else if g.head}
        <circle cx={g.head.x * w} cy={y} r="7" stroke="#ffc56b" stroke-width="2" />
      {/if}
      <path d={'M' + x + ' ' + mid + 'H' + u} stroke-width="2.2" />
      <circle cx={x} cy={mid} r="3" fill="#ffc56b" stroke="none" />
      {#if g.point || (g.head && !center)}
        <path
          d={'M' + (g.head ? g.head.x * w : x) + ' ' + y + 'H' + u + 'V' + v}
          stroke-dasharray="3 3"
          stroke-width="2"
        />
      {/if}
      {#if g.lesson === 'footTight'}
        <path d={'M' + g.body.from.x * w + ' ' + foot + 'H' + g.body.to.x * w} stroke="#ff9568" stroke-width="4" />
      {/if}
    {/if}</svg
  >
  <div
    class="pointer-events-none absolute inset-x-0 flex flex-wrap justify-center gap-1 font-medium text-white tabular-nums"
    style:top={readoutTop + 'px'}
    style:font-size={size + 'px'}
    data-testid="portrait-readout"
  >
    {#if zone}<span class="rounded-full bg-black/75 px-2 py-1">X {pct(g.target.x)} · Y {pct(mid / h)}</span>{:else}
      <span class="rounded-full bg-black/75 px-2 py-1"
        >{$t(center ? 'photoStudy.midLine' : g.reference.x < 0.5 ? 'photoStudy.leftLine' : 'photoStudy.rightLine')}
        {dx}</span
      >
      {#if g.point || (g.head && !center)}<span class="rounded-full bg-black/75 px-2 py-1"
          >{$t(center ? 'photoStudy.midLine' : g.reference.y < 0.5 ? 'photoStudy.upperLine' : 'photoStudy.lowerLine')}
          {dy}</span
        >{/if}
    {/if}{#if primary.scenic}<button
        type="button"
        class="pointer-events-auto min-h-9 rounded-full bg-black/80 px-3 text-white"
        aria-pressed={scenic}
        onclick={(event) => {
          event.stopPropagation();
          scenic = !scenic;
        }}>{scenic ? $t('photoStudy.torso') : $t('gear.shot_environment')} ⇄</button
      >{/if}
    {#if g.source === 'group' || g.source === 'outline'}<span class="rounded-full bg-black/75 px-2 py-1"
        >{$t(g.source === 'group' ? 'gear.shot_group' : 'photoStudy.layout_pointOutline')}</span
      >{/if}
  </div>
  {#if g.lesson === 'footTight'}
    <span
      class="pointer-events-none absolute rounded-lg bg-black/80 px-2 py-1 text-xs text-white"
      style:bottom="11%"
      style:left={clamp(g.body.to.x * 100, 3, 65) + '%'}>{$t('photoStudy.foot')} {pct(1 - g.body.to.y)}</span
    >
  {/if}
{/if}

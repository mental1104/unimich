<script lang="ts">
  import { t, type Translations } from 'svelte-i18n';
  import { percentage } from './gear.ts';
  import type { Frame, Pick } from './thirds.ts';

  let { data, selected, pick, scale }: { data: Frame; scale?: number; selected: Pick; pick: (v: Pick) => void } =
    $props();
</script>

<div class="relative aspect-video overflow-hidden rounded-2xl bg-[#132934]" data-testid="third-map">
  <svg class="absolute inset-0 size-full" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
    <defs
      ><filter id={'blur-' + data.metric} x="-60%" y="-60%" width="220%" height="220%"
        ><feGaussianBlur stdDeviation="5" /></filter
      ></defs
    >
    <g filter={'url(#blur-' + data.metric + ')'}>
      {#each data.tiles as cell (cell.bucket)}<rect
          x={Number(cell.bucket[0]) * 10}
          y={Number(cell.bucket[2]) * 10}
          width="10"
          height="10"
          fill="#30b5a6"
          opacity={cell[data.metric] / (scale ? scale * data.total : data.peak)}
        />{/each}
    </g>
    {#each data.lines as line, i (line.field)}
      {const p = $derived((((i % 2) + 1) * 100) / 3)}
      <line
        x1={i < 2 ? p : 0}
        x2={i < 2 ? p : 100}
        y1={i < 2 ? 0 : p}
        y2={i < 2 ? 100 : p}
        stroke={selected.field === line.field ? '#99ffef' : 'white'}
        stroke-opacity={selected.field === line.field ? 1 : 0.46}
        stroke-width={selected.field === line.field ? 2 : 1}
        vector-effect="non-scaling-stroke"
      />
    {/each}
  </svg>
  {#each data.dots as dot, i (dot.bucket)}
    {const label = $derived(
      $t(('photoStudy.third_' + dot.bucket) as Translations) +
        ' · ' +
        dot.n +
        ' / ' +
        dot.total +
        ' · ' +
        percentage(dot.n, dot.total),
    )}
    <button
      type="button"
      class="absolute grid size-12 -translate-1/2 place-items-center rounded-full focus-visible:outline-white"
      style:left={(i < 2 ? 100 / 3 : 200 / 3) + '%'}
      style:top={(i % 2 ? 200 / 3 : 100 / 3) + '%'}
      title={label}
      aria-label={label}
      disabled={!dot.n}
      aria-pressed={selected.bucket === dot.bucket ||
        (selected.bucket === 'both' &&
          (selected.field === dot.field || selected.field === (i % 2 ? 'thirdBottom' : 'thirdTop')))}
      onclick={() => pick(dot.pick)}
    >
      <span
        class="block aspect-square rounded-full border border-white shadow-md"
        style:width={6 + 36 * Math.sqrt(dot.share) + 'px'}
        style:background={dot.n ? '#ffe0a4' : '#122633'}
      ></span></button
    >
  {/each}
</div>

<style>
  button[aria-pressed='true'] span,
  button:hover:not(:disabled) span {
    outline: 2px solid white;
    outline-offset: 4px;
  }
</style>

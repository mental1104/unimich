<script lang="ts">
  import type { PortraitGuide } from '#lib/queries/framing.query.ts';
  import { t } from 'svelte-i18n';

  let { guide: primary, width: w, height: h }: { guide: PortraitGuide; width: number; height: number } = $props();
  let scenic = $state(false);
  const g = $derived(scenic && primary.scenic ? primary.scenic : primary);
  const x = $derived(g.target.x * w),
    y = $derived(g.target.y * h);
  const u = $derived(g.reference.x * w),
    v = $derived(g.reference.y * h);
  const mid = $derived(g.axis && !g.point ? ((g.axis.from.y + g.axis.to.y) * h) / 2 : y);
  const foot = $derived(g.body.to.y * h);
  const size = $derived(Math.min(16, Math.max(11, w / 32)));
  const pct = (value: number) => (100 * Math.abs(value)).toFixed(1) + '%';
  const dx = $derived(pct(g.target.x - g.reference.x));
  const dy = $derived(pct(g.target.y - g.reference.y));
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
    {#each [1, 2] as n (n)}
      <path d={'M' + (w * n) / 3 + ' 0V' + h + 'M0 ' + (h * n) / 3 + 'H' + w} stroke-dasharray="5 5" opacity=".6" />
    {/each}
    <path d={'M' + u + ' 0V' + h + 'M0 ' + v + 'H' + w} stroke="#68e6d5" opacity=".9" stroke-width="1.7" />
    <circle cx={u} cy={v} r="6" stroke-width="2" stroke="#68e6d5" />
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
      <circle
        cx={x}
        cy={y}
        r={Math.max(10, Math.max((g.body.to.y - g.body.from.y) * h, (g.body.to.x - g.body.from.x) * w) * 0.58)}
        stroke-width="2"
        stroke="#ffc56b"
      />
    {:else if g.head}
      <circle cx={g.head.x * w} cy={y} r="7" stroke="#ffc56b" stroke-width="2" />
    {/if}
    <path d={'M' + x + ' ' + mid + 'H' + u} stroke-width="2.2" />
    <circle cx={x} cy={mid} r="3" fill="#ffc56b" stroke="none" />
    {#if g.point || g.head}
      <path
        d={'M' + (g.head ? g.head.x * w : x) + ' ' + y + 'H' + u + 'V' + v}
        stroke-dasharray="3 3"
        stroke-width="2"
      />
    {/if}
    {#if g.lesson === 'footTight'}
      <path d={'M' + g.body.from.x * w + ' ' + foot + 'H' + g.body.to.x * w} stroke="#ff9568" stroke-width="4" />
    {/if}
  </svg>
  <div
    class="pointer-events-none absolute inset-x-0 top-2 flex flex-wrap justify-center gap-1 font-medium text-white tabular-nums"
    style:font-size={size + 'px'}
    data-testid="portrait-readout"
  >
    <span class="rounded-full bg-black/75 px-2 py-1"
      >{$t(g.reference.x < 0.5 ? 'photoStudy.leftLine' : 'photoStudy.rightLine')} {dx}</span
    >
    {#if g.point || g.head}<span class="rounded-full bg-black/75 px-2 py-1"
        >{$t(g.reference.y < 0.5 ? 'photoStudy.upperLine' : 'photoStudy.lowerLine')} {dy}</span
      >{/if}
    {#if primary.scenic}<button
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

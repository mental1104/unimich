<script lang="ts">
  import { t, type Translations } from 'svelte-i18n';
  import { percentage } from './gear.ts';
  import type { Frame, Pick } from './thirds.ts';

  let { data, selected, pick, scale }: { data: Frame; selected: Pick; pick: (p: Pick) => void; scale?: number } =
    $props();
</script>

<div
  class="grid aspect-video grid-cols-3 grid-rows-3 gap-px overflow-hidden rounded-2xl bg-[#526770] text-white"
  data-testid="third-map"
>
  {#each data.cells as cell (cell.bucket)}
    {const label = $derived($t(('photoStudy.layout_' + cell.bucket) as Translations))}
    {const share = $derived(percentage(cell.n, data.total))}
    <button
      type="button"
      class="relative grid min-h-0 place-items-center bg-[#122632] text-xs disabled:text-white/35"
      data-testid={'place-' + cell.bucket}
      title={label + ' · ' + cell.n + ' / ' + data.total + ' · ' + share}
      aria-label={label + ' · ' + cell.n + ' / ' + data.total + ' · ' + share}
      disabled={!cell.n}
      aria-pressed={selected.field === 'placement' && selected.bucket === cell.bucket}
      onclick={() => pick(cell)}
    >
      <span
        class="absolute inset-0 bg-[#108779]"
        style:opacity={Math.sqrt(cell.share / (scale || data.best.share || 1))}
      ></span>
      <span class="relative">{label}</span>
    </button>
  {/each}
</div>

<style>
  button[aria-pressed='true']::after,
  button:hover:not(:disabled)::after,
  button:focus-visible::after {
    content: '';
    position: absolute;
    inset: 4px;
    border: 2px solid #ffe0a4;
    border-radius: 9px;
  }
  button[aria-pressed='true'] {
    font-weight: 700;
  }
</style>

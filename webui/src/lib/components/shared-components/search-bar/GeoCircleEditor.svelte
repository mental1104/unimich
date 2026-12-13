<script lang="ts">
  import { validCircle, type Circle } from '#lib/utils/travel-filter.ts';
  import { t } from 'svelte-i18n';

  let { circle = $bindable() }: { circle?: Circle } = $props();
  let coords = $derived<(number | undefined)[]>(circle ? [...circle] : [undefined, undefined, undefined]);
  function update(i: number, v: number) {
    const next = [...coords];
    next[i] = Number.isFinite(v) ? v : undefined;
    circle = validCircle(next) ? next : undefined;
    coords = next;
  }
</script>

<div class="flex w-full flex-col gap-2 text-sm">
  <p>{$t('geo_circle_hint')}</p>
  <div class="grid grid-cols-3 gap-2">
    {#each [$t('latitude'), $t('longitude'), $t('geo_radius')] as label, i (i)}
      <label class="flex min-w-0 flex-col gap-1"
        >{label}
        <input
          type="number"
          step="any"
          min={[-90, -180, 0.01][i]}
          max={[90, 180, 20_015_115][i]}
          value={coords[i]}
          oninput={(e) => update(i, e.currentTarget.valueAsNumber)}
          class="min-w-0 rounded-lg border bg-gray-100 p-2 dark:bg-gray-800"
        />
      </label>
    {/each}
  </div>
  {#if coords.some((v) => v !== undefined) && !circle}<span class="text-red-500">{$t('geo_invalid')}</span>{/if}
</div>

<script lang="ts">
  import { t, type Translations } from 'svelte-i18n';
  import { percentage } from './gear.ts';
  import { thirdLines, type Mode, type Stats, type distribution } from './visual.ts';

  let {
    stats,
    mode,
    field,
    chart,
    name,
    selected,
    pick,
    selectLine,
  }: {
    stats: Stats;
    mode: Mode;
    field: string;
    chart: ReturnType<typeof distribution>;
    name: (key: string) => string;
    selected: string;
    pick: (key: string) => void;
    selectLine: (key: string) => void;
  } = $props();
  const liked = $derived(mode === 'favorites');
  const horizontal = $derived(thirdLines.indexOf(field) >= 2);
  const rates = $derived.by(() => {
    let all = 0,
      favorites = 0;
    for (const b of chart.bars.slice(0, 4)) {
      all += b.row?.total ?? 0;
      favorites += b.row?.favorites ?? 0;
    }
    return { all: percentage(all, chart.total), favorites: percentage(favorites, chart.favorites) };
  });
  const room = $derived.by(() => {
    const rows = stats.groups(field + 'Space');
    const sides = horizontal ? ['marginTop', 'balanced', 'marginBottom'] : ['marginLeft', 'balanced', 'marginRight'];
    return sides.map((side) => {
      const row = rows.find((r) => r.bucket === selected + ':' + side);
      const count = liked ? row?.favorites : row?.total;
      const label =
        side === 'balanced'
          ? $t('photoStudy.balance')
          : $t('photoStudy.greater', { values: { side: $t(('photography_research.fields.' + side) as Translations) } });
      return { side, label, count: count ?? 0 };
    });
  });
  const sample = $derived(room[0].count + room[1].count + room[2].count);
</script>

<div class="grid grid-cols-4 gap-1 rounded-xl bg-subtle p-1" data-testid="third-lines">
  {#each thirdLines as key, i (key)}
    <button
      type="button"
      class="flex flex-col items-center gap-1 rounded-lg px-1 py-2 text-xs aria-pressed:bg-white aria-pressed:font-semibold aria-pressed:text-primary aria-pressed:shadow-sm dark:aria-pressed:bg-neutral-800"
      aria-pressed={field === key}
      onclick={() => selectLine(key)}
    >
      <svg aria-hidden="true" viewBox="0 0 36 24" class="w-9" fill="none" stroke="currentColor">
        <rect x="1" y="1" width="34" height="22" rx="3" opacity=".45" />
        <path d="M12 1V23 M24 1V23 M1 8H35 M1 16H35" opacity=".22" />
        <path
          d={['M12 1V23', 'M24 1V23', 'M1 8H35', 'M1 16H35'][i]}
          stroke-width="2.4"
          stroke={field === key ? '#18998b' : 'currentColor'}
        />
      </svg>
      {$t(('photography_research.fields.' + key) as Translations)}
    </button>
  {/each}
</div>
<div class="mt-3 mb-1 flex flex-wrap items-baseline justify-between gap-1 text-xs">
  <span>{$t('photoStudy.lineRate')}</span>
  <strong class="text-lg tabular-nums"
    >{liked ? rates.favorites : rates.all}{#if mode === 'overlay'}
      <span class="text-amber-600">♥ {rates.favorites}</span>{/if}</strong
  >
</div>
<div data-testid="distribution" data-field={field}>
  {#each chart.bars as bar (bar.bucket)}
    <button
      type="button"
      class="flex w-full items-center gap-2 rounded-lg p-2 text-xs tabular-nums hover:bg-subtle aria-pressed:bg-primary/10 aria-pressed:font-semibold aria-pressed:text-primary"
      aria-pressed={bar.bucket === selected}
      onclick={() => pick(bar.bucket)}
    >
      <span class="w-24 text-left">{name(bar.bucket)}</span>
      <span class="relative h-2 flex-1 rounded-full bg-current/5">
        <span
          class="absolute inset-y-0 left-0 rounded-full"
          style:width={bar.value * 100 + '%'}
          style:background={liked ? '#d78b28' : '#28988c'}
        ></span>
        {#if mode === 'overlay' && bar.liked}<span
            class="absolute -top-1 h-4 w-0.5 bg-amber-500"
            style:left={bar.liked * 100 + '%'}
          ></span>{/if}
      </span>
      <span class="w-12 text-right">{percentage(bar.value, 1)}</span>
      {#if mode === 'overlay'}<span class="w-14 text-right text-amber-600">♥ {percentage(bar.liked, 1)}</span>{/if}
    </button>
  {/each}
</div>
{#if sample}
  <div class="mt-3 text-xs" data-testid="third-space">
    <div class="flex justify-between gap-1 font-medium">
      <span>{name(selected)} · {$t('photoStudy.room')}</span><span
        >{$t('photoStudy.photosCount', { values: { count: sample } })}</span
      >
    </div>
    <div class="my-2 flex h-1.5 overflow-hidden rounded-full">
      {#each room as item, i (item.side)}<span
          style:background={['#6478c4', '#a6afb8', '#24998b'][i]}
          style:width={(item.count / sample) * 100 + '%'}
        ></span>{/each}
    </div>
    <div class="flex justify-between gap-1 text-[11px] tabular-nums">
      {#each room as item (item.side)}<span>{item.label} {percentage(item.count, sample)}</span>{/each}
    </div>
  </div>
{/if}

<script lang="ts">
  import type { ResearchField } from '#lib/queries/photography.query.ts';
  import { t } from 'svelte-i18n';
  import { percentage } from './gear.ts';
  import { compact, type Mode, type distribution } from './visual.ts';

  let {
    field,
    definition,
    chart,
    mode,
    selected,
    name,
    pick,
  }: {
    field: string;
    definition?: ResearchField;
    chart: ReturnType<typeof distribution>;
    mode: Mode;
    selected: string;
    name: (bucket: string) => string;
    pick: (bucket: string) => void;
  } = $props();
  let hover = $state('');

  const preview = $derived(chart.bars.find((b) => b.bucket === hover));
  let frame: HTMLDivElement;
  let anchor = $state(0);
  function show(target: HTMLElement, key: string) {
    const bounds = target.getBoundingClientRect();
    anchor = bounds.left + bounds.width / 2 - frame.getBoundingClientRect().left;
    hover = key;
  }
  function count(b: (typeof chart.bars)[number]) {
    return $t('photoStudy.photosCount', {
      values: { count: (mode === 'favorites' ? b.row?.favorites : b.row?.total) ?? 0 },
    });
  }
  const stride = $derived(Math.ceil(chart.bars.length / 6));
  const selectedIndex = $derived(chart.bars.findIndex((b) => b.bucket === selected));
  const heat = $derived(field === 'position' || field === 'coverage'),
    clock = $derived(field === 'hour');
  const current = $derived((heat || clock) && preview ? preview : chart.bars[selectedIndex]);
  const ranked = $derived(!heat && !clock && !definition?.edges && field !== 'month');
  const step = $derived(360 / chart.bars.length);
  function tick(key: string) {
    if ((field === 'outlineLine' || field === 'outlineCross') && Number(key) < 2) return key === '0' ? '0' : '<1%';
    const edge = definition?.edges?.[Number(key)];
    if (edge === undefined) return name(key);
    if (field === 'ev' && edge === -100) return '<−3';
    if (field === 'shutter' && edge === 0) return '<1/4k';
    if (field === 'aperture' && edge === 0) return '<ƒ/1.4';
    if (field === 'iso' && edge === 0) return '<100';
    return compact(field, edge);
  }
  const line = $derived(
    chart.bars
      .map((b, i) => ((i + 0.5) * 100) / chart.bars.length + ',' + (100 - (97 * b.liked) / chart.max))
      .join(' '),
  );
  function title(b: (typeof chart.bars)[number]) {
    return (
      (b.value > 0 && b.value < 0.001 ? '<0.1%' : percentage(b.value, 1)) +
      (mode === 'overlay' ? ' / ♥ ' + percentage(b.liked, 1) : '')
    );
  }
</script>

<div bind:this={frame} class="relative min-w-0" data-testid="distribution" data-field={field}>
  <div class="mb-2 min-h-5 truncate text-sm text-primary tabular-nums">
    {#if current}{#if (heat || clock) && preview}{name(current.bucket)} ·
      {/if}{title(current)} · {count(current)}{/if}
  </div>
  {#if heat || clock}
    <div class="relative mx-auto h-56" class:heat class:clock>
      {#each chart.bars as b, i (b.bucket)}
        <button
          type="button"
          class="cell"
          class:cover={field === 'coverage'}
          class:active={selected === b.bucket}
          aria-label={name(b.bucket) + ' ' + title(b)}
          title={name(b.bucket)}
          aria-pressed={selected === b.bucket}
          disabled={!b.value && field !== 'coverage'}
          style:transform={clock ? 'rotate(' + step * i + 'deg)' : undefined}
          onmouseenter={() => (hover = b.bucket)}
          onmouseleave={() => (hover = '')}
          onfocus={() => (hover = b.bucket)}
          onblur={() => (hover = '')}
          onclick={() => pick(b.bucket)}
        >
          <span
            class="block"
            style:opacity={heat ? 0.07 + (0.93 * b.value) / chart.max : 1}
            style:height={clock ? Math.max(3, (100 * b.value) / chart.max) + '%' : '100%'}
          ></span>
          {#if mode === 'overlay' && b.liked}<i
              style:height={clock ? 3 + 'px' : 9 * Math.sqrt(b.liked / chart.max) + 'px'}
              style:bottom={clock ? (b.liked / chart.max) * 95 + '%' : '50%'}
            ></i>{/if}
        </button>
      {/each}
      {#if clock}
        <strong class="pointer-events-none absolute inset-0 grid place-items-center text-lg tabular-nums"
          >{hover || selected}:00</strong
        >
        {#each ['00', '06', '12', '18'] as value, i (value)}<span
            class="pointer-events-none absolute text-xs opacity-60"
            style:left={47 + 47 * Math.sin((i * Math.PI) / 2) + '%'}
            style:top={46 - 46 * Math.cos((i * Math.PI) / 2) + '%'}>{value}</span
          >{/each}
      {:else}
        <svg
          viewBox="0 0 300 200"
          preserveAspectRatio="none"
          class="pointer-events-none absolute inset-0 size-full"
          aria-hidden="true"
          ><path
            d="M100 0V200M200 0V200M0 66.67H300M0 133.33H300"
            stroke="currentColor"
            opacity=".5"
            stroke-dasharray="3 4"
          /></svg
        >
      {/if}
    </div>
  {:else if ranked}
    <div class="h-56 overflow-y-auto pr-2">
      {#each chart.bars as b (b.bucket)}
        <button
          type="button"
          disabled={!b.value}
          class="mb-2 block w-full rounded-lg p-2 text-left text-sm hover:bg-subtle aria-pressed:bg-subtle"
          aria-pressed={selected === b.bucket}
          onclick={() => pick(b.bucket)}
        >
          <span class="flex justify-between gap-3"
            ><span class="truncate">{name(b.bucket)}</span><span>{percentage(b.value, 1)}</span></span
          >
          <span class="relative mt-2 block h-2 rounded-full bg-current/5"
            ><span
              class="block h-full rounded-full"
              style:width={(b.value / chart.max) * 100 + '%'}
              style:background={mode === 'favorites' ? '#e49a46' : '#289b92'}
            ></span>
            {#if mode === 'overlay' && b.liked}<span
                class="absolute -top-0.5 size-3 -translate-x-1/2 rounded-full bg-amber-500"
                style:left={(b.liked / chart.max) * 100 + '%'}
              ></span>{/if}</span
          >
        </button>
      {/each}
    </div>
  {:else}
    {#if preview}
      <div
        role="tooltip"
        class="pointer-events-none absolute top-9 z-10 w-44 max-w-full -translate-x-1/2 rounded-xl bg-slate-900/95 px-3 py-2 text-xs/5 text-white shadow-lg"
        style:left={'clamp(min(50%,5.5rem), ' + anchor + 'px, max(50%,100% - 5.5rem))'}
      >
        <strong>{name(preview.bucket)}</strong>
        <div class="tabular-nums">{count(preview)} · {title(preview)}</div>
      </div>
    {/if}
    <div class="overflow-x-auto pb-2" onscroll={() => (hover = '')}>
      <div
        class="bars relative flex h-56"
        style:min-width={chart.bars.length * (field === 'subjectArea' ? 32 : 28) + 'px'}
      >
        {#each chart.bars as b, i (b.bucket)}
          <button
            type="button"
            class:peak={chart.peak === b}
            class="bar relative flex h-full min-w-0 flex-1 cursor-pointer flex-col items-center justify-end rounded-md hover:bg-primary/10 focus-visible:bg-primary/10 aria-pressed:bg-primary/10"
            aria-label={name(b.bucket) + ' ' + count(b) + ' ' + title(b)}
            aria-pressed={selected === b.bucket}
            onmouseenter={(e) => show(e.currentTarget, b.bucket)}
            onmouseleave={() => (hover = '')}
            onfocus={(e) => show(e.currentTarget, b.bucket)}
            onblur={() => (hover = '')}
            onclick={() => {
              hover = '';
              pick(b.bucket);
            }}
          >
            <span class="pointer-events-none relative flex h-48 w-full items-end justify-center">
              {#if b.value}
                <span
                  class="fill block w-[74%] max-w-12 rounded-t-md"
                  style:height={Math.max(1.5, (97 * b.value) / chart.max) + '%'}
                  style:background={mode === 'favorites'
                    ? '#e5a041'
                    : field === 'ev'
                      ? Number(b.bucket) < 4
                        ? '#6783a9'
                        : Number(b.bucket) === 4
                          ? '#27988c'
                          : '#d88c45'
                      : field === 'iso'
                        ? 'hsl(' + (184 - (145 * i) / chart.bars.length) + ' 48% 46%)'
                        : '#27988c'}
                ></span>
              {:else}<span class="h-px w-3/4 bg-current/15"></span>{/if}
            </span>
            <span class="grid h-8 place-items-center text-[11px] whitespace-nowrap tabular-nums"
              >{field === 'subjectArea'
                ? tick(b.bucket) + '%'
                : i === selectedIndex || (i % stride === 0 && Math.abs(i - selectedIndex) >= Math.min(stride, 2))
                  ? tick(b.bucket)
                  : ''}</span
            >
          </button>
        {/each}
        {#if mode === 'overlay'}
          <svg
            class="pointer-events-none absolute inset-x-0 top-0 h-48 w-full"
            viewBox="0 0 100 100"
            preserveAspectRatio="none"
            aria-hidden="true"
            ><polyline
              points={line}
              fill="none"
              stroke="#f59e38"
              stroke-width="3"
              stroke-linejoin="round"
              vector-effect="non-scaling-stroke"
            /></svg
          >
        {/if}
      </div>
    </div>
  {/if}
  {#if mode === 'overlay'}<div class="mt-2 flex gap-4 text-xs">
      <span><b class="text-teal-600">●</b> {$t('photoStudy.all')}</span><span
        ><b class="text-amber-500">●</b> {$t('photoStudy.favorites')}</span
      >
    </div>{/if}
</div>

<style>
  .bars::before {
    content: '';
    position: absolute;
    inset: 0 0 2rem;
    pointer-events: none;
    background-size: 100% 100%;
    background-image: repeating-linear-gradient(
      to top,
      color-mix(in srgb, currentColor 10%, transparent) 0 1px,
      transparent 1px 25%
    );
  }
  .bar .fill {
    opacity: 0.5;
    transition:
      height 0.23s,
      opacity 0.15s;
  }

  .bar.peak .fill {
    opacity: 0.8;
  }
  .bar[aria-pressed='true'] {
    font-weight: 650;
    color: var(--color-primary);
  }
  .bar:hover .fill,
  .bar[aria-pressed='true'] .fill {
    opacity: 1;
  }
  .heat {
    max-width: 340px;
    display: grid;
    grid-template-columns: repeat(10, 1fr);
    gap: 2px;
  }
  .cell {
    position: relative;
    border-radius: 3px;
  }
  .cell span {
    border-radius: inherit;
    background: #19958b;
  }
  .cover {
    background: color-mix(in srgb, currentColor 5%, transparent);
    cursor: pointer;
  }
  .cover span {
    position: absolute;
    inset: 0;
  }
  .cover.active {
    outline: 2px solid #e29722;
    outline-offset: 1px;
    box-shadow: inset 0 0 0 2px white;
    z-index: 2;
  }
  .cell.active,
  .cell:enabled:hover {
    outline: 2px solid currentColor;
    z-index: 1;
  }
  .clock {
    width: 224px;
  }
  .clock .cell {
    position: absolute;
    bottom: 73%;
    left: 47%;
    width: 6%;
    height: 18%;
    transform-origin: 50% 228%;
    display: flex;
    align-items: end;
  }
  .clock .cell span {
    width: 100%;
  }
  .cell i {
    width: 8px;
    position: absolute;
    left: 50%;
    transform: translateX(-50%);
    background: #f59e38;
    border-radius: 99px;
  }
</style>

<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import { getResearchQuery, type ResearchQuery } from '#lib/queries/photography.query.ts';
  import { Route } from '#lib/route.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { t, type Translations } from 'svelte-i18n';
  import { snapshot } from '$app/navigation';
  import ExampleStage from './ExampleStage.svelte';
  import { percentage } from './gear.ts';
  import { sampleQuery } from './visual.ts';

  let { owner, topic }: { owner: string; topic: 'subjects' | 'snow' | 'scenes' } = $props();
  const scenes = $derived(topic === 'scenes');
  const field = $derived(scenes ? 'scene' : topic === 'snow' ? 'light' : 'role');
  const query = $derived<ResearchQuery>({
    x: field,
    filters: topic === 'snow' ? [{ field: 'topic', bucket: 'snow' }] : [],
    selection: [],
    limit: 1,
    offset: 0,
    sort: 'typical',
    seed: '',
  });
  const result = createQuery(
    () => ({
      ...getResearchQuery(owner, query),
      retry: (n: number, e: Error) => n < 3 && e.message.endsWith('503'),
      retryDelay: 600,
    }),
    () => queryClient,
  );
  const rows = $derived(
    (result.data?.cells ?? [])
      .filter((c) => c.x !== '__missing' && c.count >= (scenes ? 2 : 1))
      .sort((a, b) => b.count - a.count || a.x.localeCompare(b.x)),
  );
  const total = $derived(rows.reduce((sum, c) => sum + c.count, 0));
  let selected = $state('');
  snapshot({
    id: 'topic-' + owner + topic,
    capture: () => selected,
    restore: (value) => {
      selected = value;
    },
  });
  const chosen = $derived(rows.find((c) => c.x === selected) ?? rows[0]);
  const name = (id: string) => $t(('photography.' + id) as Translations);
  const sizes = $derived(
    [2, 3, 4, 5, 10].map((min, i, edges) => ({
      min,
      max: edges[i + 1],
      count: rows.filter((c) => c.count >= min && (edges[i + 1] === undefined || c.count < edges[i + 1])).length,
    })),
  );
  const browse = $derived(topic === 'snow' ? Route.themeSearch('雪山') : Route.reviewSearch(topic));
</script>

<section class="mx-auto max-w-[1280px] px-4 pb-12">
  <div class="mb-5 flex flex-wrap items-baseline justify-between gap-4">
    <h2 class="text-2xl font-semibold">
      {scenes
        ? $t('scene_stacks')
        : topic === 'snow'
          ? $t('framing.snow') + ' · ' + $t('photography.light')
          : $t('photography.role')}
    </h2>
    <a class="text-sm text-primary" href={browse}
      >{$t('search')} · {topic === 'snow' ? $t('framing.snow') : $t(`photography.${topic}`)} →</a
    >
  </div>
  {#if result.isError}<button type="button" onclick={() => result.refetch()}>{$t('retry')}</button>
  {:else if result.isPending}<p role="status">{$t('loading')}</p>
  {:else if chosen}
    {const example = $derived(sampleQuery(field, chosen.x, query.filters))}
    <div class="grid items-start gap-8 lg:grid-cols-[5fr_6fr]">
      <div>
        {#if scenes}
          <p class="mb-5 text-lg" data-testid="scene-summary">
            {$t('photoStudy.sceneSummary', { values: { groups: rows.length, total, max: chosen.count } })}
          </p>
          {#each sizes as size (size.min)}
            <div class="flex items-center gap-4 py-3 text-sm tabular-nums">
              <span class="w-14"
                >{size.min}{size.max ? (size.max === size.min + 1 ? '' : '–' + (size.max - 1)) : '+'}</span
              >
              <div class="h-2 grow rounded-full bg-subtle">
                <div class="h-full rounded-full bg-primary" style:width={percentage(size.count, rows.length)}></div>
              </div>
              <span class="w-24 text-end">{size.count} · {percentage(size.count, rows.length)}</span>
            </div>
          {/each}
        {:else}
          {#if rows[0].count !== rows[1]?.count}
            <p class="mb-5 text-lg">
              {$t('gear.leading', {
                values: {
                  valid: total,
                  bucket: name(rows[0].x),
                  count: rows[0].count,
                  share: percentage(rows[0].count, total),
                },
              })}
            </p>
          {/if}
          {#each rows as row (row.x)}
            <button
              type="button"
              class="block w-full rounded-xl px-4 py-3 text-start hover:bg-subtle aria-pressed:bg-primary/10"
              aria-pressed={chosen.x === row.x}
              onclick={() => (selected = row.x)}
            >
              <span class="flex justify-between gap-3 text-sm"
                ><span>{name(row.x)}</span><span class="tabular-nums">{row.count} · {percentage(row.count, total)}</span
                ></span
              >
              <span class="mt-2 block h-2 rounded-full bg-primary/15"
                ><span class="block h-full rounded-full bg-primary" style:width={percentage(row.count, total)}
                ></span></span
              >
            </button>
          {/each}
        {/if}
        <a class="mt-6 inline-block text-sm text-primary" data-testid="report-group" href={Route.photoSearch(example)}
          >{$t('photoStudy.searchGroup')} →</a
        >
      </div>
      {#key chosen.x}<ExampleStage {owner} {field} query={example} refresh={() => void result.refetch()} />{/key}
    </div>
  {:else}<p class="py-10">{$t(scenes ? 'photography.empty_scenes' : 'photography.empty')}</p>{/if}
</section>

<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import { getResearchQuery, type ResearchFilter, type ResearchSample } from '#lib/queries/photography.query.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import EvidencePhoto from './EvidencePhoto.svelte';
  import { selection, type Mode } from './visual.ts';

  let {
    owner,
    field,
    bucket,
    filters,
    mode,
    paired,
    missingPair,
  }: {
    owner: string;
    field: string;
    bucket: string;
    filters: ResearchFilter[];
    mode: Mode;
    paired: boolean;
    missingPair: boolean;
  } = $props();
  let main = $state(0),
    second = $state(0),
    hidden = $state(false);
  const seed = crypto.randomUUID();
  function options(favorite: string) {
    return {
      ...getResearchQuery(owner, {
        x: field === 'position' ? 'subjectX' : field === 'coverage' ? 'outlineLine' : field,
        y: field === 'position' ? 'subjectY' : '',
        filters: favorite ? [...filters, { field: 'favorite', bucket: favorite }] : filters,
        selection: selection(field, bucket),
        sort: 'random',
        offset: 0,
        limit: 24,
        seed,
        evidence: true,
      }),
      retry: (n: number, e: Error) => n < 3 && e.message.endsWith('503'),
      retryDelay: 550,
    };
  }
  const first = createQuery(
    () => options(paired ? 'no' : mode === 'favorites' ? 'yes' : ''),
    () => queryClient,
  );
  const other = createQuery(
    () => ({ ...options('yes'), enabled: paired && first.isSuccess && !first.isFetching }),
    () => queryClient,
  );
  const left = $derived(first.data?.photos ?? []);
  const right = $derived(other.data?.photos ?? []);
  const example = $derived(left[main]);
  const matches = $derived.by(() => {
    if (!example?.scene) return right;
    return [...right.filter((p) => p.scene === example.scene), ...right.filter((p) => p.scene !== example.scene)];
  });
</script>

{#snippet pane(
  photo: ResearchSample | undefined,
  index: number,
  count: number,
  change: (value: number) => void,
  caption: string,
  total: number | undefined,
  pending: boolean,
  failed: boolean,
  retry: () => void,
)}
  <div class="flex min-w-0 flex-col gap-2">
    <div class="relative min-h-0 flex-1">
      {#if photo}{#key photo.id}<EvidencePhoto {bucket} {photo} {owner} {field} {hidden} />{/key}
      {:else}<div class="grid h-full place-items-center rounded-2xl bg-subtle text-sm">
          {#if failed}<button type="button" onclick={retry}>{$t('retry')}</button>{:else}{pending
              ? $t('loading')
              : $t('nothing_here_yet')}{/if}
        </div>{/if}
    </div>
    <div class="flex flex-wrap items-center gap-2 text-xs">
      <span class="mr-auto font-medium"
        >{caption}{#if total && count && total > count}<span class="ml-2 inline-block font-normal opacity-70"
            >{$t('photoStudy.sampleOf', { values: { total, count } })}</span
          >{/if}</span
      >
      {#if count > 1}
        <button
          type="button"
          class="size-8 rounded-full bg-subtle text-xl"
          aria-label={$t('previous')}
          onclick={() => change((count + index - 1) % count)}>‹</button
        >
        <span class="tabular-nums">{index + 1} / {count}</span>
        <button
          type="button"
          class="size-8 rounded-full bg-subtle text-xl"
          aria-label={$t('next')}
          onclick={() => change((index + 1) % count)}>›</button
        >
      {/if}
    </div>
  </div>
{/snippet}
<div class="grid gap-3" class:paired data-testid="samples">
  {@render pane(
    example,
    main,
    left.length,
    (i) => {
      main = i;
      second = 0;
    },
    paired ? $t('photography_research.unliked') : $t('photoStudy.example'),
    first.data?.matched,
    first.isPending,
    first.isError,
    () => {
      void first.refetch();
    },
  )}
  {#if paired}
    {@render pane(
      matches[second],
      second,
      matches.length,
      (i) => (second = i),
      $t('photography_research.liked'),
      other.data?.matched,
      other.isPending,
      other.isError,
      () => {
        void other.refetch();
      },
    )}
  {/if}
</div>
{#if paired}
  <div class="flex items-center justify-between text-xs">
    <span
      >{example?.scene && example.scene === matches[second]?.scene
        ? $t('photoStudy.same')
        : $t('photoStudy.independent')}</span
    >
    <button type="button" class="p-2 text-primary" aria-pressed={hidden} onclick={() => (hidden = !hidden)}
      >{$t(hidden ? 'photoStudy.show' : 'photoStudy.hide')}</button
    >
  </div>
{:else if missingPair}<p class="text-xs opacity-70">{$t('photoStudy.noPair')}</p>{/if}

<style>
  .grid[data-testid='samples'] {
    grid-auto-rows: clamp(300px, 43vh, 510px);
  }
  @media (min-width: 700px) {
    .paired {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>

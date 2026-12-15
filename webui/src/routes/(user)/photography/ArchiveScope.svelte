<script lang="ts">
  import type { ResearchResult } from '#lib/queries/photography.query.ts';
  import { Icon } from '@immich/ui';
  import { mdiTuneVariant } from '@mdi/js';
  import { t, type Translations } from 'svelte-i18n';
  import { allTime, categories, dateRange, periods, type Scope } from './archive.ts';

  let {
    scope,
    bucket,
    facets,
    apply,
    side = '',
  }: {
    scope: Scope;
    bucket: (field: string, value: string) => string;
    facets: ResearchResult['facets'];
    apply: (value: Scope) => void;
    side?: string;
  } = $props();
  let expanded = $state(false);
  let draft = $state<Scope>(allTime());
  const options: string[] = ['camera', 'lens', 'year', 'topic', 'favorite', 'rating'];
  const label = (name: string) => $t(('photography_research.fields.' + name) as Translations);
  function values(name: string) {
    const keys =
      name === 'topic'
        ? ['portrait', 'snow']
        : name === 'favorite'
          ? ['yes', 'no']
          : name === 'rating'
            ? ['5', '4', '3', '2', '1']
            : categories(facets[name]).map(([key]) => key);
    const selected = draft.filters.find((f) => f.field === name)?.bucket;
    return selected && !keys.includes(selected) ? [selected, ...keys] : keys;
  }
  function display(name: string, value: string) {
    if (value === '__missing' || !options.includes(name)) return bucket(name, value);
    if (name === 'favorite')
      return value === 'yes' ? $t('photography_research.liked') : $t('photography_research.unliked');
    if (name === 'topic' && (value === 'snow' || value === 'portrait')) return $t(`framing.${value}`);
    return name === 'rating' ? value + ' ★' : value;
  }
  function set(field: string, value: string) {
    draft.filters = draft.filters.filter((f) => f.field !== field);
    if (value) draft.filters.push({ field, bucket: value });
  }
  const invalid = $derived(!!draft.from && !!draft.to && draft.from > draft.to);
</script>

<div class="min-w-0">
  <button
    type="button"
    data-testid={'scope-' + side}
    aria-expanded={expanded}
    class="flex w-full items-center gap-3 rounded-lg bg-subtle px-4 py-3 text-start text-sm hover:text-primary"
    onclick={() => {
      draft = $state.snapshot(scope);
      expanded = !expanded;
    }}
  >
    {#if side}<strong class={side === 'A' ? 'text-primary' : 'text-orange-700 dark:text-orange-300'}>{side}</strong
      >{/if}
    <span class="flex flex-1 flex-wrap gap-x-3 gap-y-1">
      <span class="font-medium"
        >{scope.from || scope.to
          ? (scope.from || '…') + ' – ' + (scope.to || '…')
          : $t('photography_research.allTime')}</span
      >
      {#each scope.filters as f (f.field)}<span>{label(f.field)} · {display(f.field, f.bucket)}</span>{/each}
    </span>
    <Icon icon={mdiTuneVariant} size="18" />{$t('photography_research.filters')}
  </button>
  {#if expanded}
    <form
      class="my-2 grid gap-4 rounded-lg border border-current/15 p-4 text-sm"
      onsubmit={(e) => {
        e.preventDefault();
        if (!invalid) {
          apply($state.snapshot(draft));
          expanded = false;
        }
      }}
    >
      <div class="flex flex-wrap gap-2">
        {#each periods as period (period)}
          <button
            type="button"
            aria-pressed={draft.period === period}
            data-testid={'period-' + period}
            class="rounded-md bg-subtle px-3 py-2 hover:text-primary aria-pressed:text-primary"
            onclick={() => Object.assign(draft, dateRange(period), { period })}
            >{$t(`photography_research.${period}`)}</button
          >
        {/each}
      </div>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <label
          >{$t('photography_research.from')}<input
            type="date"
            oninput={() => (draft.period = undefined)}
            bind:value={draft.from}
          /></label
        >
        <label
          >{$t('photography_research.to')}<input
            type="date"
            oninput={() => (draft.period = undefined)}
            bind:value={draft.to}
          /></label
        >
        {#each options as name (name)}
          <label
            >{label(name)}<select
              data-testid={'filter-' + name}
              value={draft.filters.find((f) => f.field === name)?.bucket ?? ''}
              onchange={(event) => set(name, event.currentTarget.value)}
            >
              <option value="">{$t('all')}</option>
              {#each values(name) as v (v)}<option value={v}>{display(name, v)}</option>{/each}
            </select></label
          >
        {/each}
      </div>
      {#each draft.filters.filter((f) => !options.includes(f.field)) as f (f.field)}
        <button type="button" class="text-start text-primary" onclick={() => set(f.field, '')}
          >{label(f.field)} · {bucket(f.field, f.bucket)} ×</button
        >
      {/each}
      <div class="flex flex-wrap items-center gap-5">
        {#if invalid}<span role="alert">{$t('photography_research.invalid')}</span>{/if}
        <button
          type="submit"
          disabled={invalid}
          class="rounded-md bg-immich-primary px-5 py-2 text-white disabled:opacity-40"
          >{$t('photography_research.apply')}</button
        >
        <button type="button" onclick={() => (draft = allTime())}>{$t('photography_research.reset')}</button>
        <button type="button" onclick={() => (expanded = false)}>{$t('cancel')}</button>
      </div>
    </form>
  {/if}
</div>

<style>
  label {
    min-width: 0;
  }
  input,
  select {
    display: block;
    width: 100%;
    min-width: 0;
    margin-top: 5px;
    padding: 0.6rem;
    border-radius: 0.4rem;
    border: 1px solid color-mix(in srgb, currentColor 20%, transparent);
    background: transparent;
  }
</style>

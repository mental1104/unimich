<script lang="ts">
  import { locale } from '#lib/stores/preferences.store.ts';
  import { coveragePercent, stateKeys, type Runtime } from '#lib/utils/pipeline-runtime.ts';
  import { Icon, type IconLike } from '@immich/ui';
  import { mdiFlagCheckered } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let {
    title,
    percent,
    hasScopeHint = false,
    icon,
    runtime,
    selected,
    terminal,
    onclick,
    coverageLabel,
    hint,
  }: {
    title: string;
    percent: boolean;
    hasScopeHint?: boolean;
    icon: IconLike;
    runtime: Runtime;
    selected: boolean;
    terminal: boolean;
    onclick: () => void;
    coverageLabel: string;
    hint: string;
  } = $props();
  const completed = $derived(runtime.state === 'completed' && !runtime.stale);
  const tone = $derived(
    runtime.stale || runtime.state === 'failed'
      ? 'text-red-600 dark:text-red-300'
      : runtime.state === 'running'
        ? 'text-blue-700 dark:text-blue-300'
        : ['queued', 'paused', 'blocked', 'backfill', 'incomplete', 'unverified'].includes(runtime.state)
          ? 'text-amber-700 dark:text-amber-300'
          : completed || runtime.devices || runtime.state === 'present'
            ? 'text-emerald-700 dark:text-emerald-300'
            : 'text-gray-500 dark:text-gray-300',
  );
  const metrics = $derived(
    [
      { label: $t('scene_ui.remaining'), value: runtime.remainingGroups, color: 'text-amber-700 dark:text-amber-300' },
      { label: $t('waiting'), value: runtime.waiting, color: 'text-amber-700 dark:text-amber-300' },
      { label: $t('active'), value: runtime.active, color: 'text-blue-700 dark:text-blue-300' },
      { label: $t('completed'), value: runtime.retained ? runtime.coverage?.completed : runtime.completed, color: '' },
      {
        label: $t(runtime.ingest ? 'pipeline.ingest_error' : 'failed'),
        value: runtime.retained ? runtime.coverage?.failed : runtime.failed,
        color: 'text-red-600 dark:text-red-300',
      },
      {
        label: $t('asset_skipped'),
        value: runtime.coverage?.skipped || undefined,
        color: 'text-amber-700 dark:text-amber-300',
      },
    ].filter((item) => item.value !== undefined),
  );
  const coverage = $derived(runtime.coverage);
  // 未完成来自本轮图库覆盖统计，不能把账本排队数当作实时队列长度。
  const gap = $derived(
    runtime.state === 'incomplete' && coverage && coverage.total > coverage.completed
      ? coverage.total - coverage.completed
      : 0,
  );
  const reasons = $derived(
    gap
      ? [
          { label: $t('asset_skipped'), value: coverage?.skipped },
          { label: $t('pipeline.recorded_queued'), value: coverage?.queued },
          { label: $t('pipeline.recorded_running'), value: coverage?.running },
          { label: $t('pipeline.not_started'), value: coverage?.notStarted },
        ].filter((item) => item.value)
      : [],
  );
</script>

{#snippet progressRow(label: string, value: number, total: number)}
  {#if total >= 0 && value <= total}
    <span class="w-full text-xs tabular-nums">
      <span class="flex justify-between gap-1 font-semibold"
        ><span class="truncate">{label}</span><span
          class="shrink-0"
          title={value.toLocaleString($locale) + ' / ' + total.toLocaleString($locale)}
          >{#if percent}{coveragePercent(value, total, $locale)}{:else}{value.toLocaleString($locale)} / {total.toLocaleString(
              $locale,
            )}{/if}</span
        ></span
      >
      {#if total > 0}<progress
          class="block h-1.5 w-full overflow-hidden rounded-full"
          aria-label={label}
          {value}
          max={total}
        ></progress>{/if}</span
    >
  {/if}
{/snippet}

<button
  type="button"
  {onclick}
  aria-pressed={selected}
  {title}
  class={`flex size-full flex-col gap-1 rounded-xl border bg-white px-3 py-2.5 text-start shadow-sm focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-primary dark:bg-immich-dark-gray ${completed || runtime.devices ? 'border-emerald-600 ring-1 ring-emerald-600 dark:border-emerald-400 dark:ring-emerald-400' : selected ? 'border-primary' : (runtime.failed && !runtime.retained) || coverage?.failed || runtime.state === 'failed' ? 'border-red-400 hover:border-primary' : 'border-gray-300 hover:border-primary dark:border-gray-600 dark:hover:border-primary'} ${selected ? 'outline-2 outline-offset-2 outline-primary' : ''}`}
>
  <span class="flex w-full items-center gap-2 text-base font-semibold">
    <Icon
      {icon}
      size="20"
      class={runtime.devices ? 'shrink-0 text-emerald-600 dark:text-emerald-400' : 'shrink-0 text-primary'}
    /><span class="truncate" class:me-8={hasScopeHint}>{title}</span>
    {#if terminal}<span class="ms-auto text-gray-500 dark:text-gray-300" title={$t('pipeline.end')}
        ><Icon icon={mdiFlagCheckered} size="16" /><span class="sr-only">{$t('pipeline.end')}</span></span
      >{/if}
  </span>
  <span class={`flex w-full items-center gap-1.5 text-sm font-medium ${tone}`}>
    {#if completed}
      <span aria-hidden="true" class="shrink-0 leading-none">✅</span>
    {:else}
      <span class="size-2 shrink-0 rounded-full bg-current"></span>
    {/if}
    <span class="truncate"
      >{#if runtime.devices !== undefined}{runtime.devices
          ? $t('pipeline.online') + ' · ' + runtime.devices
          : $t('pipeline.offline')}{:else}{runtime.xmp ? 'XMP · ' : ''}{runtime.stale
          ? $t('pipeline.stale')
          : $t(
              runtime.dateSettled
                ? 'pipeline.date_settled'
                : runtime.ingest && runtime.state === 'failed'
                  ? 'pipeline.ingest_error'
                  : stateKeys[runtime.state],
            )}{/if}</span
    >
    {#if runtime.state === 'backfill' && coverage?.notStarted}
      <span>{coverage.notStarted.toLocaleString($locale)}</span>
    {:else if gap}
      <span>{gap.toLocaleString($locale)}</span>
      <span class="ms-auto truncate text-xs text-gray-600 dark:text-gray-300">{$t('pipeline.state.idle')}</span>
    {/if}
    {#if coverage?.failed}
      <span class="text-red-600 dark:text-red-300"
        >{runtime.state === 'failed' && !runtime.dateSettled
          ? ''
          : $t(runtime.ingest ? 'pipeline.ingest_error' : 'failed')}
        {coverage.failed.toLocaleString($locale)}</span
      >
    {/if}
    {#if coverage?.blocked}
      <span class="ms-auto truncate text-amber-700 dark:text-amber-300">
        {runtime.state === 'blocked' ? '' : $t('pipeline.blocked')}
        {coverage.blocked.toLocaleString($locale)}
      </span>
    {:else if runtime.state === 'unverified' && coverage?.notStarted}
      <span class="ms-auto">{coverage.notStarted.toLocaleString($locale)}</span>
    {/if}
  </span>
  {#if coverage}{@render progressRow(coverageLabel, coverage.completed, coverage.total)}{/if}
  {#if coverage && runtime.dateCoverage !== undefined}
    {@render progressRow($t('pipeline.date_coverage'), runtime.dateCoverage, coverage.total)}
  {/if}
  {#if runtime.phone}{@render progressRow(
      $t('content_inventory.backup'),
      runtime.phone.ready,
      runtime.phone.total,
    )}{/if}
  {#if reasons.length}
    <span
      class="mt-auto flex w-full flex-wrap gap-x-3 text-xs font-medium text-amber-700 tabular-nums dark:text-amber-300"
    >
      {#each reasons as reason (reason.label)}
        <span>{reason.label} {reason.value?.toLocaleString($locale)}</span>
      {/each}
    </span>
  {:else if metrics.length > 0 && runtime.dateCoverage === undefined}
    <span class="mt-auto flex w-full justify-between gap-1 tabular-nums">
      {#each metrics as metric (metric.label)}
        <span class="flex min-w-0 flex-col"
          ><span class="truncate text-xs text-gray-600 dark:text-gray-300">{metric.label}</span>
          <span
            class={`truncate text-sm font-semibold ${metric.value ? metric.color : ''}`}
            title={metric.value?.toLocaleString($locale)}>{metric.value?.toLocaleString($locale)}</span
          ></span
        >
      {/each}
    </span>
  {:else if !coverage}<span class="line-clamp-3 text-sm text-gray-600 dark:text-gray-300">{hint}</span>{/if}
</button>

<style>
  progress::-webkit-progress-bar {
    background: color-mix(in srgb, currentColor 12%, transparent);
  }
  progress::-webkit-progress-value {
    background: rgb(var(--immich-primary));
  }
</style>

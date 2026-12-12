<script lang="ts">
  import { getAdminConfigQuery } from '#lib/queries/config-admin.query.ts';
  import { Route } from '#lib/route.ts';
  import { asQueueItem } from '#lib/services/queue.service.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { transformToTitleCase } from '#lib/utils.ts';
  import { QueueCommand, QueueName, type QueueCommandDto, type QueueResponseDto } from '@immich/sdk';
  import { Badge, Icon, IconButton, Link } from '@immich/ui';
  import {
    mdiAlertCircle,
    mdiAllInclusive,
    mdiChartLine,
    mdiClose,
    mdiFastForward,
    mdiImageRefreshOutline,
    mdiPause,
    mdiPlay,
    mdiSelectionSearch,
  } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import type { Component } from 'svelte';
  import { t } from 'svelte-i18n';
  import QueueCardButton from './QueueCardButton.svelte';

  interface Props {
    embedded: boolean;
    queue: QueueResponseDto;
    description?: Component;
    disabled?: boolean;
    allText?: string;
    refreshText?: string;
    missingText?: string;
    startable?: boolean;
    onCommand: (command: QueueCommandDto) => void;
  }

  let {
    embedded,
    queue,
    description,
    disabled = false,
    allText,
    refreshText,
    missingText,
    startable = true,
    onCommand,
  }: Props = $props();

  const { icon, title, subtitle } = $derived(asQueueItem($t, queue));
  const { statistics } = $derived(queue);
  let waitingCount = $derived(statistics.waiting);
  let isIdle = $derived(statistics.active + statistics.waiting === 0 && !queue.isPaused);
  let multipleButtons = $derived(allText || refreshText);

  const config = createQuery(getAdminConfigQuery);
  const concurrency = $derived(config.data?.job?.[queue.name as keyof typeof config.data.job]?.concurrency);
</script>

<div class="flex flex-col rounded-2xl bg-gray-100 dark:bg-immich-dark-gray">
  <div class="flex w-full flex-col">
    <div class="flex flex-col gap-2 p-4">
      <div class="flex flex-wrap items-center gap-2 text-base font-semibold text-primary">
        {#if !embedded}<Link
            class="flex items-center gap-2 hover:underline"
            href={Route.viewQueue(queue)}
            underline={false}
          >
            <Icon {icon} size="1.25em" class="hidden shrink-0 sm:block" />
            <span>{transformToTitleCase(title)}</span>
          </Link>{/if}
        {#if queue.isPaused}<Badge>{$t('paused')}</Badge>{/if}
        <IconButton
          color="primary"
          icon={mdiChartLine}
          aria-label={$t('view_details')}
          size="small"
          variant="ghost"
          href={Route.viewQueue(queue)}
        />
        <div class="flex gap-2">
          {#if statistics.delayed > 0}
            <Badge>
              {$t('admin.jobs_delayed', { values: { jobCount: statistics.delayed.toLocaleString($locale) } })}
            </Badge>
          {/if}
        </div>
      </div>

      {#if concurrency !== undefined}<p class="text-sm">
          {$t('admin.job_concurrency', { values: { job: title } })} · {concurrency}
        </p>{/if}
      {#if subtitle && !embedded}
        <div class="text-sm whitespace-pre-line dark:text-white">{subtitle}</div>
      {/if}

      {#if description}
        <div class="text-sm dark:text-white">
          {const SvelteComponent = $derived(description)}
          <SvelteComponent />
        </div>
      {/if}

      <div class="grid grid-cols-2 gap-2 text-sm tabular-nums">
        {#each [[$t('waiting'), statistics.waiting], [$t('active'), statistics.active]] as [label, count] (label)}
          <div>
            <p class="text-xs text-gray-600 dark:text-gray-300">{label}</p>
            <strong>{count.toLocaleString($locale)}</strong>
          </div>
        {/each}
      </div>
      <details class="mt-2 text-sm">
        <summary class="cursor-pointer text-primary">{$t('pipeline.job_history')}</summary>
        <p class="my-2">
          {$t('pipeline.retained')}
          {statistics.completed.toLocaleString($locale)} · {$t('pipeline.retained_failed')}
          {statistics.failed.toLocaleString($locale)}
        </p>
        <p class="text-xs">{$t('pipeline.failure_note')}</p>
        {#if statistics.failed > 0}
          <Badge
            onClose={() => onCommand({ command: QueueCommand.ClearFailed, force: false })}
            translations={{ close: $t('clear_message') }}
          >
            {$t('admin.jobs_failed', { values: { jobCount: statistics.failed.toLocaleString($locale) } })}
          </Badge>
        {/if}
      </details>
      {#if queue.name === QueueName.MetadataExtraction && queue.metadataProgress && queue.metadataProgress.total > 0}
        {const progress = $derived(queue.metadataProgress)}
        {const percent = $derived(Math.floor((progress.completed / progress.total) * 100))}
        <div class="mt-3 flex max-w-xl flex-col gap-2 text-sm">
          <div class="flex justify-between gap-4">
            <span>{$t('admin.metadata_progress')}</span>
            <span class="tabular-nums">
              {progress.completed.toLocaleString($locale)} / {progress.total.toLocaleString($locale)} ({percent}%)
            </span>
          </div>
          <div
            class="h-2 overflow-hidden rounded-full bg-gray-300 dark:bg-gray-600"
            role="progressbar"
            aria-label={$t('admin.metadata_progress')}
            aria-valuenow={percent}
            aria-valuemin={0}
            aria-valuemax={100}
          >
            <div class="h-full rounded-full bg-immich-primary" style={`width: ${percent}%`}></div>
          </div>
          <p class="text-xs text-immich-gray dark:text-immich-dark-fg">
            {$t('admin.metadata_progress_details', {
              values: {
                queued: progress.queued.toLocaleString($locale),
                running: progress.running.toLocaleString($locale),
                failed: progress.failed.toLocaleString($locale),
                skipped: progress.skipped.toLocaleString($locale),
                notStarted: progress.notStarted.toLocaleString($locale),
              },
            })}
          </p>
          {#if progress.completed < progress.total}
            <p class="text-xs text-gray-600 dark:text-gray-300">{$t('pipeline.ledger_hint')}</p>
          {/if}
        </div>
      {/if}
    </div>
  </div>
  <div class="flex w-full flex-row items-stretch">
    {#if disabled}
      <QueueCardButton
        disabled={true}
        color="light-gray"
        onClick={() => onCommand({ command: QueueCommand.Start, force: false })}
      >
        <Icon icon={mdiAlertCircle} size="36" />
        <span>{$t('disabled')}</span>
      </QueueCardButton>
    {/if}

    {#if !disabled && !isIdle}
      {#if waitingCount > 0 || statistics.delayed > 0}
        <QueueCardButton color="gray" onClick={() => onCommand({ command: QueueCommand.Empty, force: false })}>
          <Icon icon={mdiClose} size="24" />
          <span>{$t('clear')}</span>
        </QueueCardButton>
      {/if}
      {#if queue.isPaused}
        <QueueCardButton color="light-gray" onClick={() => onCommand({ command: QueueCommand.Resume, force: false })}>
          <Icon icon={mdiFastForward} size={waitingCount > 0 ? '24' : '48'} />
          <span>{$t('resume')}</span>
        </QueueCardButton>
      {:else}
        <QueueCardButton color="light-gray" onClick={() => onCommand({ command: QueueCommand.Pause, force: false })}>
          <Icon icon={mdiPause} size="24" />
          <span>{$t('pause')}</span>
        </QueueCardButton>
      {/if}
    {/if}

    {#if !disabled && startable && multipleButtons && isIdle}
      {#if allText}
        <QueueCardButton color="dark-gray" onClick={() => onCommand({ command: QueueCommand.Start, force: true })}>
          <Icon icon={mdiAllInclusive} size="24" />
          <span>{allText}</span>
        </QueueCardButton>
      {/if}
      {#if refreshText}
        <QueueCardButton color="gray" onClick={() => onCommand({ command: QueueCommand.Start, force: undefined })}>
          <Icon icon={mdiImageRefreshOutline} size="24" />
          <span>{refreshText}</span>
        </QueueCardButton>
      {/if}
      <QueueCardButton color="light-gray" onClick={() => onCommand({ command: QueueCommand.Start, force: false })}>
        <Icon icon={mdiSelectionSearch} size="24" />
        <span>{missingText}</span>
      </QueueCardButton>
    {/if}

    {#if !disabled && startable && !multipleButtons && isIdle}
      <QueueCardButton color="light-gray" onClick={() => onCommand({ command: QueueCommand.Start, force: false })}>
        <Icon icon={mdiPlay} size="48" />
        <span>{missingText}</span>
      </QueueCardButton>
    {/if}
  </div>
</div>

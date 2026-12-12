<script lang="ts">
  import { contentInventoryMutation, getContentInventoryQuery } from '#lib/queries/content-inventory.query.ts';
  import { createMutation, createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  const query = createQuery(() => getContentInventoryQuery());
  const command = createMutation(() => contentInventoryMutation());
  const progress = $derived(query.data);
  const waiting = $derived(
    progress
      ? ['active', 'waiting', 'paused', 'waiting-children', 'delayed'].reduce(
          (n, key) => n + (progress.queue.counts[key] ?? 0),
          0,
        )
      : 0,
  );
  // 命令失败仍允许在有效状态下重试；只有读取进度失败才禁用依赖该状态的操作。
  const stale = $derived(query.isError);
  const busy = $derived(command.isPending);
</script>

<section class="my-5 space-y-4 rounded-2xl border border-gray-200 p-5 dark:border-gray-700" aria-live="polite">
  <h2 class="text-lg font-semibold">{$t('content_inventory.title')}</h2>
  <p class="text-sm text-gray-600 dark:text-gray-300">{$t('content_inventory.description')}</p>
  {#if stale || command.isError}<p role="alert" class="text-red-600">{$t('content_inventory.stale')}</p>{/if}
  {#if progress}
    <p>
      {$t('content_inventory.counts', {
        values: {
          ready: progress.ready,
          total: progress.total,
          pending: progress.pending,
          failed: progress.failed,
          offline: progress.offline,
        },
      })}
    </p>
    <progress
      class="h-3 w-full"
      max={progress.total || 1}
      value={progress.ready}
      aria-label={$t('content_inventory.coverage')}
    ></progress>
    <ol class="grid gap-3 text-sm sm:grid-cols-3" aria-label={$t('content_inventory.pipeline')}>
      <li class="rounded-lg bg-gray-100 p-3 dark:bg-gray-800">
        1. {$t('content_inventory.scan')} · {$t('content_inventory.queue_counts', {
          values: {
            active: progress.queue.counts.active ?? 0,
            completed: progress.queue.counts.completed ?? 0,
            failed: progress.queue.counts.failed ?? 0,
          },
        })}
      </li>
      <li class="rounded-lg bg-gray-100 p-3 dark:bg-gray-800">2. {$t('content_inventory.coverage')} →</li>
      <li class="rounded-lg bg-gray-100 p-3 dark:bg-gray-800">
        3. {$t('content_inventory.seal')} · {$t(
          progress.sealed ? 'content_inventory.verified' : 'content_inventory.unverified',
        )}
      </li>
    </ol>
    <p class="text-sm font-medium">
      {$t(
        progress.gateReady
          ? 'content_inventory.gate_ready'
          : progress.gateRequested
            ? 'content_inventory.gate_waiting'
            : 'content_inventory.gate_disabled',
      )}
    </p>
    <p class="text-sm">
      {$t(
        progress.queue.paused
          ? 'content_inventory.paused'
          : waiting
            ? 'content_inventory.running'
            : 'content_inventory.idle',
      )}
    </p>
    {#if !progress.queue.workerOnline && waiting > 0}
      <p role="alert" class="text-sm text-amber-700 dark:text-amber-300">{$t('content_inventory.worker_offline')}</p>
    {/if}
    {#if progress.failed || (progress.queue.counts.failed ?? 0)}<p class="text-sm text-amber-700 dark:text-amber-300">
        {$t('content_inventory.blocked')}
      </p>{/if}
    {#if progress.failures.length}
      <ul class="space-y-1 text-sm text-amber-700 dark:text-amber-300">
        {#each progress.failures as failure (failure.assetId)}
          <li><code>{failure.assetId}</code> · {failure.code}</li>
        {/each}
      </ul>
    {/if}
    <div class="flex flex-wrap gap-3">
      <button
        type="button"
        class="rounded-lg bg-immich-primary px-4 py-2 text-sm text-white disabled:opacity-50"
        disabled={busy || stale || waiting > 0 || (progress.sealed && progress.pending === 0)}
        onclick={() => command.mutate({ command: 'start' })}>{$t('content_inventory.start')}</button
      >
      <button
        type="button"
        class="rounded-lg border px-4 py-2 text-sm disabled:opacity-50"
        disabled={busy || stale || progress.queue.paused || waiting === 0}
        onclick={() => command.mutate({ command: 'pause' })}>{$t('content_inventory.pause')}</button
      >
      <button
        type="button"
        class="rounded-lg border px-4 py-2 text-sm disabled:opacity-50"
        disabled={busy || stale || !progress.queue.paused || waiting === 0}
        onclick={() => command.mutate({ command: 'resume' })}>{$t('content_inventory.resume')}</button
      >
    </div>
    {#if progress.queue.jobs.length}
      <div class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead
            ><tr
              ><th class="p-2">{$t('content_inventory.job')}</th><th class="p-2">{$t('content_inventory.phase')}</th><th
                class="p-2">{$t('content_inventory.state')}</th
              ><th class="p-2">{$t('content_inventory.progress')}</th><th class="p-2"
                >{$t('content_inventory.action')}</th
              ></tr
            ></thead
          >
          <tbody>
            {#each progress.queue.jobs as job (job.id)}
              <tr class="border-t border-gray-200 dark:border-gray-700">
                <td class="p-2 font-mono">{job.id}</td><td class="p-2">{job.phase}</td><td class="p-2"
                  >{job.state}{#if job.failure}<p class="text-red-600">{job.failure}</p>{/if}</td
                >
                <td class="p-2"
                  >{job.progress?.Summary?.Scanned ?? 0} · {Math.round((job.progress?.ElapsedMS ?? 0) / 1000)}s</td
                >
                <td class="p-2"
                  >{#if job.state === 'failed'}<button
                      type="button"
                      class="rounded-sm border px-3 py-1 disabled:opacity-50"
                      disabled={busy || stale}
                      onclick={() => command.mutate({ command: 'retry', jobId: job.id })}
                      >{$t('content_inventory.retry')}</button
                    >{/if}</td
                >
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
    <p class="text-xs text-gray-600 dark:text-gray-300">{$t('content_inventory.limits')}</p>
  {:else if !stale}
    <p>{$t('content_inventory.loading')}</p>
  {/if}
</section>

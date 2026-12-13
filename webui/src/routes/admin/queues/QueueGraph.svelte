<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { featureFlagsManager } from '#lib/managers/feature-flags-manager.svelte.ts';
  import { queueManager } from '#lib/managers/queue-manager.svelte.ts';
  import { getAdminConfigQuery } from '#lib/queries/config-admin.query.ts';
  import { getContentInventoryQuery } from '#lib/queries/content-inventory.query.ts';
  import { readInitialQueues } from '#lib/queries/queue.query.ts';
  import { getSceneProgressQuery } from '#lib/queries/scene-progress.query.ts';
  import { Route } from '#lib/route.ts';
  import { requestIphoneBackupProgress } from '#lib/services/iphone-backup.service.ts';
  import { asQueueItem } from '#lib/services/queue.service.ts';
  import { requestTimelineDate, type TimelineDateCommand } from '#lib/services/timeline-date.service.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { watchMobileDevices, type MobileDevice } from '#lib/stores/websocket.ts';
  import { isSource, nodeQueues, pipelineNodes, type NodeId } from '#lib/utils/asset-pipeline.ts';
  import { coveragePercent, pipelineRuntime, stateKeys } from '#lib/utils/pipeline-runtime.ts';
  import {
    AssetJobName,
    QueueName,
    getAssetInfo,
    runAssetJobs,
    type AssetResponseDto,
    type QueueResponseDto,
  } from '@immich/sdk';
  import {
    mdiCalendarCheckOutline,
    mdiCellphoneArrowDown,
    mdiCloudUploadOutline,
    mdiFingerprint,
    mdiFolderEyeOutline,
    mdiFolderSearchOutline,
    mdiImageMultipleOutline,
  } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import ActiveFiles from './ActiveFiles.svelte';
  import ContentInventoryPanel from './ContentInventoryPanel.svelte';
  import IphoneBackupPanel from './IphoneBackupPanel.svelte';
  import PhotoPairs from './PhotoPairs.svelte';
  import PipelineCanvas from './PipelineCanvas.svelte';
  import PipelineDetails from './PipelineDetails.svelte';
  import QueueConcurrency from './QueueConcurrency.svelte';
  import QueuePanel from './QueuePanel.svelte';
  import ThumbnailIssues from './ThumbnailIssues.svelte';
  import { readHistory, saveHistory } from './pipeline-history.ts';
  import { watchProgress } from './pipeline-progress.svelte.ts';

  let { queues }: { queues: QueueResponseDto[] } = $props();
  const config = createQuery(getAdminConfigQuery);
  const library = $derived(config.data?.library);
  const sourceIcons = {
    scan: mdiFolderSearchOutline,
    watch: mdiFolderEyeOutline,
    mobile: mdiCellphoneArrowDown,
    web: mdiCloudUploadOutline,
  };
  let initial = $state.raw<QueueResponseDto[]>([]);
  const visibleQueues = $derived(queues.length > 0 ? queues : initial);
  $effect(() => {
    if (queues.length > 0 || !queueManager.loading) return;
    const controller = new AbortController();
    const names = pipelineNodes.flatMap(({ queue }) => nodeQueues(queue));
    void readInitialQueues(names, controller.signal, (queue) => {
      initial = [...initial, queue];
    });
    return () => {
      controller.abort();
      initial = [];
    };
  });
  const historyKey = 'pipeline:coverage:v2:' + authManager.user.id;
  let history = $state.raw(readHistory(historyKey));
  const live = $derived(queues.find((q) => q.name === QueueName.MetadataExtraction)?.metadataProgress);
  const pending = $derived(queues.length === 0 && (queueManager.snapshots.length === 0 || queueManager.loading));
  $effect(() => {
    const timestamp = queueManager.snapshots.at(-1)?.timestamp;
    if (live && timestamp) {
      history = { timestamp, progress: live };
      saveHistory(historyKey, { timestamp, progress: live });
    }
  });
  let devices = $state.raw<MobileDevice[]>();
  $effect(() =>
    watchMobileDevices((snapshot) => {
      devices = snapshot;
    }),
  );
  let selected = $state<NodeId>();
  const iphone = watchProgress(requestIphoneBackupProgress);
  const dates = watchProgress(requestTimelineDate);
  const dateCommands: TimelineDateCommand[] = ['start', 'pause', 'resume', 'retry'];
  let assetId = $state('');
  let asset = $state<AssetResponseDto>();
  const scenes = createQuery(() => ({
    ...getSceneProgressQuery(),
    enabled: !asset,
    refetchInterval: selected === 'scenes' ? 10_000 : 30_000,
  }));
  const inventory = createQuery(() => ({
    ...getContentInventoryQuery(),
    enabled: !asset,
    refetchInterval: selected === 'fingerprints' ? 5000 : 30_000,
    staleTime: 5000,
  }));
  let busy = $state(false);
  let traceError = $state('');
  let generation = 0;
  const recorded = $derived(
    asset?.taskStatuses?.filter(({ taskName }) => pipelineNodes.some((node) => node.taskName === taskName)) ?? [],
  );
  const completed = $derived(recorded.filter(({ status }) => status === 'completed').length);
  const isInsv = $derived(asset?.originalFileName.toLowerCase().endsWith('.insv') ?? false);
  const retryAction = $derived(
    selected === QueueName.MetadataExtraction
      ? AssetJobName.RefreshMetadata
      : selected === QueueName.ThumbnailGeneration
        ? AssetJobName.RegenerateThumbnail
        : selected === QueueName.FaceDetection
          ? AssetJobName.RefreshFaces
          : undefined,
  );
  const isDisabled = (name: NodeId) => {
    const features = featureFlagsManager.value;
    if (name === QueueName.SmartSearch) {
      return !features.smartSearch;
    }
    if (name === QueueName.DuplicateDetection) {
      return !features.duplicateDetection;
    }
    if (name === QueueName.Ocr) {
      return !features.ocr;
    }
    if (name === QueueName.FaceDetection || name === QueueName.FacialRecognition) {
      return !features.facialRecognition;
    }
    return false;
  };

  const nodes = $derived(
    pipelineNodes
      .filter((node) => !asset || !isSource(node.queue))
      .filter((node) => (node.queue !== 'fingerprints' && node.queue !== 'scenes') || !asset)
      .map((node) => {
        const id = node.queue;
        const item =
          id === 'scenes'
            ? { title: $t('scene_ui.node'), icon: mdiImageMultipleOutline }
            : isSource(id)
              ? { title: $t(`pipeline.${id}`), icon: sourceIcons[id] }
              : id === 'timeline'
                ? { title: $t('pipeline.date'), icon: mdiCalendarCheckOutline }
                : id === 'fingerprints'
                  ? { title: $t('content_inventory.node'), icon: mdiFingerprint }
                  : asQueueItem($t, { name: id });
        return {
          ...node,
          ...item,
          title: id === QueueName.Library ? $t('pipeline.ingest') : item.title,
          hint:
            id === 'scenes'
              ? $t('scene_ui.hint')
              : id === 'timeline'
                ? $t('pipeline.date_hint')
                : id === 'fingerprints'
                  ? $t('content_inventory.hint')
                  : $t(`pipeline.hint.${id}`),
          coverageLabel: $t(
            id === 'scenes'
              ? 'scene_ui.coverage'
              : id === 'timeline'
                ? 'pipeline.date_processed'
                : id === QueueName.NikonPairing
                  ? 'photo_pairs.coverage'
                  : id === 'fingerprints'
                    ? 'content_inventory.index'
                    : id === QueueName.FacialRecognition
                      ? 'pipeline.faces'
                      : id === QueueName.Library
                        ? 'pipeline.files'
                        : 'pipeline.assets',
          ),
          runtime: pipelineRuntime(
            node,
            {
              asset,
              queues: visibleQueues,
              devices: devices?.length,
              pending,
              previous: history?.progress,
              scenes: scenes.data,
              sceneError: scenes.isError,
              timeline: dates.data,
              iphone: iphone.data,
              inventory: inventory.data,
              inventoryStale: inventory.isError,
              timelineStale: dates.stale,
              iphoneStale: iphone.stale,
            },
            isDisabled(id),
          ),
        };
      }),
  );
  const current = $derived(nodes.find((node) => node.queue === selected));
  const selectedTask = $derived(asset?.taskStatuses?.find((task) => task.taskName === current?.taskName));
  const stage = $derived(selected && (live ?? history?.progress)?.pipeline[selected]);
  const hash = $derived(visibleQueues.find((q) => q.name === QueueName.Library)?.externalContentHashProgress);
  function select(id: NodeId) {
    selected = id;
  }
  async function loadAsset(id: string, quiet = false) {
    id = id.trim();
    if (!/^[\da-f]{8}(-[\da-f]{4}){3}-[\da-f]{12}$/i.test(id)) {
      traceError = $t('pipeline.invalid_asset');
      return;
    }
    if (busy) {
      return;
    }
    const request = quiet ? generation : ++generation;
    if (!quiet) {
      if (selected === 'fingerprints' || selected === 'scenes') selected = undefined;
      asset = undefined;
      traceError = '';
    }
    busy = true;
    try {
      const result = await getAssetInfo({ id });
      if (request === generation) {
        asset = result;
        traceError = '';
      }
    } catch {
      if (request === generation) {
        traceError = $t('pipeline.asset_error');
      }
    } finally {
      if (request === generation) {
        busy = false;
      }
    }
  }
  function clearAsset() {
    generation++;
    asset = undefined;
    assetId = '';
    traceError = '';
    busy = false;
  }
  async function retryAsset() {
    if (!asset || !retryAction || busy) {
      return;
    }
    const id = asset.id;
    const request = ++generation;
    busy = true;
    try {
      await runAssetJobs({ assetJobsDto: { assetIds: [id], name: retryAction } });
      const result = await getAssetInfo({ id });
      if (request === generation) {
        asset = result;
        traceError = '';
      }
    } catch {
      if (request === generation) {
        traceError = $t('pipeline.retry_error');
      }
    } finally {
      if (request === generation) {
        busy = false;
      }
    }
  }
  $effect(() => {
    const id = asset?.id;
    if (!id) {
      return;
    }
    const timer = setInterval(() => {
      if (!busy) {
        void loadAsset(id, true);
      }
    }, 6000);
    return () => clearInterval(timer);
  });
</script>

<section aria-label={$t('pipeline.title')}>
  <div class="flex flex-wrap items-center justify-between gap-2 p-2">
    <h2 class="text-base font-semibold">{$t('pipeline.title')}</h2>
    <form
      class="flex w-full max-w-lg items-center gap-2"
      onsubmit={(event) => {
        event.preventDefault();
        void loadAsset(assetId);
      }}
    >
      <label class="sr-only" for="pipeline-asset-id">{$t('pipeline.asset_id')}</label>
      <input
        id="pipeline-asset-id"
        class="min-w-0 flex-1 rounded-lg border border-gray-300 bg-transparent px-3 py-2 text-sm dark:border-gray-600"
        placeholder={$t('pipeline.asset_id')}
        bind:value={assetId}
      />
      <button
        type="submit"
        disabled={busy}
        class="rounded-lg bg-immich-primary px-4 py-2 text-sm text-white disabled:opacity-50"
        >{$t('pipeline.trace')}</button
      >
      {#if asset}
        <button
          type="button"
          onclick={clearAsset}
          class="rounded-lg border border-gray-300 px-3 py-2 text-sm dark:border-gray-600"
          >{$t('pipeline.global')}</button
        >
      {/if}
    </form>
  </div>
  {#if traceError}<p class="mt-2 text-sm text-red-600 dark:text-red-400" role="alert">{traceError}</p>{/if}
  {#if asset}
    <div class="mb-2 rounded-lg bg-immich-primary/5 p-3 text-sm" aria-live="polite">
      <p class="font-medium break-all">{asset.originalFileName}</p>
      <p class="mt-1 text-gray-600 dark:text-gray-300">
        {$t('pipeline.trace_summary', { values: { completed, recorded: recorded.length } })}
      </p>
      {#if isInsv}<p class="mt-1 text-amber-700 dark:text-amber-300">{$t('pipeline.insv')}</p>{/if}
    </div>
  {/if}

  {#if !live && history && !asset}
    <p role="status" class="px-2 text-sm text-amber-700 dark:text-amber-300">
      {$t('pipeline.previous', { values: { time: new Date(history.timestamp).toLocaleString() } })}
    </p>
  {/if}
  {#if queues.length === 0}
    {#if pending}
      <p role="status" class="px-2 py-1 text-sm">{$t('pipeline.coverage_loading')}</p>
    {:else}
      <p role="alert" class="px-2 py-1 text-sm">
        {$t('pipeline.stale')}
        <button type="button" class="text-primary underline" onclick={() => void queueManager.refresh()}
          >{$t('retry')}</button
        >
      </p>
    {/if}
  {/if}
  <div
    class="relative h-[max(32rem,calc(100dvh-18rem))] overflow-hidden rounded-xl border border-gray-200 dark:border-gray-700"
  >
    <PipelineCanvas {nodes} {selected} onselect={select} />
    {#if current && selected}
      {#key selected}
        <PipelineDetails node={current} {nodes} onselect={select} onclose={() => (selected = undefined)}>
          {#if !isSource(selected) && selected !== 'fingerprints' && selected !== 'scenes'}
            {#if config.data?.job}
              <QueueConcurrency
                name={selected === 'timeline' ? 'timelineDate' : selected}
                title={current.title}
                jobs={config.data.job}
              />
              {#if selected === QueueName.MetadataExtraction}
                <QueueConcurrency name={QueueName.Sidecar} title={$t('admin.sidecar_job')} jobs={config.data.job} />
              {/if}
            {:else if config.isError}
              <button type="button" class="text-primary" onclick={() => config.refetch()}
                >{$t('admin.job_settings')} · {$t('retry')}</button
              >
            {/if}
          {/if}
          {#if !asset && selected !== 'scenes'}<ActiveFiles node={selected} />{/if}
          {#if asset}
            <p>
              {$t(stateKeys[current.runtime.state])}
            </p>
            <div class="flex flex-wrap items-center gap-2">
              {#if selectedTask}<span>{$t('pipeline.attempts', { values: { count: selectedTask.attempts } })}</span
                >{/if}
              {#if retryAction}
                <button
                  type="button"
                  disabled={busy ||
                    selectedTask?.status === 'running' ||
                    selectedTask?.status === 'queued' ||
                    isDisabled(selected) ||
                    (isInsv && selected === QueueName.MetadataExtraction)}
                  onclick={() => void retryAsset()}
                  class="rounded-lg border border-immich-primary px-3 py-1 text-immich-primary disabled:opacity-40"
                  >{$t('pipeline.retry_asset')}</button
                >
              {/if}
            </div>
            {#if selectedTask?.errorMessage}<p class="mt-2 text-sm break-all text-red-600 dark:text-red-400">
                {selectedTask.errorMessage}
              </p>{/if}
          {/if}

          {#if isSource(selected)}
            {#if selected === 'mobile'}
              <section class="space-y-3">
                {#if devices === undefined}
                  <p>{$t('pipeline.stale')}</p>
                {:else if devices.length === 0}
                  <p>{$t('pipeline.no_devices')}</p>
                {:else}
                  <p class="font-semibold text-emerald-700 dark:text-emerald-300">
                    {$t('pipeline.online')} · {devices.length}
                  </p>
                  <ul class="divide-y divide-gray-200 dark:divide-gray-700">
                    {#each devices as device, index (index)}
                      <li class="space-y-1 py-3">
                        <div class="flex items-center gap-2">
                          <span class="size-2 rounded-full bg-emerald-500"></span><strong class="break-all"
                            >{device.model}</strong
                          >
                          <span class="ms-auto text-xs"
                            >{$t(device.state === 'foreground' ? 'pipeline.foreground' : 'pipeline.background')}</span
                          >
                        </div>
                        <p>{device.system} · Unimich {device.version}</p>
                        <p class="text-xs text-gray-600 dark:text-gray-300">
                          {$t('pipeline.last_heartbeat')} ·
                          <time datetime={device.lastSeen}>{new Date(device.lastSeen).toLocaleTimeString()}</time>
                        </p>
                      </li>
                    {/each}
                  </ul>
                {/if}
                <p class="text-sm text-gray-600 dark:text-gray-300">{$t('pipeline.heartbeat_note')}</p>
              </section>
            {:else if selected === 'scan' || selected === 'watch'}
              {const enabled = $derived(library?.[selected]?.enabled)}
              <p>
                {$t(selected === 'watch' ? 'admin.library_watching_settings' : 'admin.library_scanning')} · {$t(
                  enabled === undefined
                    ? config.isPending
                      ? 'loading'
                      : 'pipeline.stale'
                    : enabled
                      ? 'pipeline.configured'
                      : 'pipeline.unconfigured',
                )}
              </p>
              {#if selected === 'scan' && library?.scan?.enabled && library.scan.cronExpression}
                <p>{$t('admin.cron_expression')} <code>{library.scan.cronExpression}</code></p>
              {/if}
              <p>{$t('pipeline.config_note')}</p>
              <div class="flex gap-4 text-primary underline">
                <a href={Route.libraries()}>{$t('external_libraries')}</a>
                <a href={Route.systemSettings()}>{$t('admin.system_settings')}</a>
              </div>
            {:else}
              <p>{$t('pipeline.upload_note')}</p>
            {/if}
          {:else if selected === 'scenes'}
            {#if scenes.data}
              {const p = $derived(scenes.data)}
              <dl class="grid grid-cols-2 gap-2 tabular-nums">
                <dt>{$t('scene_ui.coverage')}</dt>
                <dd>{p.successful.toLocaleString()} / {p.candidates.toLocaleString()}</dd>
                <dt>{$t('scene_ui.remaining')}</dt>
                <dd>{current.runtime.remainingGroups?.toLocaleString()}</dd>
                <dt>{$t('failed')}</dt>
                <dd>{p.failed.toLocaleString()}</dd>
                <dt>{$t('scene_ui.published')}</dt>
                <dd>{p.published.toLocaleString()}</dd>
              </dl>
              <p>
                {$t('scene_ui.snapshot')} · {p.phase === 'incremental' ? $t('scene_ui.incremental') : p.phase} · {new Date(
                  p.generatedAt,
                ).toLocaleString()}
              </p>
              <p>{$t('scene_ui.scope')}</p>
            {/if}
            {#if scenes.isError || current.runtime.stale}<p role="alert">
                {$t('pipeline.stale')}
                <button type="button" class="text-primary underline" onclick={() => scenes.refetch()}
                  >{$t('retry')}</button
                >
              </p>
            {:else if !scenes.data}<p>{$t('loading')}</p>{/if}
          {:else if selected === 'fingerprints'}
            <ContentInventoryPanel progress={inventory.data} stale={inventory.isError} />
            {#if hash && hash.total > 0}
              <p>
                {$t('pipeline.external_hashes_count', {
                  values: {
                    completed: hash.indexed,
                    total: hash.total,
                    percent: ((hash.indexed * 100) / hash.total).toFixed(1),
                  },
                })}
              </p>
              <progress
                class="w-full"
                aria-label={$t('pipeline.external_hashes_progress')}
                value={hash.indexed}
                max={hash.total}
              ></progress>
            {/if}

            {#if iphone.data?.enabled}
              <h2 class="border-t border-gray-200 pt-3 text-lg font-semibold dark:border-gray-700">
                {$t('iphone_backup.title')}
              </h2>
              {#if config.data?.job}<QueueConcurrency
                  name="iphone"
                  title={$t('iphone_backup.title')}
                  jobs={config.data.job}
                />{/if}
              <IphoneBackupPanel
                progress={iphone.data}
                stale={iphone.stale}
                busy={iphone.busy}
                oncommand={iphone.refresh}
              />
            {:else if iphone.stale}<p role="alert">{$t('iphone_backup.stale')}</p>{/if}
          {:else if selected === 'timeline'}
            {#if dates.stale && !asset}<p role="alert">{$t('pipeline.stale')}</p>{/if}
            {#if dates.data && !asset && current.runtime.coverage}
              {const progress = $derived(dates.data)}
              {const processed = $derived(current.runtime.coverage.completed)}
              {const covered = $derived(current.runtime.dateCoverage)}
              <p class="font-semibold">
                {$t(current.runtime.dateSettled ? 'pipeline.date_settled' : stateKeys[current.runtime.state])}
                {#if progress.failed}<span class="ms-2 text-red-600 dark:text-red-300"
                    >{$t('failed')} {progress.failed.toLocaleString($locale)}</span
                  >{/if}
              </p>
              {#each [{ label: 'pipeline.date_processed' as const, value: processed }, { label: 'pipeline.date_coverage' as const, value: covered }] as row (row.label)}
                <section class="space-y-1 rounded-lg border border-gray-200 p-3 text-sm dark:border-gray-700">
                  <h3 class="flex flex-wrap justify-between gap-1 font-semibold">
                    <span>{$t(row.label)}</span>
                    {#if row.value !== undefined}<span class="tabular-nums"
                        >{coveragePercent(row.value, progress.total, $locale)}</span
                      >{/if}
                  </h3>
                  {#if row.value !== undefined}
                    {#if progress.total > 0}<progress
                        class="block h-2 w-full accent-primary"
                        aria-label={$t(row.label)}
                        value={row.value}
                        max={progress.total}
                      ></progress>{/if}
                    <p class="tabular-nums">
                      {row.value.toLocaleString($locale)} / {progress.total.toLocaleString($locale)}
                    </p>
                    {#if row.label === 'pipeline.date_processed'}
                      <p>
                        {$t('pipeline.date_stats', {
                          values: {
                            completed: progress.completed,
                            skipped: progress.skipped,
                            failed: progress.failed,
                            queued: progress.queued,
                            running: progress.running,
                            pending: Math.max(0, progress.total - processed - progress.running - progress.queued),
                          },
                        })}
                      </p>
                    {:else}
                      <p>
                        {$t('pipeline.date_sources', {
                          values: {
                            existing: progress.existing,
                            written: progress.written,
                            video: progress.videoExisting ?? 0,
                          },
                        })}
                      </p>
                      {#if progress.protected !== undefined && progress.unsupported !== undefined && progress.total > row.value}
                        <p>
                          {$t('pipeline.date_audit', {
                            values: {
                              protected: progress.protected,
                              confirmed: progress.videoConfirmed ?? 0,
                              missing: progress.videoMissing ?? 0,
                              unsupported: progress.unsupported,
                              failed: progress.failed,
                              other: Math.max(
                                0,
                                processed -
                                  row.value -
                                  progress.protected -
                                  progress.unsupported -
                                  progress.failed -
                                  (progress.videoMissing ?? 0) -
                                  (progress.videoConfirmed ?? 0),
                              ),
                              pending: progress.total - processed,
                            },
                          })}
                        </p>
                      {/if}
                    {/if}
                  {:else}<p>{$t('pipeline.stale')}</p>{/if}
                </section>
              {/each}
              {#if progress.videos !== undefined && progress.videoProcessed !== undefined}
                <section class="space-y-1 rounded-lg border border-gray-200 p-3 text-sm dark:border-gray-700">
                  <h3 class="font-semibold">
                    {$t('pipeline.date_video_title', {
                      values: { processed: progress.videoProcessed, total: progress.videos },
                    })}
                  </h3>
                  {#if progress.videos > 0}<progress
                      class="block h-2 w-full accent-primary"
                      aria-label={$t('videos')}
                      value={progress.videoProcessed}
                      max={progress.videos}
                    ></progress>{/if}
                  <p>
                    {$t('pipeline.date_videos', {
                      values: {
                        existing: progress.videoExisting ?? 0,
                        confirmed: progress.videoConfirmed ?? 0,
                        missing: progress.videoMissing ?? 0,
                        failed: progress.videoFailed ?? 0,
                        pending: progress.videos - progress.videoProcessed,
                      },
                    })}
                  </p>
                </section>
              {/if}
              <p class="text-sm text-gray-600 dark:text-gray-300">
                {$t('pipeline.date_policy', { values: { hidden: progress.hiddenVideos ?? 0 } })}
              </p>
              <div class="flex flex-wrap gap-2">
                {#each dateCommands as command (command)}
                  <button
                    type="button"
                    class="rounded-lg border px-3 py-2 text-primary disabled:opacity-40"
                    disabled={dates.busy || dates.stale || !progress.enabled}
                    onclick={() => void dates.refresh(command)}>{$t(`pipeline.date_actions.${command}`)}</button
                  >
                {/each}
              </div>
            {/if}
          {:else}
            <p class="text-xs font-medium text-gray-600 dark:text-gray-300">{$t('pipeline.global_controls')}</p>
            {#if !live && history}
              <p>{$t('pipeline.previous', { values: { time: new Date(history.timestamp).toLocaleString() } })}</p>
              {#if selected === QueueName.MetadataExtraction}
                <p>
                  {$t('pipeline.assets_count', {
                    values: { completed: history.progress.completed, total: history.progress.total },
                  })}
                </p>
              {/if}
            {/if}
            {#if stage && selected !== QueueName.MetadataExtraction}
              <p>
                {$t(
                  selected === QueueName.Library
                    ? 'pipeline.ingest_count'
                    : stage.unit === 'faces'
                      ? 'pipeline.faces_count'
                      : 'pipeline.assets_count',
                  { values: { completed: stage.completed, total: stage.total } },
                )}
              </p>
              {#if selected === QueueName.FacialRecognition && stage.assigned !== undefined}
                <p>
                  {$t('pipeline.face_results', {
                    values: { assigned: stage.assigned, unmatched: stage.completed - stage.assigned },
                  })}
                </p>
                <p>
                  {$t('pipeline.face_pending', {
                    values: { unknown: stage.notStarted ?? 0, deferred: stage.queued ?? 0, failed: stage.failed ?? 0 },
                  })}
                </p>
              {:else if stage.notStarted !== undefined && stage.blocked !== undefined && stage.failed !== undefined}
                <p>
                  {$t('pipeline.remaining_count', {
                    values: { pending: stage.notStarted, blocked: stage.blocked, failed: stage.failed },
                  })}
                </p>
              {/if}
            {/if}
            {#if selected === QueueName.NikonPairing}<PhotoPairs />{/if}
            {#if !asset && selected === QueueName.Library && stage?.failed}<ThumbnailIssues ingest />{/if}
            {#if !asset && selected === QueueName.ThumbnailGeneration}<ThumbnailIssues />{/if}
            <QueuePanel
              embedded={selected !== QueueName.MetadataExtraction}
              queues={visibleQueues}
              only={nodeQueues(selected)}
            />
          {/if}
        </PipelineDetails>
      {/key}
    {/if}
  </div>
  <p class="mt-2 px-2 text-xs text-gray-600 dark:text-gray-300">
    {$t('pipeline.canvas_help')}
    {$t(asset ? 'pipeline.asset_legend' : 'pipeline.global_legend')}
  </p>
</section>

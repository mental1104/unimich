<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { featureFlagsManager } from '#lib/managers/feature-flags-manager.svelte.ts';
  import { queueManager } from '#lib/managers/queue-manager.svelte.ts';
  import { getAdminConfigQuery } from '#lib/queries/config-admin.query.ts';
  import { getContentInventoryQuery } from '#lib/queries/content-inventory.query.ts';
  import { getPhotographyProgressQuery } from '#lib/queries/photography-progress.query.ts';
  import { readInitialQueues } from '#lib/queries/queue.query.ts';
  import { getSceneProgressQuery } from '#lib/queries/scene-progress.query.ts';
  import { getRuleProgressQuery } from '#lib/queries/tag-rules.query.ts';
  import { getSpeechQuery } from '#lib/queries/video-speech.query.ts';
  import { Route } from '#lib/route.ts';
  import { asQueueItem } from '#lib/services/queue.service.ts';
  import { requestTimelineDate, type TimelineDateCommand } from '#lib/services/timeline-date.service.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { watchMobileDevices, type MobileDevice } from '#lib/stores/websocket.ts';
  import { isSource, nodeQueues, pipelineNodes, type NodeId } from '#lib/utils/asset-pipeline.ts';
  import { coveragePercent, pipelineRuntime, stateKeys, type SemanticProgress } from '#lib/utils/pipeline-runtime.ts';
  import {
    AssetJobName,
    QueueName,
    getAssetInfo,
    getBaseUrl,
    runAssetJobs,
    type AssetResponseDto,
    type QueueResponseDto,
  } from '@immich/sdk';
  import {
    mdiCalendarCheckOutline,
    mdiCameraOutline,
    mdiCellphoneArrowDown,
    mdiCloudUploadOutline,
    mdiFingerprint,
    mdiFolderEyeOutline,
    mdiFolderSearchOutline,
    mdiImageMultipleOutline,
    mdiSubtitlesOutline,
    mdiTagOutline,
  } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import ActiveFiles from './ActiveFiles.svelte';
  import ContentInventoryPanel from './ContentInventoryPanel.svelte';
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
  const dates = watchProgress(requestTimelineDate);
  const dateCommands: TimelineDateCommand[] = ['start', 'pause', 'resume', 'retry'];
  let assetId = $state('');
  let asset = $state<AssetResponseDto>();
  async function semanticRequest(paused?: boolean): Promise<SemanticProgress> {
    const response = await fetch(getBaseUrl() + '/admin/fork/semantic', {
      cache: 'no-store',
      credentials: 'include',
      method: paused === undefined ? 'GET' : 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: paused === undefined ? undefined : JSON.stringify({ paused }),
    });
    if (!response.ok) throw new Error('Semantic status unavailable');
    return response.json();
  }
  const semantic = createQuery(() => ({
    queryKey: ['semantic-progress'],
    queryFn: () => semanticRequest(),
    enabled: !asset,
    refetchInterval: selected === 'semantic' ? 5000 : 30_000,
  }));
  const enrichment = createQuery(() => ({ ...getRuleProgressQuery(), enabled: !asset, refetchInterval: 30_000 }));
  const speech = createQuery(() => ({ ...getSpeechQuery(), enabled: !asset, refetchInterval: 30_000 }));
  const photography = createQuery(() => ({
    ...getPhotographyProgressQuery(),
    enabled: !asset,
    refetchInterval: selected === 'photography' ? 3000 : 10_000,
  }));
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
      .filter(
        (node) =>
          (node.queue !== 'enrichment' &&
            node.queue !== 'speech' &&
            node.queue !== 'semantic' &&
            node.queue !== 'fingerprints' &&
            node.queue !== 'photography' &&
            node.queue !== 'scenes') ||
          !asset,
      )
      .map((node) => {
        const id = node.queue;
        const item =
          id === 'enrichment'
            ? { title: '标签富化', icon: mdiTagOutline }
            : id === 'speech'
              ? { title: $t('videoSpeech.node'), icon: mdiSubtitlesOutline }
              : id === 'semantic'
                ? { title: $t('offlineSemantic.node'), icon: mdiImageMultipleOutline }
                : id === 'photography'
                  ? { title: $t('photography_ui.node'), icon: mdiCameraOutline }
                  : id === 'scenes'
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
          title:
            id === QueueName.SmartSearch
              ? $t('offlineSemantic.vector')
              : id === QueueName.Library
                ? $t('pipeline.ingest')
                : item.title,
          hint:
            id === 'enrichment'
              ? '元数据就绪后按个人规则匹配，结果独立保存。'
              : id === 'speech'
                ? $t('videoSpeech.hint')
                : id === 'semantic'
                  ? $t('offlineSemantic.hint')
                  : id === 'photography'
                    ? $t('photography_ui.hint')
                    : id === 'scenes'
                      ? $t('scene_ui.hint')
                      : id === 'timeline'
                        ? $t('pipeline.date_hint')
                        : id === 'fingerprints'
                          ? $t('content_inventory.hint')
                          : $t(`pipeline.hint.${id}`),
          coverageLabel: $t(
            id === 'speech'
              ? 'videoSpeech.coverage'
              : id === 'photography'
                ? 'photography_ui.coverage'
                : id === 'scenes'
                  ? 'scene_ui.coverage'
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
              enrichment: enrichment.data,
              enrichmentError: enrichment.isError,
              speech: speech.data,
              speechError: speech.isError,
              semantic: semantic.data,
              semanticError: semantic.isError,
              photography: photography.data,
              photographyError: photography.isError,
              scenes: scenes.data,
              sceneError: scenes.isError,
              timeline: dates.data,
              inventory: inventory.data,
              inventoryStale: inventory.isError,
              timelineStale: dates.stale,
            },
            isDisabled(id),
          ),
        };
      }),
  );
  const current = $derived(nodes.find((node) => node.queue === selected));
  const selectedTask = $derived(asset?.taskStatuses?.find((task) => task.taskName === current?.taskName));
  const stage = $derived(selected && (live ?? history?.progress)?.pipeline[selected]);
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
      if (selected && ['enrichment', 'speech', 'semantic', 'fingerprints', 'photography', 'scenes'].includes(selected))
        selected = undefined;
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
          {#if !isSource(selected) && selected !== 'fingerprints' && selected !== 'enrichment' && selected !== 'speech' && selected !== 'semantic' && selected !== 'photography' && selected !== 'scenes'}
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
          {#if !asset && selected !== 'enrichment' && selected !== 'speech' && selected !== 'semantic' && selected !== 'photography' && selected !== 'scenes'}<ActiveFiles
              node={selected}
            />{/if}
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
          {:else if selected === 'enrichment'}
            {#if enrichment.data}
              {const p = $derived(enrichment.data)}
              <p>共 {p.total} 条规则 · 已启用 {p.enabled} · 待执行 {p.due} · 失败 {p.failed}</p>
              <p>最近检查 {p.last ? new Date(p.last).toLocaleString() : '暂无记录'}</p>
              <p>在「标签管理 → 富化规则」中预览、注册或暂停个人规则。</p>
            {:else}{enrichment.isError ? '状态不可用' : '加载中…'}{/if}
          {:else if selected === 'speech'}
            {#if speech.data}
              {const p = $derived(speech.data)}
              <dl class="grid grid-cols-[1fr_auto] gap-2 tabular-nums">
                {#each ['subtitles', 'noAudio', 'noSpeech', 'uncertain', 'nas', 'gpu'] as const as key (key)}
                  <dt>{$t(`videoSpeech.${key}`)}</dt>
                  <dd>{p[key]}</dd>
                {/each}
                <dt>{$t('failed')}</dt>
                <dd>{p.failed}</dd>
              </dl>
            {/if}
          {:else if selected === 'semantic'}
            {#if semantic.data}
              {const progress = $derived(semantic.data)}
              <p>
                {progress.completed} / {progress.total} · {$t('photography_ui.remaining')}
                {progress.total - progress.completed}
              </p>
              <p>{$t('offlineSemantic.retry')} {progress.retries}</p>
              <button
                type="button"
                class="text-primary underline"
                disabled={busy}
                onclick={async () => {
                  busy = true;
                  try {
                    await semanticRequest(!progress.paused);
                  } catch {
                    traceError = $t('offlineSemantic.retry');
                  } finally {
                    busy = false;
                    await semantic.refetch();
                  }
                }}>{$t(progress.paused ? 'offlineSemantic.resume' : 'offlineSemantic.pause')}</button
              >
            {/if}
          {:else if selected === 'photography'}
            {#if photography.data}
              {const p = $derived(photography.data)}
              {#if p.total > 0}
                <div class="flex items-center gap-3 tabular-nums">
                  <progress
                    class="h-2 flex-1 accent-primary"
                    aria-label={$t('photography_ui.coverage')}
                    max={p.total}
                    value={p.completed}
                  ></progress>
                  <span>{coveragePercent(p.completed, p.total, $locale)}</span>
                </div>
              {/if}
              <dl class="grid grid-cols-2 gap-2 tabular-nums">
                <dt>{$t('photography_ui.coverage')}</dt>
                <dd>{p.completed.toLocaleString()} / {p.total.toLocaleString()}</dd>
                <dt>{$t('photography_ui.remaining')}</dt>
                <dd>{current.runtime.waiting?.toLocaleString()}</dd>
                <dt>{$t('photography_ui.deferred')}</dt>
                <dd>{p.deferred.toLocaleString()}</dd>
                <dt>{$t('failed')}</dt>
                <dd>{p.failed.toLocaleString()}</dd>
                <dt>{$t('photography_ui.batch')}</dt>
                <dd>{p.batchDone.toLocaleString()} / {p.batchSize.toLocaleString()}</dd>
                <dt>{$t('photography_ui.device')}</dt>
                <dd>{p.device === 'mac' ? 'Mac mini' : p.device.toUpperCase()}</dd>
              </dl>
              <p>
                {#if !current.runtime.stale}{$t(`photography_ui.${p.phase}`)} ·
                {/if}{new Date(p.generatedAt).toLocaleString()}
              </p>
            {/if}
            {#if photography.isError || current.runtime.stale}
              <p role="alert">
                {$t('pipeline.stale')}
                <button type="button" class="text-primary underline" onclick={() => photography.refetch()}
                  >{$t('retry')}</button
                >
              </p>
            {:else if !photography.data}<p>{$t('loading')}</p>{/if}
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
          {:else if selected === 'timeline'}
            {#if dates.stale && !asset}<p role="alert">{$t('pipeline.stale')}</p>{/if}
            {#if dates.data && !asset && current.runtime.coverage}
              {const progress = $derived(dates.data)}
              {const counts = $derived(current.runtime.coverage)}
              <p class="font-semibold">
                {$t('pipeline.assets_count', { values: { completed: counts.completed, total: counts.total } })}
              </p>
              <p class="text-sm">
                {$t('pipeline.date_stats', {
                  values: {
                    queued: progress.queued,
                    running: progress.running,
                    pending: counts.notStarted ?? 0,
                    failed: progress.failed,
                    skipped: counts.skipped ?? 0,
                  },
                })}
              </p>
              <section
                class="space-y-2 rounded-lg border border-gray-200 p-3 text-sm tabular-nums dark:border-gray-700"
              >
                <h3 class="font-semibold">
                  {$t('pipeline.date_sources', {
                    values: {
                      total: progress.total - (progress.videoProcessed === undefined ? 0 : (progress.videos ?? 0)),
                    },
                  })}
                </h3>
                <p>
                  {$t('pipeline.date_images', {
                    values: {
                      existing: progress.existing ?? 0,
                      databaseOnly: progress.databaseOnly ?? 0,
                      linked: progress.linked ?? 0,
                      written: progress.written ?? 0,
                      protected: progress.protected ?? 0,
                      unsupported: progress.unsupported ?? 0,
                      failed: progress.failed - (progress.videoFailed ?? 0),
                    },
                  })}
                </p>
              </section>
              {#if progress.videos !== undefined && progress.videoProcessed !== undefined}
                <section
                  class="space-y-2 rounded-lg border border-gray-200 p-3 text-sm tabular-nums dark:border-gray-700"
                >
                  <h3 class="font-semibold">
                    {$t('pipeline.date_video_title', { values: { total: progress.videos } })}
                  </h3>
                  <p>
                    {$t('pipeline.date_videos', {
                      values: {
                        existing: progress.videoExisting ?? 0,
                        confirmed: progress.videoConfirmed ?? 0,
                        databaseOnly: progress.videoDatabaseOnly ?? 0,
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

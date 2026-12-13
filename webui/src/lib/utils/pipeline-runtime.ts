import type { ContentInventoryProgress } from '#lib/queries/content-inventory.query.ts';
import type { SceneProgress } from '#lib/queries/scene-progress.query.ts';
import type { IphoneBackupProgress } from '#lib/services/iphone-backup.service.ts';
import type { TimelineDateProgress } from '#lib/services/timeline-date.service.ts';
import { QueueName, type AssetResponseDto, type QueueResponseDto } from '@immich/sdk';
import type { Translations } from 'svelte-i18n';
import { getPipelineState, isSource, type PipelineNode, type PipelineState } from './asset-pipeline.ts';

export type Runtime = {
  state: PipelineState;
  remainingGroups?: number;
  devices?: number;
  xmp?: boolean;
  phone?: Pick<IphoneBackupProgress, 'ready' | 'total'>;
  waiting?: number;
  active?: number;
  completed?: number;
  retained?: boolean;
  ingest?: boolean;
  failed?: number;
  coverage?: {
    completed: number;
    total: number;
    failed?: number;
    blocked?: number;
    queued?: number;
    running?: number;
    skipped?: number;
    notStarted?: number;
  };
  stale?: boolean;
};

type Snapshot = {
  scenes?: SceneProgress;
  sceneError?: boolean;
  devices?: number;
  queues: QueueResponseDto[];
  pending?: boolean;
  previous?: QueueResponseDto['metadataProgress'];
  asset?: AssetResponseDto;
  timeline?: TimelineDateProgress;
  inventory?: ContentInventoryProgress;
  inventoryStale?: boolean;
  iphone?: IphoneBackupProgress;
  timelineStale: boolean;
  iphoneStale: boolean;
};

// 全库与手机备份存在交集。两个分母单列，批次的作业数不能当作资产数。
function fingerprintRuntime({ inventory, inventoryStale, iphone, iphoneStale }: Snapshot): Runtime {
  const phone = iphone?.enabled ? iphone : undefined;
  const stale = inventoryStale || iphoneStale;
  const result: Runtime = { state: 'loading', stale, phone };
  if (inventory) result.coverage = { completed: inventory.ready, total: inventory.total, failed: inventory.failed };
  if (stale) return { ...result, state: 'unavailable' };
  const queue = inventory?.queue;
  const counts = queue?.counts;
  if (counts?.active || phone?.state === 'running') result.state = 'running';
  else if (inventory?.failed || phone?.state === 'failed' || (counts?.failed && inventory?.pending))
    result.state = 'failed';
  else if (queue?.paused || phone?.state === 'paused') result.state = 'paused';
  else if (phone?.state === 'queued') result.state = 'queued';
  else if (counts && ['waiting', 'paused', 'waiting-children', 'delayed'].some((key) => counts[key]))
    result.state = queue?.workerOnline ? 'queued' : 'blocked';
  else if (inventory && iphone) {
    if (
      inventory.pending ||
      inventory.ready !== inventory.total ||
      phone?.pending ||
      (phone && phone.ready !== phone.total)
    )
      result.state = 'incomplete';
    else if (inventory.gateRequested && !inventory.gateReady) result.state = 'blocked';
    else result.state = inventory.total || phone?.total ? 'completed' : 'idle';
  }
  return result;
}

/** 队列保留的作业数与数据库覆盖率口径不同。单资产模式只显示任务账本。 */
export function pipelineRuntime(node: PipelineNode, snapshot: Snapshot, disabled: boolean): Runtime {
  const { queues, asset, timeline, timelineStale } = snapshot;
  const id = node.queue;
  if (id === 'mobile' && snapshot.devices !== undefined) return { state: 'source', devices: snapshot.devices };
  if (isSource(id)) return { state: 'source' };
  if (asset) return { state: getPipelineState(node, undefined, asset, disabled) };
  if (id === 'timeline') {
    if (!timeline) return { state: 'loading', stale: timelineStale };
    const { total, failed, queued, running, existing, written, videoExisting = 0, videoConfirmed = 0 } = timeline;
    if (!Number.isFinite(total)) return { state: timeline.state, stale: timelineStale };
    if (existing === undefined || written === undefined) return { state: 'unavailable', stale: timelineStale };
    // 账本把已有日期记作跳过，用户确认记作成功。按资产归类，避免重复计数。
    const completed = existing + written + (timeline.linked ?? 0) + videoExisting + videoConfirmed;
    const terminal = timeline.completed + timeline.skipped;
    const coverage = {
      completed,
      total,
      failed,
      queued,
      running,
      skipped: Math.max(0, terminal - completed),
      notStarted: Math.max(0, total - terminal - failed - queued - running),
    };
    return {
      state: coverageState(timeline.state, id, coverage, timelineStale),
      waiting: queued,
      active: running,
      retained: true,
      failed,
      stale: timelineStale,
      coverage,
    };
  }
  if (id === 'scenes') {
    const p = snapshot.scenes;
    if (!p?.available) return { state: snapshot.sceneError ? 'unavailable' : 'loading' };
    const remainingGroups = p.candidates - p.successful - p.failed;
    const stale = snapshot.sceneError;
    return {
      state: stale
        ? 'unavailable'
        : p.failed
          ? 'failed'
          : remainingGroups
            ? 'incomplete'
            : p.candidates
              ? 'completed'
              : 'idle',
      stale,
      remainingGroups,
      failed: p.failed,
      coverage: { completed: p.successful, total: p.candidates },
    };
  }
  if (id === 'fingerprints') return fingerprintRuntime(snapshot);
  const queue = queues.find((q) => q.name === id);
  const live = queues.find((q) => q.name === QueueName.MetadataExtraction)?.metadataProgress;
  const metadata = live ?? snapshot.previous;
  const coverage = id === QueueName.MetadataExtraction ? metadata : metadata?.pipeline[id];
  // 提取队列空闲时展示 XMP 工作量，覆盖率始终来自元数据账本，不叠加作业数。
  const sidecar = id === QueueName.MetadataExtraction ? queues.find((q) => q.name === QueueName.Sidecar) : undefined;
  const xmp =
    sidecar && getPipelineState(node, sidecar) !== 'idle' && (!queue || getPipelineState(node, queue) === 'idle');
  const current = xmp ? sidecar : queue;
  const counts = current?.statistics;
  return {
    state:
      current || disabled
        ? coverageState(
            getPipelineState(node, current, undefined, disabled),
            id,
            live && coverage,
            Boolean(!live && coverage),
          )
        : snapshot.pending
          ? 'loading'
          : 'unavailable',
    xmp,
    waiting: counts?.waiting,
    active: counts?.active,
    completed: counts?.completed,
    retained: true,
    ingest: id === QueueName.Library,
    failed: counts?.failed,
    coverage,
  };
}

// 活动、暂停、禁用优先。仅本轮图库快照能判定完成，留存作业与当前覆盖范围不同。
function coverageState(
  state: PipelineState,
  id: PipelineNode['queue'],
  progress?: Runtime['coverage'],
  cached = false,
): PipelineState {
  if (state === 'idle' && cached) return 'loading';
  if (state !== 'idle' || !progress || progress.total <= 0) return state;
  if (progress.failed) return 'failed';
  if (id !== QueueName.FacialRecognition && progress.notStarted) return 'backfill';
  if (progress.blocked) return 'blocked';
  if (
    id !== QueueName.MetadataExtraction &&
    progress.skipped &&
    progress.completed + progress.skipped === progress.total &&
    !progress.queued &&
    !progress.running &&
    !progress.notStarted
  )
    return 'skipped';
  if (
    progress.completed !== progress.total ||
    progress.queued ||
    progress.running ||
    progress.notStarted ||
    progress.skipped
  ) {
    return id === QueueName.FacialRecognition && progress.notStarted ? 'unverified' : 'incomplete';
  }
  return 'completed';
}

export const stateKeys = {
  source: 'pipeline.source',
  blocked: 'pipeline.blocked',
  backfill: 'pipeline.backfill',
  incomplete: 'pipeline.incomplete',
  unverified: 'pipeline.unverified',
  loading: 'loading',
  unavailable: 'pipeline.stale',
  completed: 'completed',
  queued: 'asset_task_status.queued',
  running: 'asset_task_status.running',
  failed: 'asset_task_status.failed',
  skipped: 'asset_task_status.skipped',
  unknown: 'pipeline.state.unknown',
  idle: 'pipeline.state.idle',
  paused: 'pipeline.state.paused',
  disabled: 'pipeline.state.disabled',
  present: 'pipeline.state.present',
} as const satisfies Record<PipelineState, Translations>;

// 避免将仍有缺口的进度舍入为 100%，也不把很小的非零进度显示为零。
export function coveragePercent(value: number, total: number, locale: string) {
  if (total <= 0 || value < 0 || value > total) return '—';
  const ratio = value / total;
  const format = new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: 2 });
  if (ratio > 0 && ratio < 0.0001) return '<' + format.format(0.0001);
  if (ratio < 1 && ratio > 0.9999) return '>' + format.format(0.9999);
  return format.format(ratio);
}

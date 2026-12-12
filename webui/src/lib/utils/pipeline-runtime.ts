import type { IphoneBackupProgress } from '#lib/services/iphone-backup.service.ts';
import type { TimelineDateProgress } from '#lib/services/timeline-date.service.ts';
import { QueueName, type AssetResponseDto, type QueueResponseDto } from '@immich/sdk';
import type { Translations } from 'svelte-i18n';
import { getPipelineState, isSource, type PipelineNode, type PipelineState } from './asset-pipeline.ts';

export type Runtime = {
  state: PipelineState;
  devices?: number;
  xmp?: boolean;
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
  devices?: number;
  queues: QueueResponseDto[];
  pending?: boolean;
  previous?: QueueResponseDto['metadataProgress'];
  asset?: AssetResponseDto;
  timeline?: TimelineDateProgress;
  iphone?: IphoneBackupProgress;
  timelineStale: boolean;
  iphoneStale: boolean;
};

/** 队列保留的作业数与数据库覆盖率口径不同。单资产模式只显示任务账本。 */
export function pipelineRuntime(node: PipelineNode, snapshot: Snapshot, disabled: boolean): Runtime {
  const { queues, asset, timeline, iphone, timelineStale, iphoneStale } = snapshot;
  const id = node.queue;
  if (id === 'mobile' && snapshot.devices !== undefined) return { state: 'source', devices: snapshot.devices };
  if (isSource(id)) return { state: 'source' };
  if (asset) return { state: getPipelineState(node, undefined, asset, disabled) };
  if (id === 'timeline') {
    return {
      state: timeline?.state ?? 'loading',
      waiting: timeline?.queued,
      active: timeline?.running,
      completed: timeline?.completed,
      failed: timeline?.failed,
      stale: timelineStale,
      // 在线图片总数与全量日期任务账本的范围不同，不能换算完成率。
    };
  }
  if (id === 'iphone') {
    return {
      state: iphone?.state ?? 'loading',
      waiting: iphone?.pending,
      completed: iphone?.ready,
      coverage: iphone && { completed: iphone.ready, total: iphone.total },
      stale: iphoneStale,
    };
  }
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

type Progress = NonNullable<QueueResponseDto['metadataProgress']>;

// 活动、暂停、禁用优先。仅本轮图库快照能判定完成，留存作业与当前覆盖范围不同。
function coverageState(
  state: PipelineState,
  id: PipelineNode['queue'],
  progress?: Progress['pipeline'][string] & { skipped?: number },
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
    return id === QueueName.FacialRecognition ? 'ungrouped' : 'incomplete';
  }
  return 'completed';
}

export const stateKeys = {
  source: 'pipeline.source',
  blocked: 'pipeline.blocked',
  backfill: 'pipeline.backfill',
  incomplete: 'pipeline.incomplete',
  ungrouped: 'pipeline.ungrouped',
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

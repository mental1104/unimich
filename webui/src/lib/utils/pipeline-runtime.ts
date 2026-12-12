import type { IphoneBackupProgress } from '#lib/services/iphone-backup.service.ts';
import type { TimelineDateProgress } from '#lib/services/timeline-date.service.ts';
import { QueueName, type AssetResponseDto, type QueueResponseDto } from '@immich/sdk';
import type { Translations } from 'svelte-i18n';
import { getPipelineState, isSource, type PipelineNode, type PipelineState } from './asset-pipeline.ts';

export type Runtime = {
  state: PipelineState;
  waiting?: number;
  active?: number;
  completed?: number;
  retained?: boolean;
  failed?: number;
  coverage?: { completed: number; total: number; failed?: number };
  stale?: boolean;
};

type Snapshot = {
  queues: QueueResponseDto[];
  pending?: boolean;
  sourceEnabled?: boolean;
  configPending?: boolean;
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
  if (isSource(id)) {
    if (id === 'mobile' || id === 'web') return { state: 'source' };
    if (snapshot.sourceEnabled === undefined) return { state: snapshot.configPending ? 'loading' : 'unavailable' };
    return { state: snapshot.sourceEnabled ? 'configured' : 'unconfigured' };
  }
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
  const metadata = queues.find((q) => q.name === QueueName.MetadataExtraction)?.metadataProgress ?? snapshot.previous;
  const coverage = id === QueueName.MetadataExtraction ? metadata : metadata?.pipeline[id];
  const counts = queue?.statistics;
  return {
    state:
      queue || disabled
        ? getPipelineState(node, queue, undefined, disabled)
        : snapshot.pending
          ? 'loading'
          : 'unavailable',
    waiting: counts?.waiting,
    active: counts?.active,
    completed: counts?.completed,
    retained: true,
    failed: counts?.failed,
    coverage,
  };
}

export const stateKeys = {
  source: 'pipeline.source',
  configured: 'pipeline.configured',
  unconfigured: 'pipeline.unconfigured',
  loading: 'loading',
  unavailable: 'pipeline.stale',
  completed: 'asset_task_status.completed',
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

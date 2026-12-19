import { QueueName, type AssetResponseDto, type QueueResponseDto } from '@immich/sdk';

export type PipelineQueue =
  | QueueName.Library
  | QueueName.MetadataExtraction
  | QueueName.ThumbnailGeneration
  | QueueName.NikonPairing
  | QueueName.SmartSearch
  | QueueName.FaceDetection
  | QueueName.Ocr
  | QueueName.DuplicateDetection
  | QueueName.FacialRecognition;

export const sources = ['scan', 'watch', 'mobile', 'web'] as const;
export type SourceId = (typeof sources)[number];
export function isSource(id: NodeId): id is SourceId {
  return (sources as readonly NodeId[]).includes(id);
}

export type NodeId =
  | SourceId
  | PipelineQueue
  | 'timeline'
  | 'fingerprints'
  | 'scenes'
  | 'photography'
  | 'enrichment'
  | 'speech'
  | 'semantic';
export type PipelineNode = { queue: NodeId; taskName?: string };
// XMP 是元数据提取的可选输入，队列命令仍按各自的真实名称发送。
export function nodeQueues(id: NodeId): QueueName[] {
  if (
    isSource(id) ||
    id === 'timeline' ||
    id === 'enrichment' ||
    id === 'speech' ||
    id === 'semantic' ||
    id === 'photography' ||
    id === 'scenes' ||
    id === 'fingerprints'
  )
    return [];
  return id === QueueName.MetadataExtraction ? [id, QueueName.Sidecar] : [id];
}

export type PipelineEdge = {
  from: NodeId;
  to: NodeId;
  kind: 'source' | 'main' | 'parallel' | 'branch';
  conditional?: boolean;
};

// 同层顺序只影响排版。旁路独立结束，不汇入虚构的完成任务。
export const pipelineNodes: PipelineNode[] = [
  ...sources.map((queue) => ({ queue })),
  { queue: QueueName.Library },
  { queue: 'timeline', taskName: 'timeline-date-freeze' },
  { queue: 'fingerprints' },
  { queue: QueueName.MetadataExtraction, taskName: 'metadata-extraction' },
  { queue: 'enrichment' },
  { queue: 'speech' },
  { queue: QueueName.NikonPairing, taskName: 'raw-pairing' },
  { queue: QueueName.ThumbnailGeneration, taskName: 'thumbnail-generation' },
  { queue: QueueName.SmartSearch, taskName: 'smart-search' },
  { queue: QueueName.FaceDetection, taskName: 'face-detection' },
  { queue: QueueName.Ocr, taskName: 'ocr' },
  { queue: 'semantic' },
  { queue: 'scenes' },
  { queue: 'photography' },
  { queue: QueueName.DuplicateDetection, taskName: 'duplicate-detection' },
  { queue: QueueName.FacialRecognition },
];

export const pipelineEdges: PipelineEdge[] = [
  // 来源是可选的数据入口，不要求四种来源都完成。
  ...sources.map<PipelineEdge>((from) => ({ from, to: QueueName.Library, kind: 'source' })),
  { from: QueueName.Library, to: 'timeline', kind: 'main' },
  { from: 'timeline', to: QueueName.MetadataExtraction, kind: 'main' },
  { from: QueueName.MetadataExtraction, to: QueueName.ThumbnailGeneration, kind: 'main' },
  { from: QueueName.MetadataExtraction, to: 'enrichment', kind: 'branch', conditional: true },
  { from: QueueName.MetadataExtraction, to: 'speech', kind: 'branch', conditional: true },
  { from: QueueName.MetadataExtraction, to: QueueName.NikonPairing, kind: 'branch', conditional: true },
  { from: 'timeline', to: 'fingerprints', kind: 'branch', conditional: true },
  { from: QueueName.ThumbnailGeneration, to: QueueName.SmartSearch, kind: 'parallel' },
  { from: QueueName.ThumbnailGeneration, to: QueueName.FaceDetection, kind: 'parallel' },
  { from: QueueName.ThumbnailGeneration, to: QueueName.Ocr, kind: 'parallel' },
  { from: QueueName.SmartSearch, to: 'semantic', kind: 'parallel', conditional: true },
  // 场景协调器独立读取向量，不消费查重结果。
  { from: QueueName.SmartSearch, to: 'photography', kind: 'parallel', conditional: true },
  { from: QueueName.SmartSearch, to: 'scenes', kind: 'parallel', conditional: true },
  { from: QueueName.SmartSearch, to: QueueName.DuplicateDetection, kind: 'parallel', conditional: true },
  { from: QueueName.FaceDetection, to: QueueName.FacialRecognition, kind: 'parallel', conditional: true },
];

export type PipelineState =
  | 'source'
  | 'blocked'
  | 'backfill'
  | 'incomplete'
  | 'unverified'
  | 'loading'
  | 'unavailable'
  | 'completed'
  | 'queued'
  | 'running'
  | 'failed'
  | 'skipped'
  | 'unknown'
  | 'idle'
  | 'paused'
  | 'disabled'
  | 'present';

export function getPipelineState(
  node: PipelineNode,
  queue?: QueueResponseDto,
  asset?: AssetResponseDto,
  disabled = false,
): PipelineState {
  if (asset) {
    if (node.queue === QueueName.Library) {
      return 'present';
    }
    const task = asset.taskStatuses?.find(({ taskName }) => taskName === node.taskName);
    if (task && ['completed', 'queued', 'running', 'failed', 'skipped'].includes(task.status)) {
      return task.status as PipelineState;
    }
    return disabled ? 'disabled' : 'unknown';
  }
  if (disabled) {
    return 'disabled';
  }
  if (!queue) {
    return 'unknown';
  }
  if (queue.isPaused) {
    return 'paused';
  }
  if (queue.statistics.active > 0) {
    return 'running';
  }
  if (queue.statistics.waiting || queue.statistics.paused || queue.statistics.delayed) {
    return 'queued';
  }
  return 'idle';
}

export function getPipelineAncestors(queue: NodeId): Set<NodeId> {
  const result = new Set<NodeId>([queue]);
  const pending = [queue];
  while (pending.length > 0) {
    const current = pending.pop();
    for (const edge of pipelineEdges) {
      if (edge.to !== current || result.has(edge.from)) {
        continue;
      }

      result.add(edge.from);
      pending.push(edge.from);
    }
  }
  return result;
}

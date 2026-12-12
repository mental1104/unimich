import { getPipelineAncestors, getPipelineState, pipelineEdges, pipelineNodes } from '#lib/utils/asset-pipeline.ts';
import { QueueName, type AssetResponseDto, type QueueResponseDto } from '@immich/sdk';
import { layoutPipeline, nodeWidth } from './pipeline-layout.ts';
import { pipelineRuntime } from './pipeline-runtime.ts';

const metadata = pipelineNodes.find(({ queue }) => queue === QueueName.MetadataExtraction)!;
const busyQueue = {
  name: QueueName.MetadataExtraction,
  isPaused: false,
  statistics: { active: 5, waiting: 20, paused: 0, delayed: 0, completed: 999, failed: 0 },
} as QueueResponseDto;

describe('asset processing graph', () => {
  it('never substitutes global queue activity for an asset task state', () => {
    const asset = { taskStatuses: [{ taskName: 'metadata-extraction', status: 'completed' }] } as AssetResponseDto;
    expect(getPipelineState(metadata, busyQueue, asset)).toBe('completed');
    expect(getPipelineState(metadata, busyQueue, { taskStatuses: [] } as unknown as AssetResponseDto)).toBe('unknown');
  });

  it('preserves recorded history when a feature is currently disabled', () => {
    const asset = { taskStatuses: [{ taskName: 'metadata-extraction', status: 'skipped' }] } as AssetResponseDto;
    expect(getPipelineState(metadata, busyQueue, asset, true)).toBe('skipped');
    expect(getPipelineState(metadata, busyQueue, undefined, true)).toBe('disabled');
  });

  it('does not interpret an empty queue or retained completed jobs as library completion', () => {
    expect(
      getPipelineState(metadata, { ...busyQueue, statistics: { ...busyQueue.statistics, active: 0, waiting: 0 } }),
    ).toBe('idle');
  });

  it('highlights the selected branch without including parallel analysis or RAW pairing', () => {
    const path = getPipelineAncestors(QueueName.FacialRecognition);
    expect(path.has(QueueName.FaceDetection)).toBe(true);
    expect(path.has(QueueName.ThumbnailGeneration)).toBe(true);
    expect(path.has(QueueName.MetadataExtraction)).toBe(true);
    expect(path.has(QueueName.Ocr)).toBe(false);
    expect(path.has(QueueName.SmartSearch)).toBe(false);
    expect(path.has(QueueName.NikonPairing)).toBe(false);
  });

  it('keeps disabled categories out of the graph and has no dependency cycles', () => {
    const nodes = new Set<string>(pipelineNodes.map(({ queue }) => queue));
    expect(nodes.has(QueueName.VideoConversion)).toBe(false);
    expect(nodes.has(QueueName.Migration)).toBe(false);
    expect(nodes.has(QueueName.StorageTemplateMigration)).toBe(false);
    for (const edge of pipelineEdges) {
      expect(nodes.has(edge.from) && nodes.has(edge.to)).toBe(true);
      expect(getPipelineAncestors(edge.from).has(edge.to)).toBe(false);
    }
  });
});

describe('pipeline presentation', () => {
  it('lays out every visible dependency from left to right without overlapping tasks', () => {
    for (const nodes of [pipelineNodes, pipelineNodes.filter((node) => node.queue !== 'iphone')]) {
      const { positions, paths } = layoutPipeline(nodes);
      expect(new Set([...positions.values()].map(({ x, y }) => x + ',' + y)).size).toBe(nodes.length);
      for (const edge of paths)
        expect(positions.get(edge.to)!.x).toBeGreaterThan(positions.get(edge.from)!.x + nodeWidth);
      expect(paths.some((edge) => edge.to === 'iphone')).toBe(positions.has('iphone'));
    }
  });
  it('separates input settings from live worker status and leaves uploads uncounted', () => {
    const snapshot = { queues: [busyQueue], timelineStale: false, iphoneStale: false };
    expect(pipelineRuntime({ queue: 'watch' }, { ...snapshot, sourceEnabled: true }, false)).toEqual({
      state: 'configured',
    });
    expect(pipelineRuntime({ queue: 'scan' }, { ...snapshot, sourceEnabled: false }, false)).toEqual({
      state: 'unconfigured',
    });
    expect(pipelineRuntime({ queue: 'mobile' }, snapshot, false)).toEqual({ state: 'source' });
    const { positions } = layoutPipeline(pipelineNodes);
    expect(positions.get(QueueName.Sidecar)?.x).toBe(positions.get(QueueName.Library)?.x);
  });
  it('keeps retained jobs separate from coverage and paused counts separate from waiting', () => {
    const queue = {
      ...busyQueue,
      statistics: { ...busyQueue.statistics, paused: 20, failed: 5 },
      metadataProgress: {
        completed: 100,
        total: 100,
        pipeline: {},
        notStarted: 0,
        failed: 0,
        queued: 0,
        skipped: 0,
        running: 0,
      },
    };
    const snapshot = { queues: [queue], timelineStale: false, iphoneStale: false };
    const offline = { ...snapshot, queues: [], previous: queue.metadataProgress };
    expect(pipelineRuntime(metadata, { ...offline, pending: true }, false)).toMatchObject({
      state: 'loading',
      coverage: { completed: 100, total: 100 },
    });
    expect(pipelineRuntime(metadata, offline, false)).toMatchObject({
      state: 'unavailable',
      active: undefined,
      coverage: { completed: 100, total: 100 },
    });
    expect(
      pipelineRuntime(metadata, { ...offline, asset: { taskStatuses: [] } as unknown as AssetResponseDto }, false),
    ).toEqual({ state: 'unknown' });
    expect(pipelineRuntime(metadata, snapshot, false)).toMatchObject({
      state: 'running',
      waiting: 20,
      failed: 5,
      completed: 999,
      coverage: { completed: 100, total: 100 },
    });
    expect(
      pipelineRuntime(metadata, { ...snapshot, asset: { taskStatuses: [] } as unknown as AssetResponseDto }, false),
    ).toEqual({ state: 'unknown' });
    expect(pipelineRuntime({ queue: 'iphone' }, snapshot, false)).not.toHaveProperty('active');
  });
});

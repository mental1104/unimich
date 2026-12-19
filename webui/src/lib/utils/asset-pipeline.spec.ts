import {
  getPipelineAncestors,
  getPipelineState,
  isSource,
  nodeQueues,
  pipelineEdges,
  pipelineNodes,
} from '#lib/utils/asset-pipeline.ts';
import { QueueName, type AssetResponseDto, type QueueResponseDto } from '@immich/sdk';
import { layoutPipeline, nodeWidth } from './pipeline-layout.ts';
import { coveragePercent, pipelineRuntime } from './pipeline-runtime.ts';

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
  it('reserves the main row for ingestion through thumbnails and separates side branches', () => {
    const single = pipelineNodes.filter(
      ({ queue }) =>
        !isSource(queue) &&
        queue !== 'enrichment' &&
        queue !== 'speech' &&
        queue !== 'semantic' &&
        queue !== 'photography' &&
        queue !== 'scenes' &&
        queue !== 'fingerprints',
    );
    for (const compact of [false, true]) {
      for (const nodes of [pipelineNodes, single]) {
        const { positions, paths } = layoutPipeline(nodes, compact);
        const mainY = positions.get(QueueName.Library)!.y;
        for (const edge of paths) {
          if (edge.kind === 'main') {
            expect(positions.get(edge.from)!.y).toBe(mainY);
            expect(positions.get(edge.to)!.y).toBe(mainY);
          } else if (edge.kind === 'branch') expect(positions.get(edge.to)!.y).toBeLessThan(mainY);
        }
      }
    }
  });

  it('keeps face recognition horizontally aligned with detection when search branches split', () => {
    const single = pipelineNodes.filter(
      ({ queue }) =>
        !isSource(queue) &&
        queue !== 'enrichment' &&
        queue !== 'speech' &&
        queue !== 'semantic' &&
        queue !== 'photography' &&
        queue !== 'scenes' &&
        queue !== 'fingerprints',
    );
    for (const compact of [false, true]) {
      for (const nodes of [pipelineNodes, single]) {
        const { positions, paths } = layoutPipeline(nodes, compact);
        const detection = positions.get(QueueName.FaceDetection)!;
        const recognition = positions.get(QueueName.FacialRecognition)!;
        expect(recognition.y).toBe(detection.y);
        expect(recognition.y).not.toBe(positions.get(QueueName.Ocr)!.y);
        expect(recognition.x).toBeGreaterThan(detection.x + nodeWidth);
        expect(positions.get(QueueName.SmartSearch)!.y).toBe(positions.get(QueueName.DuplicateDetection)!.y);
        expect(paths.filter(({ to }) => to === QueueName.FacialRecognition).map(({ from }) => from)).toEqual([
          QueueName.FaceDetection,
        ]);
      }
    }
  });

  it('lays out every visible dependency from left to right without overlapping tasks', () => {
    for (const nodes of [pipelineNodes, pipelineNodes.filter((node) => node.queue !== 'fingerprints')]) {
      const { positions, paths } = layoutPipeline(nodes);
      expect(new Set([...positions.values()].map(({ x, y }) => x + ',' + y)).size).toBe(nodes.length);
      for (const edge of paths)
        expect(positions.get(edge.to)!.x).toBeGreaterThan(positions.get(edge.from)!.x + nodeWidth);
      expect(paths.some((edge) => edge.to === 'fingerprints')).toBe(positions.has('fingerprints'));
    }
  });
  it('requires fresh full coverage and a drained queue regardless of retained job counts', () => {
    const queue = { ...busyQueue, statistics: { ...busyQueue.statistics, active: 0, waiting: 0, failed: 3 } };
    const snapshot = { queues: [queue], timelineStale: false };
    const progress = {
      completed: 4,
      total: 4,
      failed: 0,
      running: 0,
      queued: 0,
      skipped: 0,
      notStarted: 0,
      pipeline: {},
    };
    const read = (changes: Partial<typeof progress>, item = queue) =>
      pipelineRuntime(
        metadata,
        { ...snapshot, queues: [{ ...item, metadataProgress: { ...progress, ...changes } }] },
        false,
      );
    expect(read({})).toMatchObject({ state: 'completed', failed: 3 });
    expect(read({ completed: 0, total: 0 }).state).toBe('idle');
    expect(read({ completed: 3, skipped: 1 }).state).toBe('incomplete');
    expect(read({ completed: 3, queued: 1 }).state).toBe('incomplete');
    expect(read({ completed: 3, failed: 1 }).state).toBe('failed');
    expect(read({}, { ...queue, isPaused: true }).state).toBe('paused');
    expect(read({}, { ...queue, statistics: { ...queue.statistics, delayed: 1 } }).state).toBe('queued');
    expect(pipelineRuntime(metadata, { ...snapshot, previous: progress }, false).state).toBe('loading');
    expect(read({ completed: 3, notStarted: 1 }).state).toBe('backfill');
    expect(read({ completed: 3, notStarted: 1 }, { ...queue, isPaused: true }).state).toBe('paused');
  });

  it('separates unverified faces from processed faces without a match', () => {
    const stage = { total: 10, completed: 8, blocked: 2 };
    const pipeline = { ocr: stage, facialRecognition: { ...stage, blocked: 0, notStarted: 2 } };
    const statistics = { ...busyQueue.statistics, active: 0, waiting: 0 };
    const queues = [
      {
        ...busyQueue,
        metadataProgress: {
          completed: 10,
          total: 10,
          queued: 0,
          running: 0,
          failed: 0,
          notStarted: 0,
          skipped: 0,
          pipeline,
        },
      },
      ...[QueueName.Ocr, QueueName.FacialRecognition].map((name) => ({ ...busyQueue, name, statistics })),
    ];
    const snapshot = { queues, timelineStale: false };
    expect(pipelineRuntime({ queue: QueueName.Ocr }, snapshot, false).state).toBe('blocked');
    expect(pipelineRuntime({ queue: QueueName.FacialRecognition }, snapshot, false).state).toBe('unverified');
    Object.assign(pipeline.facialRecognition, { assigned: 8, completed: 10, notStarted: 0 });
    expect(pipelineRuntime({ queue: QueueName.FacialRecognition }, snapshot, false).state).toBe('completed');
    Object.assign(pipeline.facialRecognition, { completed: 9, failed: 1 });
    expect(pipelineRuntime({ queue: QueueName.FacialRecognition }, snapshot, false).state).toBe('failed');
    Object.assign(stage, { blocked: 0, skipped: 2 });
    expect(pipelineRuntime({ queue: QueueName.Ocr }, snapshot, false).state).toBe('skipped');
  });

  it('leaves continuous input sources uncounted', () => {
    const snapshot = { queues: [busyQueue], timelineStale: false };
    for (const queue of ['scan', 'watch', 'mobile', 'web'] as const)
      expect(pipelineRuntime({ queue }, snapshot, false)).toEqual({ state: 'source' });
  });

  it('keeps both queues on one metadata node without double counting or false completion', () => {
    expect(pipelineNodes.map((node) => node.queue)).not.toContain(QueueName.Sidecar);
    expect(nodeQueues(metadata.queue)).toEqual([QueueName.MetadataExtraction, QueueName.Sidecar]);
    const sidecar = { ...busyQueue, name: QueueName.Sidecar };
    const idle = {
      ...busyQueue,
      statistics: { ...busyQueue.statistics, active: 0, waiting: 0 },
      metadataProgress: {
        completed: 1,
        total: 1,
        failed: 0,
        running: 0,
        queued: 0,
        notStarted: 0,
        skipped: 0,
        pipeline: {},
      },
    };
    const snapshot = { queues: [idle, sidecar], timelineStale: false };
    expect(pipelineRuntime(metadata, snapshot, false)).toMatchObject({
      xmp: true,
      state: 'running',
      active: 5,
      coverage: { completed: 1, total: 1 },
    });
    expect(pipelineRuntime(metadata, { ...snapshot, queues: [busyQueue, sidecar] }, false)).toMatchObject({
      xmp: false,
      active: 5,
      waiting: 20,
    });
    expect(
      pipelineRuntime(metadata, { ...snapshot, queues: [idle, { ...sidecar, isPaused: true }] }, false),
    ).toMatchObject({ xmp: true, state: 'paused' });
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
    const snapshot = { queues: [queue], timelineStale: false };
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
    expect(pipelineRuntime({ queue: 'fingerprints' }, snapshot, false)).not.toHaveProperty('active');
  });
});

describe('content fingerprints', () => {
  const node = { queue: 'fingerprints' } as const;
  const index = {
    total: 100,
    ready: 100,
    failed: 0,
    pending: 0,
    offline: 0,
    sealed: true,
    failures: [],
    gateRequested: false,
    gateReady: false,
    queue: { workerOnline: true, paused: false, runId: '', counts: {}, jobs: [] },
  };
  const snapshot = { queues: [], timelineStale: false, inventory: index };
  it('branches at ingestion without gating metadata', () => {
    const ancestors = getPipelineAncestors(node.queue);
    expect(ancestors.has(QueueName.Library)).toBe(true);
    expect(ancestors.has(QueueName.MetadataExtraction)).toBe(false);
    expect(getPipelineAncestors(QueueName.MetadataExtraction).has(node.queue)).toBe(false);
  });
  it('uses only library coverage, including when phone matching is unavailable', () => {
    expect(pipelineRuntime(node, snapshot, false)).toMatchObject({
      state: 'completed',
      coverage: { completed: 100, total: 100 },
    });
    expect(pipelineRuntime(node, { ...snapshot, inventory: { ...index, ready: 99, pending: 1 } }, false).state).toBe(
      'incomplete',
    );
    expect(pipelineRuntime(node, { ...snapshot, inventoryStale: true }, false).state).toBe('unavailable');
    expect(pipelineRuntime(node, { ...snapshot, inventory: undefined }, false).state).toBe('loading');
    expect(
      pipelineRuntime(node, { ...snapshot, inventory: { ...index, ready: 99, pending: 1, failed: 1 } }, false).state,
    ).toBe('failed');
    expect(
      pipelineRuntime(
        node,
        { ...snapshot, inventory: { ...index, queue: { ...index.queue, counts: { 'waiting-children': 1 } } } },
        false,
      ).state,
    ).toBe('queued');
  });
});

it('counts existing dates, confirmed writes and user confirmations exactly once', () => {
  const timeline = {
    enabled: true,
    total: 10,
    completed: 2,
    skipped: 8,
    written: 2,
    existing: 8,
    queued: 0,
    running: 0,
    failed: 0,
    frozen: 10,
    activatedAt: null,
    backfill: true,
    state: 'idle' as const,
  };
  const snapshot = { queues: [], timelineStale: false, timeline };
  const node = { queue: 'timeline' as const };
  expect(
    pipelineRuntime(
      node,
      {
        ...snapshot,
        timeline: {
          ...timeline,
          total: 100,
          completed: 47,
          skipped: 51,
          existing: 30,
          written: 20,
          videoExisting: 10,
          videoConfirmed: 20,
          linked: 3,
          databaseOnly: 7,
          failed: 2,
        },
      },
      false,
    ),
  ).toMatchObject({ state: 'failed', coverage: { completed: 90, skipped: 8, failed: 2, total: 100 } });
  const videos = { ...timeline, total: 12, videos: 2, videoDates: 2, videoExisting: 0 };
  expect(
    pipelineRuntime(
      node,
      { ...snapshot, timeline: { ...videos, completed: 2, skipped: 10, videoDatabaseOnly: 2 } },
      false,
    ),
  ).toMatchObject({ coverage: { completed: 12, skipped: 0, total: 12 } });
  expect(pipelineRuntime(node, { ...snapshot, timeline: videos }, false)).toMatchObject({
    state: 'backfill',
    coverage: { completed: 10, total: 12 },
  });
  expect(
    pipelineRuntime(
      node,
      { ...snapshot, timeline: { ...videos, skipped: 10, videoExisting: 1, videoMissing: 1 } },
      false,
    ),
  ).toMatchObject({ state: 'skipped', coverage: { completed: 11, total: 12, skipped: 1 } });
  expect(pipelineRuntime(node, snapshot, false)).toMatchObject({
    state: 'completed',
    coverage: { completed: 10, total: 10 },
  });
  expect(
    pipelineRuntime(
      node,
      { ...snapshot, timeline: { ...timeline, videos: 25, skipped: 7, existing: 4, failed: 1, state: 'failed' } },
      false,
    ),
  ).toMatchObject({
    state: 'failed',
    coverage: { completed: 6, total: 10, failed: 1, skipped: 3 },
  });
  expect(
    pipelineRuntime(node, { ...snapshot, timeline: { ...timeline, skipped: 6, existing: 6 } }, false),
  ).toMatchObject({ state: 'backfill', coverage: { completed: 8, total: 10 } });
  expect(
    pipelineRuntime(
      node,
      { ...snapshot, timeline: { ...videos, completed: 4, hiddenVideos: 3, videoConfirmed: 2 } },
      false,
    ),
  ).toMatchObject({ coverage: { completed: 12, total: 12 } });
  expect(pipelineRuntime(node, { ...snapshot, timelineStale: true }, false).state).toBe('loading');
  for (const [changes, state] of [
    [{ videos: 2, videoDates: 2 }, 'completed'],
    [{ existing: 7 }, 'skipped'],
    [{ existing: 7, protected: 1 }, 'skipped'],
    [{ existing: 7, unsupported: 1 }, 'skipped'],
    [{ written: undefined, existing: undefined }, 'unavailable'],
    [{ skipped: 7, failed: 1 }, 'failed'],
    [{ completed: 0, written: 0, existing: 10, skipped: 10 }, 'completed'],
    [{ state: 'running', running: 1, skipped: 7 }, 'running'],
  ] as const) {
    expect(pipelineRuntime(node, { ...snapshot, timeline: { ...timeline, ...changes } }, false).state).toBe(state);
  }
});

it('keeps partial progress distinct from both endpoints', () => {
  expect(coveragePercent(1, 0, 'en')).toBe('—');
  expect(coveragePercent(0, 10, 'en')).toBe('0%');
  expect(coveragePercent(1, 178_243, 'en')).toBe('<0.01%');
  expect(coveragePercent(178_242, 178_243, 'en')).toBe('>99.99%');
  expect(coveragePercent(6, 8, 'en')).toBe('75%');
  expect(coveragePercent(8, 8, 'en')).toBe('100%');
});

it('branches to indexing and extraction after the intake date check', () => {
  const from = (id: string) => pipelineEdges.filter((edge) => edge.from === id).map((edge) => edge.to);
  expect(from(QueueName.Library)).toEqual(['timeline']);
  expect(from('timeline')).toEqual([QueueName.MetadataExtraction, 'fingerprints']);
  expect(getPipelineAncestors('fingerprints').has(QueueName.MetadataExtraction)).toBe(false);
  expect(getPipelineAncestors(QueueName.MetadataExtraction).has('fingerprints')).toBe(false);
});

it('counts scene candidate groups separately from visual duplicates and photos', () => {
  const node = { queue: 'scenes' } as const;
  const scenes = {
    available: true,
    phase: 'incremental',
    generatedAt: new Date().toISOString(),
    candidates: 7,
    successful: 4,
    failed: 1,
    published: 12,
  };
  const snapshot = { queues: [], timelineStale: false, scenes };
  expect(nodeQueues('scenes')).toEqual([]);
  expect(getPipelineAncestors('scenes').has(QueueName.SmartSearch)).toBe(true);
  expect(getPipelineAncestors('scenes').has(QueueName.DuplicateDetection)).toBe(false);
  expect(pipelineRuntime(node, snapshot, false)).toMatchObject({
    state: 'failed',
    remainingGroups: 2,
    coverage: { completed: 4, total: 7 },
  });
  expect(pipelineRuntime(node, { ...snapshot, scenes: { ...scenes, successful: 7, failed: 0 } }, false).state).toBe(
    'completed',
  );
  expect(pipelineRuntime(node, { ...snapshot, sceneError: true }, false).state).toBe('unavailable');
  expect(pipelineRuntime(node, { ...snapshot, asset: {} as AssetResponseDto }, false).state).toBe('unknown');
});

it('tracks the photography cohort independently and expires stopped helpers', () => {
  const node = { queue: 'photography' } as const;
  const photography = {
    available: true,
    phase: 'running',
    device: 'mac',
    generatedAt: new Date().toISOString(),
    total: 80,
    completed: 30,
    deferred: 3,
    failed: 2,
    batchSize: 10,
    batchDone: 5,
  } as const;
  const snapshot = { queues: [], timelineStale: false, photography };
  expect(nodeQueues(node.queue)).toEqual([]);
  expect(getPipelineAncestors(node.queue).has(QueueName.SmartSearch)).toBe(true);
  expect(pipelineRuntime(node, snapshot, false)).toMatchObject({
    state: 'running',
    waiting: 48,
    failed: 2,
    coverage: { completed: 30, total: 80 },
  });
  expect(
    pipelineRuntime(
      node,
      { ...snapshot, photography: { ...photography, generatedAt: new Date(0).toISOString() } },
      false,
    ).state,
  ).toBe('unavailable');
  expect(pipelineRuntime(node, { ...snapshot, photographyError: true }, false).state).toBe('unavailable');
});

it('tracks offline semantics as an independent consumer of image embeddings', () => {
  const node = { queue: 'semantic' } as const;
  const semantic = { total: 9, completed: 7, failures: 0, retries: 2, paused: false };
  const snapshot = { queues: [], timelineStale: false, semantic };
  expect(nodeQueues(node.queue)).toEqual([]);
  expect(getPipelineAncestors(node.queue).has(QueueName.SmartSearch)).toBe(true);
  expect(pipelineRuntime(node, snapshot, false).waiting).toBe(2);
  expect(pipelineRuntime(node, { ...snapshot, semantic: { ...semantic, paused: true } }, false).state).toBe('paused');
});

it('separates assessment from subtitle count and ignores stale speech progress', () => {
  const speech = {
    total: 10,
    subtitles: 2,
    noAudio: 1,
    noSpeech: 3,
    uncertain: 1,
    failed: 0,
    nas: 1,
    gpu: 2,
    running: false,
    generatedAt: new Date().toISOString(),
  };
  const snapshot = { queues: [], timelineStale: false, speech };
  expect(nodeQueues('speech')).toEqual([]);
  expect(getPipelineAncestors('speech').has(QueueName.MetadataExtraction)).toBe(true);
  expect(pipelineRuntime({ queue: 'speech' }, snapshot, false)).toMatchObject({
    state: 'incomplete',
    waiting: 3,
    coverage: { completed: 7, total: 10 },
  });
  speech.generatedAt = new Date(0).toISOString();
  expect(pipelineRuntime({ queue: 'speech' }, snapshot, false).state).toBe('unavailable');
});

it('attaches tag enrichment to metadata without adding a queue dependency', () => {
  expect(pipelineEdges).toContainEqual({
    from: QueueName.MetadataExtraction,
    to: 'enrichment',
    kind: 'branch',
    conditional: true,
  });
  expect(nodeQueues('enrichment')).toEqual([]);
});
